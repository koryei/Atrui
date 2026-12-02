package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

// swarmDirName is the folder (inside the project) holding seats.yaml and TASKS.jsonl.
const swarmDirName = "swarm"

// app is the wiring point: it owns one instance of each black-box package and
// is the only place that knows how they are connected. The packages themselves
// never import each other's internals, only their public contracts.
type app struct {
	dir      string
	pool     pool.Pool
	board    blackboard.Board
	env      sandbox.Environment
	harness  harness.Harness
	notifier notify.Notifier
}

// newApp builds every component for the project in dir. It only reads files;
// it never starts agents or changes anything on disk.
//
// Notifications are configured from the environment so that webhook secrets
// never have to be written into a file that could be committed:
//
//	ATRUI_NOTIFY_PROVIDER  console (default), discord or telegram
//	ATRUI_WEBHOOK_URL      the webhook address for discord or telegram
func newApp(dir string) (*app, error) {
	seats, err := pool.Load(filepath.Join(dir, swarmDirName, "seats.yaml"))
	if err != nil {
		return nil, withInitHint(err)
	}
	board, err := blackboard.Open(filepath.Join(dir, swarmDirName, "TASKS.jsonl"))
	if err != nil {
		return nil, withInitHint(err)
	}
	notifier, err := notify.New(notify.Config{
		Provider:   notify.Provider(os.Getenv("ATRUI_NOTIFY_PROVIDER")),
		WebhookURL: os.Getenv("ATRUI_WEBHOOK_URL"),
		Out:        os.Stderr,
	})
	if err != nil {
		return nil, err
	}

	return &app{
		dir:      dir,
		pool:     seats,
		board:    board,
		env:      sandbox.New(filepath.Join(dir, ".atrui", "worktrees")),
		harness:  harness.New(),
		notifier: notifier,
	}, nil
}

// withInitHint turns "file not found" into advice a newcomer can act on.
func withInitHint(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w\n  hint: run `atrui init` in this project first (or pass --dir)", err)
	}
	return err
}

// newFlagSet creates the flag set every command shares: --dir picks the
// project folder.
func newFlagSet(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", ".", "project folder that holds (or will hold) the swarm/ folder")
	return flags, dir
}

// usageError marks a mistake in the flags a person typed. The flag package has
// already printed an explanation, so the caller only needs the exit code.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// parseFlags parses args, flagging genuine mistakes as usageError while letting
// a plain -h pass through as flag.ErrHelp.
func parseFlags(flags *flag.FlagSet, args []string) error {
	err := flags.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	return usageError{err}
}
