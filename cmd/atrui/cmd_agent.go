package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/contract"
)

// The commands in this file are the ones agents run from inside their
// worktree: contract, lock, emit, ping and done. Each sends one request to the
// running daemon and prints the answer.

// callTimeout is how long one command waits for the daemon. "ping" waits for
// a model, so it gets longer than the instant commands.
const (
	callTimeout = 5 * time.Second
	pingTimeout = askTimeout + 10*time.Second
)

// callDaemon sends one request, filling in who is asking from the environment
// (ATRUI_PROJECT, ATRUI_TICKET) that Atrui gives every agent.
func callDaemon(req bus.Request, timeout time.Duration, stdout io.Writer) error {
	sock, err := bus.DefaultSocketPath()
	if err != nil {
		return err
	}
	req.Project, req.Ticket = os.Getenv("ATRUI_PROJECT"), os.Getenv("ATRUI_TICKET")
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	reply, err := bus.Call(ctx, sock, req)
	switch {
	case errors.Is(err, bus.ErrNoDaemon):
		return fmt.Errorf("%w: start it with `atrui start` (agents can carry on without this command)", bus.ErrNoDaemon)
	case err != nil:
		return err
	case !reply.OK:
		return errors.New(reply.Error)
	}
	if reply.Output != "" {
		fmt.Fprintln(stdout, reply.Output)
	}
	return nil
}

func runContract(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("contract", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	err := callDaemon(bus.Request{Op: "contract", Args: flags.Args()}, callTimeout, stdout)
	if !errors.Is(err, bus.ErrNoDaemon) {
		return err
	}
	// No daemon: read the files directly. Slower, but the answer is the same.
	cache, cerr := contract.New(*dir)
	if cerr != nil {
		return cerr
	}
	if flags.NArg() == 0 {
		fmt.Fprintln(stdout, cache.All())
		return nil
	}
	text, gerr := cache.Get(flags.Arg(0))
	if gerr != nil {
		return gerr
	}
	fmt.Fprintln(stdout, text)
	return nil
}

func runLock(args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("lock", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return usageError{errors.New("usage: atrui lock <filepath>")}
	}
	return callDaemon(bus.Request{Op: "lock", Args: flags.Args()}, callTimeout, stdout)
}

func runEmit(args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("emit", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() < 1 {
		return usageError{errors.New(`usage: atrui emit <event> "<message>"`)}
	}
	return callDaemon(bus.Request{Op: "emit", Args: flags.Args()}, callTimeout, stdout)
}

func runPing(args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("ping", stderr)
	ask := flags.String("ask", "", "the question for the orchestrator")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	req := bus.Request{Op: "ping", Params: map[string]string{"ask": *ask}}
	if *ask == "" { // a bare ping only checks that the daemon is alive
		req = bus.Request{Op: "emit", Args: []string{bus.EventNote, "ping"}}
	}
	return callDaemon(req, pingTimeout, stdout)
}

func runDone(args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("done", stderr)
	msg := flags.String("msg", "", "commit summary, at most 12 words")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	return callDaemon(bus.Request{Op: "done", Params: map[string]string{"msg": *msg}}, 10*time.Minute, stdout)
}
