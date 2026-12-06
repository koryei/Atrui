// Package tui is Atrui's full-screen terminal workspace. It is where a person
// says what they want built and watches it happen, in plain words.
//
// Four views, switched with 1, 2, 3, 4 (or Tab):
//
//	1  Workspace   goals on the left, each cut into tasks; a live timeline of
//	               what is happening on the right; a prompt at the bottom
//	2  Providers   the connected AI services, today's spending against the cap,
//	               and a key to connect another
//	3  Projects    switch between projects, and make invite links for others
//	4  Swarm       the orchestrator's bar over every agent at work in its own
//	               pane, side by side, with the messages the agents pass to
//	               each other; p picks one project or all, r replays the
//	               recent past at 1x, 5x or 20x
//
// Before anything has been asked for, the workspace is the home canvas: the
// block wordmark, one composer, three ways to start, and what Atrui is
// spending. In the workspace just type: the prompt is always ready, Enter
// sends it as a new goal, the arrow keys pick a goal to look at. Typing @
// opens the file picker and typing / opens the command menu, both above the
// composer. ctrl+d unfolds the raw text and the change behind a step.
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
	"strings"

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
	//	budget <project> <dollars>         change a project's daily cap
	//	project list|add|remove            manage the registered projects
	Submit(ctx context.Context, command string) (string, error)
}

// Connector is an optional extra for a Source: the program that connects a
// new provider. When present, the Providers view offers a key for it. The
// screen steps aside while it runs and comes back after.
type Connector interface {
	ConnectCommand() *exec.Cmd
}

// FileLister is an optional extra for a Source: the project's files, so the
// @ picker can offer them while a goal is typed. Paths are relative to the
// project and use forward slashes. Without it the picker says so and the
// person types the path instead.
type FileLister interface {
	Files(ctx context.Context) ([]string, error)
}

// Differ is an optional extra for a Source: the change a commit made, as
// plain unified-diff text. The timeline shows it, colourised, behind ctrl+d.
// Without it a step still shows its plain sentence and its raw detail.
type Differ interface {
	Diff(ctx context.Context, commit string) (string, error)
}

// Starter is an optional extra for a Source: the project the screen should
// open on. A screen attached to a daemon that is already running uses it to
// show the project whose folder it was started in, instead of whichever
// project happens to come first. An empty name means "no preference".
type Starter interface {
	StartProject() string
}

// Rollbacker is an optional extra for a Source: undo every commit a goal made.
// The undo is a new commit rather than a rewrite, so the work stays in the
// history and can be brought back. Without it /rollback says so and does
// nothing.
type Rollbacker interface {
	RollbackGoal(ctx context.Context, goalID, by string) (string, error)
}

// Updater is an optional extra for a Source: the program that installs the
// newest Atrui. The screen steps aside while it runs, the same way it does for
// connecting a provider, because the update prints what it is doing. Without
// it /update says to run the command in a terminal.
type Updater interface {
	UpdateCommand() *exec.Cmd
}

// Preferencer is an optional extra for a Source: where the screen remembers
// how a person likes it drawn. Preferences returns the look and the font they
// picked last time, either of which may be empty for "no choice yet".
// SavePreferences is called whenever they pick a new one; an error is shown
// but never stops the screen, because a look that cannot be saved is still a
// look that can be used.
type Preferencer interface {
	Preferences() (look, font string)
	SavePreferences(look, font string) error
}

// Banner sets text in the block letters the home screen's wordmark is drawn
// in, one line per row, with the blank rows trimmed. It is exported so the
// places outside the screen that speak for Atrui — the Discord log, a release
// note — can use the same lettering instead of inventing their own.
func Banner(text string) string {
	return strings.Join(trimBlankRows(figFontFor(defaultFigFont).render(text)), "\n")
}

// New returns the screen's model. Tests use it directly; Run wraps it.
func New(src Source) tea.Model { return newModel(src) }

// Run shows the screen on out, reading keys from in, until the person quits
// or ctx ends. Pass nil for in and out to use the terminal.
func Run(ctx context.Context, src Source, in io.Reader, out io.Writer) error {
	return run(ctx, src, in, out)
}
