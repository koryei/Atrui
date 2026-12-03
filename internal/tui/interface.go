// Package tui is Atrui's full-screen terminal view. It shows what the swarm is
// doing right now and lets a person steer it with a few typed commands.
//
// The screen has three tabs:
//
//	1  Live Threads      the tickets running now, on which account and model
//	2  Projects          the queue of every project, with spending today
//	3  Accounts & Cache  how fast each account burns its budget, and the
//	                     "Wrapped" scorecard (cache hit rate and friends)
//
// Keys: 1, 2, 3 or Tab switch tabs; ":" opens the command bar (":goal ...",
// ":budget <project> <usd>", ":project add|list|remove ..."); Esc closes it;
// "q" quits.
//
// The package knows nothing about pools or tickets. The program that uses it
// supplies a Source, and the screen draws whatever the Source reports. That is
// also what makes it testable without a terminal: tests feed the model
// messages and read its View.
//
// This file is the package's whole public surface. Start with Run.
package tui

import (
	"context"
	"io"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

// Source supplies the screen with data and carries out typed commands.
type Source interface {
	// Snapshot returns the current state; it uses the dashboard's status type.
	Snapshot(ctx context.Context) (web.Status, error)
	// Submit runs a command typed in the command bar (without the colon) and
	// returns a one-line answer to show.
	Submit(ctx context.Context, command string) (string, error)
}

// New returns the screen's model. Tests use it directly; Run wraps it.
func New(src Source) tea.Model { return newModel(src) }

// Run shows the screen on out, reading keys from in, until the person quits
// or ctx ends. Pass nil for in and out to use the terminal.
func Run(ctx context.Context, src Source, in io.Reader, out io.Writer) error {
	return run(ctx, src, in, out)
}
