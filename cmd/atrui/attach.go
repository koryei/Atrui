package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/projects"
	"github.com/koryei/atrui/internal/tui"
	"github.com/koryei/atrui/internal/web"
)

// Two Atrui processes cannot share the sockets, and a person who types `atrui`
// in a second folder wants to see the swarm, not an error. So when a daemon is
// already answering, this one attaches to it: the screen is drawn here, and
// every question and every command goes over the control socket to the daemon
// that is already working. The control socket is separate from the one agents
// are told about, so only the owner can drive the screen operations.
//
// The attached screen is a client, not a second daemon. It runs no work loops,
// serves no dashboard, and stops nothing when it quits.

// How long a single request to the daemon may take. A status read is a few
// milliseconds; a typed command can plan a goal, so it gets longer; undoing or
// sending a goal runs git over its commits and pushes a branch, which is slower
// still.
const (
	attachStatusWait  = 5 * time.Second
	attachSubmitWait  = 60 * time.Second
	attachGoalActWait = 2 * time.Minute
)

// socketSource is a tui.Source that reads and acts through the daemon's
// control socket.
type socketSource struct {
	// sock is the control socket's path, never the agent socket's.
	sock string
	// project is the project the screen opens on, when the folder this was
	// started in is one of the daemon's projects.
	project string
}

var (
	_ tui.Source      = socketSource{}
	_ tui.FileLister  = socketSource{}
	_ tui.Differ      = socketSource{}
	_ tui.Starter     = socketSource{}
	_ tui.Rollbacker  = socketSource{}
	_ tui.Preferencer = socketSource{}
)

// Snapshot asks the daemon for the status the dashboard is served.
func (s socketSource) Snapshot(ctx context.Context) (web.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, attachStatusWait)
	defer cancel()
	reply, err := bus.Call(ctx, s.sock, bus.Request{Op: opStatus})
	if err != nil {
		return web.Status{}, err
	}
	if !reply.OK {
		return web.Status{}, errors.New(reply.Error)
	}
	var status web.Status
	if err := json.Unmarshal([]byte(reply.Output), &status); err != nil {
		return web.Status{}, fmt.Errorf("the daemon's status was not understood: %w", err)
	}
	return status, nil
}

// Submit carries out a typed line on the daemon.
func (s socketSource) Submit(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, attachSubmitWait)
	defer cancel()
	reply, err := bus.Call(ctx, s.sock, bus.Request{Op: opSubmit, Params: map[string]string{"line": command}})
	if err != nil {
		return "", err
	}
	if !reply.OK {
		return "", errors.New(reply.Error)
	}
	return reply.Output, nil
}

// Files asks the daemon for the project's files, for the @ picker.
func (s socketSource) Files(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, attachStatusWait)
	defer cancel()
	reply, err := bus.Call(ctx, s.sock, bus.Request{Op: opFiles})
	if err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, errors.New(reply.Error)
	}
	if strings.TrimSpace(reply.Output) == "" {
		return nil, nil
	}
	return strings.Split(reply.Output, "\n"), nil
}

// Diff asks the daemon for the change a commit made.
func (s socketSource) Diff(ctx context.Context, commit string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, attachStatusWait)
	defer cancel()
	reply, err := bus.Call(ctx, s.sock, bus.Request{Op: opDiff, Args: []string{commit}})
	if err != nil {
		return "", err
	}
	if !reply.OK {
		return "", errors.New(reply.Error)
	}
	return reply.Output, nil
}

// StartProject makes the attached screen open on the folder it was started in,
// when that folder is one of the daemon's projects.
func (s socketSource) StartProject() string { return s.project }

// RollbackGoal undoes every commit a goal made, through the daemon that owns
// the project. An attached screen is a client, so it must not touch the
// repository itself: the daemon does it, with the same code the dashboard's
// button uses.
func (s socketSource) RollbackGoal(ctx context.Context, goalID, by string) (string, error) {
	return s.actOnGoal(ctx, attachGoalActWait, bus.Request{Op: opRollback, Args: []string{goalID, by}})
}

