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

const usage = `Atrui - tell it what you want built; it plans, builds, tests and commits it.

Usage:
  atrui              open the workspace and type your goal
                     (the first time it helps you connect an AI service)
  atrui <command>    one of the commands below

Commands:
  connect  connect or add an AI service (a key, a login, or a gateway)
  share    make a link so a teammate can watch, or watch and add goals
  relay    open your dashboard from a phone or anywhere, with no port opened
  status   a short summary, without the full screen
  project  work on several projects at once
  update   install the newest Atrui
  uninstall  remove Atrui from this computer

More commands, for setting up by hand:
  init     create swarm/seats.yaml and swarm/TASKS.jsonl in this project
  start    run the work loop and the dashboard (--headless for plain output)
  seats    list the logins in use (seats login <seat-id> signs one in)
  serve-relay  host a relay for others (for example on Heroku)

Used by the workers themselves (they talk to the running program):
  contract <package>        a package's public interface
  lock <filepath>           is this file in use by another task?
  emit <event> "<message>"  record an event
  ping --ask "<question>"   ask the planner
  done --msg "<summary>"    check finished work before it is saved

In your goal you can mention @file paths and web links to attach them.
Every command accepts --dir <folder> to point at another project.
Run "atrui <command> -h" for a command's own flags.

Star this on GitHub: https://github.com/koryei/atrui
Made by Aarav Banshiwala / Koryei - koryei.tech - aarav.wtf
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

		"update":    runUpdate,    // cmd:update
		"uninstall": runUninstall, // cmd:uninstall

		"relay":       runRelay,      // cmd:relay
		"serve-relay": runServeRelay, // cmd:serve-relay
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
