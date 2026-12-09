package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// askYes asks the person to type "yes" before anything is removed. It is a
// variable so tests can answer without a terminal.
var askYes = func(out io.Writer) (bool, error) {
	if !isTerminal(os.Stdin) {
		return false, errors.New("there is no terminal to ask on")
	}
	fmt.Fprint(out, "\nType yes to continue: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false, errors.New("no answer was given")
	}
	return strings.ToLower(strings.TrimSpace(line)) == "yes", nil
}

// runUninstall removes Atrui from this computer.
//
// It removes the program itself, and with --purge also Atrui's own settings
// folder. It never touches a git repository, a commit, or an AI account: those
// belong to the person, not to Atrui.
func runUninstall(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(stderr)
	purge := flags.Bool("purge", false, "also remove Atrui's settings, logs and spending ledger")
	yes := flags.Bool("yes", false, "do not ask for confirmation")
	if err := parseFlags(flags, args); err != nil {
		return err
	}

	target, err := runningProgram()
	if err != nil {
		return err
	}
	home, err := atruiHome()
	if err != nil {
		return err
	}

	// Checked before anything is removed, so a refusal leaves the computer
	// exactly as it was.
	if *purge {
		if err := checkPurgeable(home); err != nil {
			return fmt.Errorf("nothing was removed: %w", err)
		}
	}

	fmt.Fprintf(stdout, "This removes the Atrui program:\n  %s\n", target)
	if *purge {
		fmt.Fprintf(stdout, "and Atrui's own settings, logs and spending ledger:\n  %s\n", home)
	}
	fmt.Fprintln(stdout, "\nYour git repositories, their commits and your AI accounts are not touched.")

	if !*yes {
		ok, err := askYes(stdout)
		if err != nil {
			return fmt.Errorf("nothing was removed: %w. Run `atrui uninstall --yes` to skip the question", err)
		}
		if !ok {
			fmt.Fprintln(stdout, "Nothing was removed.")
			return nil
		}
		// The folder is checked again now that the person has answered. They
		// may have been asked a while ago, and something could have been
		// unpacked or cloned into it while the question was on screen; removing
		// it then would take more than Atrui's own settings.
		if *purge {
			if err := checkPurgeable(home); err != nil {
				return fmt.Errorf("nothing was removed: %w", err)
			}
		}
	}

	// On Unix the program can be removed while it is running; the file goes
	// away and this process keeps going until it exits.
	if err := os.Remove(target); err != nil {
		return fmt.Errorf("remove %s (try running with sudo): %w", target, err)
	}
	fmt.Fprintf(stdout, "Removed %s.\n", target)

	if *purge {
		if err := os.RemoveAll(home); err != nil {
			return fmt.Errorf("remove %s: %w", home, err)
		}
		fmt.Fprintf(stdout, "Removed %s.\n", home)
	} else {
		fmt.Fprintf(stdout, "Kept %s. Run `atrui uninstall --purge` to remove it too.\n", home)
	}
	fmt.Fprintln(stdout, "Atrui is uninstalled.")
	return nil
}
