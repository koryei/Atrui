// Package web serves the read-only live status page on :3000: a single dark
// page, embedded in the binary, that asks /api/status every two seconds. It
// shows seat states with live cooldown timers, active worktrees, the ticket
// board and recent commits. There are no logins and nothing on the page can
// change anything.
//
// The package knows nothing about the other packages. The caller supplies a
// StatusProvider that fills in the Status snapshot, so the dashboard stays
// decoupled from how the data is gathered.
//
// This file is the package's whole public surface. Start with StartServer.
package web

import (
	"context"
	"time"
)

// DefaultAddr is where the dashboard listens unless told otherwise.
const DefaultAddr = ":3000"

// Status is one snapshot of everything the dashboard shows. It is sent to the
// browser as JSON.
type Status struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Seats       []SeatView     `json:"seats"`
	Tickets     []TicketView   `json:"tickets"`
	Worktrees   []WorktreeView `json:"worktrees"`
	Commits     []CommitView   `json:"commits"`
}

// SeatView is one row of the seat table.
type SeatView struct {
	ID             string    `json:"id"`
	Role           string    `json:"role"`
	Provider       string    `json:"provider"`
	State          string    `json:"state"`
	CooldownUntil  time.Time `json:"cooldown_until,omitzero"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`
	UsageInWindow  int       `json:"usage_in_window"`
}

// TicketView is one row of the ticket table.
type TicketView struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
}

// WorktreeView is one active sandbox environment.
type WorktreeView struct {
	TicketID  string   `json:"ticket_id"`
	Path      string   `json:"path"`
	Branch    string   `json:"branch"`
	FileScope []string `json:"file_scope"`
	// CreatedAt lets the page show how long the worktree has been running.
	CreatedAt time.Time `json:"created_at,omitzero"`
}

// CommitView is one recent atomic commit.
type CommitView struct {
	SHA      string    `json:"sha"`
	Subject  string    `json:"subject"`
	TicketID string    `json:"ticket_id,omitempty"`
	At       time.Time `json:"at"`
}

// StatusProvider builds a fresh Status each time the page asks. It may be
// called from many requests at once.
type StatusProvider interface {
	Status(ctx context.Context) (Status, error)
}

// Server is a running dashboard.
type Server interface {
	// Addr is the address actually being listened on, for example
	// "127.0.0.1:3000". Useful when the requested port was 0.
	Addr() string

	// Shutdown stops the server, waiting for requests in flight until ctx ends.
	Shutdown(ctx context.Context) error
}
