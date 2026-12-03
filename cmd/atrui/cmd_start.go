package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/koryei/atrui/internal/web"
)

// runStart boots every component, serves the dashboard and works through the
// ticket board until Ctrl-C (or, with --once, until nothing is left to do).
func runStart(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("start", stderr)
	addr := flags.String("addr", web.DefaultAddr, "address for the status dashboard")
	cfg := orchestratorConfig{}
	flags.IntVar(&cfg.Workers, "workers", 2, "how many tickets to work on at the same time (0 = dashboard only)")
	flags.BoolVar(&cfg.Drain, "once", false, "stop when no ticket is left to run, instead of waiting for new ones")
	flags.DurationVar(&cfg.TicketTimeout, "ticket-timeout", 0, "longest one agent run may take (default 30m)")
	flags.StringVar(&cfg.CodexModel, "codex-model", "", "model for Codex seats (default: Codex's own default)")
	flags.StringVar(&cfg.CodexReasoning, "codex-reasoning", "", "reasoning effort for Codex seats, e.g. low, medium, high")
	flags.StringVar(&cfg.ClaudeModel, "claude-model", "", "model for Claude seats (default: Claude's own default)")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if cfg.Workers < 0 {
		return usageError{fmt.Errorf("--workers cannot be negative")}
	}

	a, err := newApp(*dir, true)
	if err != nil {
		return err
	}
	defer a.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, a, *addr, cfg, stdout)
}

// serve runs the dashboard and the work loop until ctx ends, then stops both
// cleanly: running agents are interrupted, their tickets go back on the queue
// and their worktrees are removed. It is separate from runStart so tests can
// stop it without sending signals.
func serve(ctx context.Context, a *app, addr string, cfg orchestratorConfig, stdout io.Writer) error {
	tickets, err := a.board.ListTickets()
	if err != nil {
		return err
	}
	srv, err := web.StartServer(ctx, addr, a)
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Atrui is running (%d seats, %d tickets, agents: %v, workers: %d)\n",
		len(a.pool.ListSeats()), len(tickets), a.harness.Agents(), cfg.Workers)
	fmt.Fprintf(stdout, "Dashboard: %s\n", dashboardURL(srv.Addr()))
	fmt.Fprintln(stdout, "Press Ctrl-C to stop.")

	// With --once the loop ends by itself; the dashboard then stays up only as
	// long as the loop does, so a finished run exits instead of hanging.
	runCtx, finished := context.WithCancel(ctx)
	defer finished()
	loopErr := make(chan error, 1)
	go func() {
		defer finished()
		loopErr <- newOrchestrator(a, cfg).Run(runCtx)
	}()

	<-runCtx.Done()
	err = <-loopErr

	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(err, srv.Shutdown(stopCtx))
}

// dashboardURL turns a listening address such as "[::]:3000" into a link a
// person can click.
func dashboardURL(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "http://" + listenAddr
	}
	if host == "" || host == "::" || host == "0.0.0.0" || strings.HasPrefix(host, "::") {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}
