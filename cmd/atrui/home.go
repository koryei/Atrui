package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/koryei/atrui/internal/connect"
)

// runHome is what a bare `atrui` does on a terminal. A project with nothing
// connected yet is walked through setup first; after that the workspace opens.
func runHome(stdout, stderr io.Writer) error {
	const dir = "."
	if !connect.Configured(dir) {
		// Keys already sitting in .env connect themselves: nothing to type.
		if autoConnect(context.Background(), dir, stdout) > 0 {
			fmt.Fprintln(stdout)
		}
	}
	if !connect.Configured(dir) {
		connected, err := newWizard(dir, os.Stdin, stdout).run(context.Background())
		if err != nil {
			return err
		}
		if connected == 0 {
			fmt.Fprintln(stdout, "\nNothing is connected yet. Run `atrui connect` whenever you have a key or a login ready.")
			return nil
		}
		fmt.Fprintln(stdout)
	}
	if err := ensureBoard(dir); err != nil {
		return err
	}
	return runStart(nil, stdout, stderr)
}

// ensureBoard makes sure the project has an empty task list, so a project set
// up by the wizard (which never ran `atrui init`) can start straight away.
func ensureBoard(dir string) error {
	// Run-time state (the money ledger, worktrees) must never be committed.
	if _, err := ensureIgnored(dir, stateDirName+"/"); err != nil {
		return err
	}
	path := filepath.Join(dir, swarmDirName, "TASKS.jsonl")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o644)
}

// validateKey is how a key is checked; tests replace it so they never reach
// a real provider.
var validateKey = connect.Validate

// validateBedrockKey checks an AWS credential, which has more than one part.
var validateBedrockKey = connect.ValidateConnection

// autoConnectWait is how long the whole check of found keys may take. A slow
// or offline provider must not hold up opening the workspace.
const autoConnectWait = 10 * time.Second

// autoConnect connects every provider whose key is already in .env, checking
// each key first and saying plainly what it found. It returns how many
// providers were connected; the caller falls back to the guided setup when
// that is zero.
func autoConnect(ctx context.Context, dir string, out io.Writer) int {
	found := connect.Detect(dir)
	if len(found) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, autoConnectWait)
	defer cancel()

	connected := 0
	for _, f := range found {
		usable, problems := checkKeys(ctx, f)
		for _, problem := range problems {
			fmt.Fprintf(out, "✗ %s: %s\n", f.Name, problem)
		}
		if len(usable.Keys) == 0 {
			continue
		}
		if _, err := connect.Adopt(dir, usable); err != nil {
			fmt.Fprintf(out, "✗ %s: could not set it up (%v)\n", f.Name, err)
			continue
		}
		fmt.Fprintf(out, "✓ %s: %s found in .env\n", f.Name, plural(len(usable.Keys), "key"))
		connected++
	}
	return connected
}

// checkKeys asks the provider whether each key works and returns the ones that
// do, with a plain sentence for each that does not. A provider that cannot be
// reached (no network yet) is given the benefit of the doubt: the key is kept.
func checkKeys(ctx context.Context, f connect.Found) (connect.Found, []string) {
	usable := f
	usable.Vars, usable.Keys = nil, nil
	var problems []string
	for i, key := range f.Keys {
		err := validateKey(ctx, f.Kind, f.Address, key)
		switch {
		case err == nil, errors.Is(err, connect.ErrUnreachable):
		default:
			problems = append(problems, fmt.Sprintf("%s was not accepted. %v", f.Vars[i], err))
			continue
		}
		usable.Vars, usable.Keys = append(usable.Vars, f.Vars[i]), append(usable.Keys, key)
	}
	return usable, problems
}
