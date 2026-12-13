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

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

// autoWorkersFlag is the --workers value that means "work it out from the
// roster". Zero is taken: it means "serve the dashboard only".
const autoWorkersFlag = -1

// runStart boots every component, serves the dashboard and works through the
// ticket board until Ctrl-C (or, with --once, until nothing is left to do).
func runStart(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("start", stderr)
	addr := flags.String("addr", "",
		"address for the status dashboard (default: port "+web.DefaultPort+", or the next free port if something else is using it)")
	cfg := orchestratorConfig{}
	flags.IntVar(&cfg.Workers, "workers", autoWorkersFlag,
		"the most tickets to work on at the same time. Atrui starts one agent and adds more while tickets are waiting, up to this number (default: one per API-account slot, or 2 with seats; 0 = dashboard only)")
	flags.IntVar(&cfg.MaxConcurrentTests, "max-concurrent-tests", defaultMaxConcurrentTests,
		"how many acceptance/check commands (such as go test -race) may run at the same time")
	flags.Float64Var(&cfg.TicketCapUSD, "ticket-cap", 0,
		"the most one task may cost across all its tries, in dollars (default 0.50; negative turns the cap off)")
	flags.IntVar(&cfg.MaxContextTokens, "max-context", 0,
		"maximum context tokens per API request (default 1500000; e.g. 3500000 for large-context models)")
	flags.IntVar(&cfg.MaxTurns, "max-turns", 0,
		"maximum tool turns per API run (default 40)")
	flags.Float64Var(&cfg.MaxRunCostUSD, "max-run-cost", 0,
		"maximum cost in dollars per API run before the runaway breaker stops it (default 5.00)")
	flags.BoolVar(&cfg.NoBreakers, "no-breakers", false,
		"disable goal and project circuit breakers for unattended batch runs")
	flags.DurationVar(&cfg.DefaultCooldown, "cooldown", 0,
		"how long to rest a rate-limited account when the provider does not send Retry-After (default 60s)")
	flags.IntVar(&cfg.MaxWaves, "max-waves", 0, "most audit-and-build rounds one goal may take before it asks you to look (default 15)")
	flags.BoolVar(&cfg.Drain, "once", false, "stop when no ticket is left to run, instead of waiting for new ones")
	flags.DurationVar(&cfg.TicketTimeout, "ticket-timeout", 0, "longest one agent run may take (default 30m)")
	flags.StringVar(&cfg.CodexModel, "codex-model", "", "model for Codex seats (default: Codex's own default)")
	flags.StringVar(&cfg.CodexReasoning, "codex-reasoning", "", "reasoning effort for Codex seats, e.g. low, medium, high")
	flags.StringVar(&cfg.ClaudeModel, "claude-model", "", "model for Claude seats (default: Claude's own default)")
	headless := flags.Bool("headless", false, "plain text output only (no full-screen terminal view)")
	noStage := flags.Bool("no-stage", false, "merge finished tickets straight into main instead of the stage branch")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if cfg.Workers < autoWorkersFlag {
		return usageError{fmt.Errorf("--workers cannot be negative")}
	}
	if cfg.MaxConcurrentTests < 1 {
		return usageError{fmt.Errorf("--max-concurrent-tests must be at least 1")}
	}
	if cfg.MaxContextTokens < 0 {
		return usageError{fmt.Errorf("--max-context cannot be negative")}
	}
	if cfg.MaxTurns < 0 {
		return usageError{fmt.Errorf("--max-turns cannot be negative")}
	}
	if cfg.MaxRunCostUSD < 0 {
		return usageError{fmt.Errorf("--max-run-cost cannot be negative")}
	}

	// API keys and addresses may live in a .env file. It is read before
	// anything else, because the chat alerts are set up from the environment too.
	if _, warning, err := loadDotEnv(*dir); err != nil {
		return err
	} else if warning != "" {
		fmt.Fprintln(stderr, "warning:", warning)
	}

	// If an Atrui is already running, this one shows it instead of failing.
	// Two daemons cannot share the socket, and a person who typed `atrui` in a
	// second folder wants to see the swarm, not an error about a socket. A
	// headless run has no screen to attach, so it is left to fail as before.
	if !*headless && isTerminal(stdout) {
		if sock, err := bus.DefaultControlSocketPath(); err == nil {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if attached, err := attachToRunning(ctx, sock, *dir, os.Stdin, stdout); attached {
				return err
			}
		}
	}

	a, err := newApp(*dir, true)
	if err != nil {
		return err
	}
	defer a.Close()

	accounts := a.pool.ListAccounts()
	if len(accounts) == 0 && len(a.skipped) > 0 {
		return errNoAccountKeys(a.skipped)
	}
	if cfg.Workers == autoWorkersFlag {
		cfg.Workers = autoWorkers(accounts)
	}
	// Check every key and address now, so a typo is one clear message at
	// startup and not a failed ticket an hour later. Not needed when no ticket
	// will run.
	if cfg.Workers > 0 {
		if err := checkAccountsReady(accounts); err != nil {
			return err
		}
		for _, w := range placeholderWarnings(a.skipped) {
			fmt.Fprintln(stdout, "warning:", w)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	opts := fleetOptions{addr: *addr, stage: !*noStage}
	if !*headless && isTerminal(stdout) {
		opts.ui = runTerminalUI
	}
	return serveFleet(ctx, a, *dir, opts, cfg, stdout)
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

	fmt.Fprintf(stdout, "Atrui is running (%d seats, %d API accounts, %d tickets, agents: %v, workers: %d, tests at once: %d)\n",
		len(a.pool.ListSeats()), len(a.pool.ListAccounts()), len(tickets), a.harness.Agents(), cfg.Workers,
		cfg.withDefaults().MaxConcurrentTests)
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
