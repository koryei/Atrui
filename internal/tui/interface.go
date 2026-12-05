// Package tui is Atrui's full-screen terminal workspace. It is where a person
// says what they want built and watches it happen, in plain words.
//
// Four views, switched with 1, 2, 3, 4 (or Tab):
//
//	1  Workspace   goals on the left, each cut into tasks; a live feed of what
//	               is happening on the right; a prompt at the bottom
//	2  Providers   the connected AI services, today's spending against the cap,
//	               and a key to connect another
//	3  Projects    switch between projects, and make invite links for others
//	4  Swarm       the orchestrator's bar over every agent at work in its own
//	               pane, side by side, with the messages the agents pass to
//	               each other; p picks one project or all, r replays the
//	               recent past at 1x, 5x or 20x
//
// In the workspace just type: the prompt is always ready, Enter sends it as a
// new goal, the arrow keys pick a goal to look at. On the other views q quits.
//
// The package knows nothing about pools, tickets or git. The program that uses
// it supplies a Source and the screen draws whatever the Source reports, which
// also makes it testable without a terminal: tests feed the model messages and
// read its View.
//
// This file is the package's whole public surface. Start with Run.
package tui

import (
	"context"
	"io"
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

// Source supplies the screen with data and carries out what the person types.
type Source interface {
	// Snapshot returns the current state; it uses the dashboard's status type.
	Snapshot(ctx context.Context) (web.Status, error)
	// Submit carries out a command from the screen and returns one plain line
	// to show. The commands are:
	//
	//	goal [@project] <what to build>    start a new goal
	//	share viewer|collaborator          make an invite link (the line is the link)
	Submit(ctx context.Context, command string) (string, error)
}

// Connector is an optional extra for a Source: the program that connects a
// new provider. When present, the Providers view offers a key for it. The
// screen steps aside while it runs and comes back after.
type Connector interface {
	ConnectCommand() *exec.Cmd
}

// Rollbacker is an optional extra for a Source: the program that can undo a
// goal's commits. When present, the command menu offers /rollback.
type Rollbacker interface {
	// RollbackGoal undoes every commit the goal made, in one new commit, and
	// returns one plain line to show.
	RollbackGoal(ctx context.Context, goalID, by string) (string, error)
}

// Updater is an optional extra for a Source: the program that installs a newer
// Atrui. When present, the command menu offers /update. The screen steps aside
// while it runs and comes back after.
type Updater interface {
	UpdateCommand() *exec.Cmd
}

// New returns the screen's model. Tests use it directly; Run wraps it.
func New(src Source) tea.Model { return newModel(src) }

// Run shows the screen on out, reading keys from in, until the person quits
// or ctx ends. Pass nil for in and out to use the terminal.
func Run(ctx context.Context, src Source, in io.Reader, out io.Writer) error {
	return run(ctx, src, in, out)
}