// ShipGoal sends one goal's commits to the trunk through a pull request, again
// through the daemon, so the goal can be finished from an attached screen and
// not only from the browser.
func (s socketSource) ShipGoal(ctx context.Context, goalID, by string) (string, error) {
	return s.actOnGoal(ctx, attachGoalActWait, bus.Request{Op: opShip, Args: []string{goalID, by}})
}

// actOnGoal sends one operation about a goal and returns what it printed.
func (s socketSource) actOnGoal(ctx context.Context, wait time.Duration, req bus.Request) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	reply, err := bus.Call(ctx, s.sock, req)
	if err != nil {
		return "", err
	}
	if !reply.OK {
		return "", errors.New(reply.Error)
	}
	return reply.Output, nil
}

// Preferences makes an attached screen a tui.Preferencer too. The look and the
// font are kept in Atrui's own settings folder rather than in the daemon, and
// both screens run as the same person on the same computer, so there is nothing
// to ask over the socket: the file is read here.
func (s socketSource) Preferences() (look, font string) { return readUIPrefs() }

// SavePreferences remembers the choice for next time, in the same file the
// daemon reads, so a look picked in an attached screen is the look the next
// screen opens with.
func (s socketSource) SavePreferences(look, font string) error { return writeUIPrefs(look, font) }

// attachToRunning shows the running swarm when a daemon already holds the
// socket. It reports whether it attached; when nothing is listening it returns
// false and the caller starts a daemon of its own.
func attachToRunning(ctx context.Context, sock, dir string, in io.Reader, out io.Writer) (bool, error) {
	if !daemonAnswers(ctx, sock) {
		return false, nil
	}
	src := socketSource{sock: sock}
	// The folder this was started in may already be a project, in which case
	// the screen opens on it rather than on whichever project comes first.
	if name, ok := projectForFolder(dir); ok {
		src.project = name
	} else if name := offerToRegister(ctx, sock, dir, in, out); name != "" {
		src.project = name
	}
	fmt.Fprintln(out, "Atrui is already running. Showing it from here; quitting this screen leaves it running.")
	return true, tui.Run(ctx, src, nil, nil)
}

// daemonAnswers says whether something is listening on the socket and willing
// to answer. A stale socket file from a daemon that died does not count, which
// is what lets the caller start a fresh daemon in that case.
func daemonAnswers(ctx context.Context, sock string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	reply, err := bus.Call(ctx, sock, bus.Request{Op: bus.OpProbe})
	return err == nil && reply.OK
}

// projectForFolder finds the registered project whose folder is dir, so an
// attached screen opens on the project the person is standing in.
func projectForFolder(dir string) (string, bool) {
	reg, err := projects.Open("")
	if err != nil {
		return "", false
	}
	list, err := reg.List()
	if err != nil {
		return "", false
	}
	for _, p := range list {
		if absSame(p.Path, dir) {
			return p.Name, true
		}
	}
	return "", false
}

// offerToRegister asks whether the folder this was started in should become a
// project. It only asks when the folder is not one already, and only when
// there is a person at a terminal to answer; a piped run is left alone.
func offerToRegister(ctx context.Context, sock, dir string, in io.Reader, out io.Writer) string {
	if in == nil || !isTerminal(out) {
		return ""
	}
	fmt.Fprintf(out, "\n%s is not one of Atrui's projects yet. Add it? [y/N] ", dir)
	var answer string
	if _, err := fmt.Fscanln(in, &answer); err != nil {
		fmt.Fprintln(out)
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
	default:
		return ""
	}
	reply, err := bus.Call(ctx, sock, bus.Request{
		Op:     opSubmit,
		Params: map[string]string{"line": "project add " + dir},
	})
	if err != nil || !reply.OK {
		reason := "the daemon did not answer"
		if err != nil {
			reason = err.Error()
		} else if reply.Error != "" {
			reason = reply.Error
		}
		fmt.Fprintf(out, "Could not add it: %s\n", reason)
		return ""
	}
	fmt.Fprintln(out, reply.Output)
	if name, ok := projectForFolder(dir); ok {
		return name
	}
	return ""
}
