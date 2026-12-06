package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/koryei/atrui/internal/bus"
)

// These operations let a second `atrui` show the running swarm instead of
// failing with "another Atrui is already running". The screen that attaches
// asks the daemon for the same four things a screen inside the daemon reads
// directly: the status, the project's files, the change behind a commit, and
// the carrying out of a typed command.
//
// The daemon answers them from the fleet it already has, so an attached screen
// can never see a different picture from the one the daemon is working from.

// Operation names. They are prefixed so they cannot be confused with the
// commands agents type, which are plain words like "contract" and "lock".
const (
	opStatus = "screen.status"
	opSubmit = "screen.submit"
	opFiles  = "screen.files"
	opDiff   = "screen.diff"
)

// registerScreen connects the four operations an attached screen uses.
func (d *daemon) registerScreen(s bus.Server) {
	s.Handle(opStatus, d.handleStatus)
	s.Handle(opSubmit, d.handleSubmit)
	s.Handle(opFiles, d.handleFiles)
	s.Handle(opDiff, d.handleDiff)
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
