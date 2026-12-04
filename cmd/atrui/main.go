// Command atrui pools AI subscription seats to run coding agents around the
// clock. main.go only chooses which subcommand to run; the wiring of the
// internal packages lives in app.go.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

const usage = `Atrui - run coding agents 24/7 on a pool of AI subscription seats.

Usage:
  atrui <command> [flags]

Commands:
  init     create swarm/seats.yaml and swarm/TASKS.jsonl in this project
  start    start the swarm and the live dashboard on :3000
  status   print a summary of seats and tickets
  seats    list every seat and what it is doing
           (seats login <seat-id> signs a seat in)
  project  add, list or remove the projects one daemon looks after

Commands for agents (they talk to the running daemon):
  contract <package>        a package's public interface
  lock <filepath>           is this file in use by another ticket?
  emit <event> "<message>"  record an event
  ping --ask "<question>"   ask the orchestrator
  done --msg "<summary>"    check finished work before it is merged

Every command accepts --dir <folder> to point at another project.
Run "atrui <command> -h" for a command's own flags.
`

// command is the shape every subcommand shares.
type command func(args []string, stdout, stderr io.Writer) error

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one invocation and returns the process exit code:
// 0 for success, 1 for a failed command, 2 for a usage mistake.
func run(args []string, stdout, stderr io.Writer) int {
	commands := map[string]command{
		"init":   runInit,   // cmd:init
		"start":  runStart,  // cmd:start
		"status": runStatus, // cmd:status
		"seats":  runSeats,  // cmd:seats

		"contract": runContract, // cmd:contract
		"lock":     runLock,     // cmd:lock
		"emit":     runEmit,     // cmd:emit
		"ping":     runPing,     // cmd:ping
		"done":     runDone,     // cmd:done
		"project":  runProject,  // cmd:project
		"connect":  runConnect,  // cmd:connect
		"share":    runShare,    // cmd:share
	}

	if len(args) == 0 && isTerminal(stdout) {
		return exitCode("atrui", runHome(stdout, stderr), stderr)
	}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	name := args[0]
	if name == "help" || name == "-h" || name == "--help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	handler, ok := commands[name]
	if !ok {
		fmt.Fprintf(stderr, "atrui: unknown command %q\n\n%s", name, usage)
		return 2
	}

	return exitCode(name, handler(args[1:], stdout, stderr), stderr)
}

// exitCode turns a command's result into the process exit code.
func exitCode(name string, err error, stderr io.Writer) int {
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, new(usageError)):
		return 2 // the flag package already explained the mistake
	default:
		fmt.Fprintf(stderr, "atrui %s: %v\n", name, err)
		return 1
	}
}
