package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/bus"
)

// These operations let a second `atrui` show the running swarm instead of
// failing with "another Atrui is already running". The screen that attaches
// asks the daemon for the same things a screen inside the daemon reads
// directly: the status, the project's files, the change behind a commit, the
// carrying out of a typed command, and the two one-tap controls a finished goal
// has in the browser.
//
// The daemon answers them from the fleet it already has, so an attached screen
// can never see a different picture from the one the daemon is working from,
// and can never act on a different one either.

// Operation names. They are prefixed so they cannot be confused with the
// commands agents type, which are plain words like "contract" and "lock".
const (
	opStatus   = "screen.status"
	opSubmit   = "screen.submit"
	opFiles    = "screen.files"
	opDiff     = "screen.diff"
	opRollback = "screen.rollback"
	opShip     = "screen.ship"
)

// registerScreen connects the operations an attached screen uses.
func (d *daemon) registerScreen(s bus.Server) {
	s.Handle(opStatus, d.handleStatus)
	s.Handle(opSubmit, d.handleSubmit)
	s.Handle(opFiles, d.handleFiles)
	s.Handle(opDiff, d.handleDiff)
	s.Handle(opRollback, d.handleRollback)
	s.Handle(opShip, d.handleShip)
}

// handleStatus returns the whole dashboard status as JSON. It is the same
// value the web dashboard is served, so the two can never disagree.
func (d *daemon) handleStatus(ctx context.Context, _ bus.Request) (string, error) {
	if d.fleet == nil {
		return "", errors.New("this Atrui has no projects to report on")
	}
	status, err := d.fleet.Status(ctx)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// handleSubmit carries out a line typed on an attached screen. The line
// travels in a named parameter rather than in the arguments, because a goal is
// one sentence and splitting it on spaces would lose its shape.
func (d *daemon) handleSubmit(ctx context.Context, req bus.Request) (string, error) {
	if d.fleet == nil {
		return "", errors.New("this Atrui has no projects to act on")
	}
	line := strings.TrimSpace(req.Params["line"])
	if line == "" {
		return "", errors.New("nothing was typed")
	}
	return d.fleet.Submit(ctx, line)
}

// handleFiles returns the project's files, one per line, for the @ picker.
func (d *daemon) handleFiles(ctx context.Context, _ bus.Request) (string, error) {
	if d.fleet == nil {
		return "", errors.New("this Atrui has no project to list")
	}
	files, err := d.fleet.Files(ctx)
	if err != nil {
		return "", err
	}
	return strings.Join(files, "\n"), nil
}

// handleDiff returns the change a commit made, as plain unified-diff text.
func (d *daemon) handleDiff(ctx context.Context, req bus.Request) (string, error) {
	if d.fleet == nil {
		return "", errors.New("this Atrui has no project to read")
	}
	if len(req.Args) != 1 {
		return "", errors.New("usage: screen.diff <commit>")
	}
	return d.fleet.Diff(ctx, req.Args[0])
}

// handleRollback undoes every commit a goal made. It reaches the same code the
// dashboard's button does, so a goal undone from a terminal and one undone from
// the browser end up the same way.
func (d *daemon) handleRollback(ctx context.Context, req bus.Request) (string, error) {
	if d.fleet == nil {
		return "", errors.New("this Atrui has no projects to act on")
	}
	goal, by, err := goalAndWho(req, opRollback)
	if err != nil {
		return "", err
	}
	return d.fleet.RollbackGoal(ctx, goal, by)
}

// handleShip sends one goal's commits to the trunk through a pull request.
func (d *daemon) handleShip(ctx context.Context, req bus.Request) (string, error) {
	if d.fleet == nil {
		return "", errors.New("this Atrui has no projects to act on")
	}
	goal, by, err := goalAndWho(req, opShip)
	if err != nil {
		return "", err
	}
	return d.fleet.ShipGoal(ctx, goal, by)
}

// goalAndWho reads the goal an operation acts on and who asked for it. The
// second argument is optional: a screen that does not name the person leaves it
// empty, and the record then says the action came from this computer.
func goalAndWho(req bus.Request, op string) (goal, by string, err error) {
	if len(req.Args) == 0 || strings.TrimSpace(req.Args[0]) == "" {
		return "", "", fmt.Errorf("usage: %s <goal> [who]", op)
	}
	if len(req.Args) > 1 {
		by = strings.TrimSpace(req.Args[1])
	}
	return strings.TrimSpace(req.Args[0]), by, nil
}
