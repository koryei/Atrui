package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/web"
)

// fleetOptions are the choices of one `atrui start`.
type fleetOptions struct {
	addr  string
	stage bool
	// ui, when set, shows a live screen until the person quits. Without it
	// the daemon prints plain lines and runs until Ctrl-C.
	ui func(ctx context.Context, f *fleet, stdout io.Writer) error
}

// serveFleet runs the event log, the command socket, the dashboard and one
// work loop per project until ctx ends. Like serve, it stops everything
// cleanly: running agents are interrupted and their worktrees removed.
func serveFleet(ctx context.Context, a *app, dir string, opts fleetOptions, cfg orchestratorConfig, stdout io.Writer) error {
	list, err := projectsToRun(dir)
	if err != nil {
		return err
	}
	// With the full-screen view up, anything printed to the terminal is drawn
	// on top of it. Background messages go to a log file instead.
	diag := stdout
	if opts.ui != nil {
		diag = io.Discard
		if file, path, err := openRunLog(dir); err == nil {
			defer file.Close()
			diag = file
			if cfg.Logf == nil {
				cfg.Logf = log.New(file, "atrui: ", log.LstdFlags).Printf
			}
			fmt.Fprintf(stdout, "Log: %s\n", path)
		}
	}
	logPath, err := bus.DefaultLogPath()
	if err != nil {
		return err
	}
	events, err := bus.Open(logPath)
	if err != nil {
		return fmt.Errorf("open the event log: %w", err)
	}
	defer events.Close()
	sock, err := bus.DefaultSocketPath()
	if err != nil {
		return err
	}
	controlSock, err := bus.DefaultControlSocketPath()
	if err != nil {
		return err
	}
	f, err := newFleet(a, list, cfg, events, sock, opts.stage)
	if err != nil {
		return err
	}
	f.dir = dir
	runCtx, finished := context.WithCancel(ctx)
	var bg sync.WaitGroup
	var waitTimeline func()
	// Replay keyframes are a nicety: if the file cannot be opened the daemon
	// still runs, and goals simply have no replay.
	if tl, err := kpi.OpenTimeline(filepath.Join(filepath.Dir(logPath), timelineFileName)); err != nil {
		fmt.Fprintf(diag, "Replays are off: %v\n", err)
	} else {
		defer tl.Close()
		f.timeline = tl
		waitTimeline = (&timelineRecorder{timeline: tl, goals: f.goalLookup(), logf: func(format string, args ...any) { fmt.Fprintf(diag, format+"\n", args...) }}).start(runCtx, events)
	}
	// Registered after defer tl.Close() and defer events.Close() so every
	// background reader/writer stops before databases and the bus close.
	defer func() {
		finished()
		if waitTimeline != nil {
			waitTimeline()
		}
		bg.Wait()
	}()
	dashboard, err := dashboardOptions(dir, f)
	if err != nil {
		return err
	}
	dashboard.Swarm = f.swarm
	dashboard.Safety = f
	// The app gets the same actions the terminal has, the live stream, and the
	// passcode gate. A passcode that cannot be opened leaves the gate off
	// rather than stopping the daemon: a local dashboard still works.
	dashboard.Controller = f
	dashboard.Stream = f
	if passcode, err := web.NewPasscode(filepath.Join(dir, stateDirName)); err != nil {
		fmt.Fprintf(diag, "The passcode gate is off: %v\n", err)
	} else {
		dashboard.Passcode = passcode
	}
	f.ownerName = dashboard.OwnerName
	if f.timeline != nil {
		dashboard.Replay = f
	}
	// Set before the dashboard can answer: a handler reading these fields while
	// the work loop wrote them was a data race.
	f.ctx = runCtx
	f.ipc = bus.NewLatencyMonitor()
	bg.Add(1)
	go func() {
		defer bg.Done()
		f.ipc.Run(runCtx, sock, ipcProbeEvery, ipcProbeRoundTrips)
	}()
	srv, err := web.StartServerWith(ctx, opts.addr, f, dashboard)
	if err != nil {
		return err
	}
	defer recordDashboardAddr(dir, srv.Addr())()

	fmt.Fprintf(stdout, "Atrui is running (%d projects, %d seats, %d API accounts, workers: %d, tests at once: %d)\n",
		len(f.runs), len(a.pool.ListSeats()), len(a.pool.ListAccounts()), cfg.Workers, cfg.withDefaults().MaxConcurrentTests)
	fmt.Fprintf(stdout, "Dashboard: %s\nAgent commands: %s\nOwner commands: %s\n", dashboardURL(srv.Addr()), sock, controlSock)

	stopDiscordLog := startDiscordLog(os.Getenv(logWebhookEnv), f, events, stdout, diag)
	defer stopDiscordLog()

	// Runs that ended before AgentRun said what they cost are settled in the
	// background, and once more on the way out, so a short run (--once) does
	// not leave its caps booked until the next start.
	charges := newChargeReconciler(a.pool, a.pool.ListAccounts, diag)
	charges.onSettled = func(p pool.ParkedCharge, usd float64) { publishSettledCost(events, p, usd) }
	chargesDone := make(chan struct{})
	bg.Add(1)
	go func() {
		defer bg.Done()
		defer close(chargesDone)
		charges.run(runCtx)
	}()
	loopErr := make(chan error, 1)
	go func() {
		defer finished()
		loopErr <- f.run(runCtx, sock, controlSock)
	}()

	var uiErr error
	if opts.ui != nil {
		uiErr = opts.ui(runCtx, f, stdout)
		finished() // leaving the screen stops the daemon
	} else {
		fmt.Fprintln(stdout, "Press Ctrl-C to stop.")
	}
	<-runCtx.Done()
	err = <-loopErr

	// Join charges.run before running the final settlement pass so two
	// reconcilers never race on the same parked charges.
	<-chargesDone
	finalCtx, stopFinal := context.WithTimeout(context.Background(), 20*time.Second)
	defer stopFinal()
	charges.settleAll(finalCtx)
	stopDiscordLog() // after settling, so the last costs are in the log

	if waitTimeline != nil {
		waitTimeline()
	}
	bg.Wait()

	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(err, uiErr, srv.Shutdown(stopCtx))
}

// publishSettledCost tells the event log what a run really cost, once
// AgentRun has settled it. Money is booked under "<project>/<ticket>".
func publishSettledCost(events bus.Bus, p pool.ParkedCharge, usd float64) {
	project, ticket := "", p.TicketID
	if before, after, found := strings.Cut(p.TicketID, "/"); found {
		project, ticket = before, after
	}
	_, _ = events.Publish(bus.Event{
		Type: bus.EventRunUsage, Project: project, Ticket: ticket,
		Data: map[string]any{"cost_usd": usd, "settled": true},
	})
}

// isTerminal says whether w is a real terminal (and not a file or a pipe).
func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
