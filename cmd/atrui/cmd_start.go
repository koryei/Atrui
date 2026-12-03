package main

import (
	"context"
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

// runStart boots every component and serves the dashboard until Ctrl-C.
func runStart(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("start", stderr)
	addr := flags.String("addr", web.DefaultAddr, "address for the status dashboard")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	a, err := newApp(*dir, true)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, a, *addr, stdout)
}

// serve runs the dashboard until ctx ends, then shuts it down cleanly. It is
// separate from runStart so tests can stop it without sending signals.
//
// Pass 1 note: this wires every component together and shows live status.
// The loop that hands tickets to agents is built in Pass 2.
func serve(ctx context.Context, a *app, addr string, stdout io.Writer) error {
	tickets, err := a.board.ListTickets()
	if err != nil {
		return err
	}
	srv, err := web.StartServer(ctx, addr, a)
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Atrui is running (%d seats, %d tickets, agents: %v)\n", len(a.pool.ListSeats()), len(tickets), a.harness.Agents())
	fmt.Fprintf(stdout, "Dashboard: %s\n", dashboardURL(srv.Addr()))
	fmt.Fprintln(stdout, "Note: the loop that runs tickets on agents is not built yet (Pass 2). Press Ctrl-C to stop.")

	<-ctx.Done()
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(stopCtx)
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
