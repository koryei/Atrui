// Package blackboard is the shared to-do board all agents work from. Tickets
// live in a plain text file (TASKS.jsonl, one JSON ticket per line) so humans
// can read and edit them and git can track them.
//
// The board decides which ticket is safe to start next: its dependencies must
// be done and its file scope must not overlap any ticket already in progress.
// It also owns the two git operations that finish a ticket: merging the
// finished work, and reverting it if it turns out to be bad.
//
// This file is the package's whole public surface. Start with Open.
package blackboard

import (
	"context"
	"errors"
	"time"
)

// Status is where a ticket is in its life.
type Status string

// The ticket statuses.
const (
	StatusTodo       Status = "todo"
	StatusInProgress Status = "in_progress"
	StatusDone       Status = "done"
	StatusBlocked    Status = "blocked"
)

// MaxAttempts is how many times a ticket may fail before the orchestrator
// should block it and ask a human for help.
const MaxAttempts = 3

// Ticket is one atomic unit of work.
type Ticket struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// Role is the kind of seat that should work on it (matches pool roles).
	Role   string `json:"role"`
	Status Status `json:"status"`
	// FileScope lists the files or folders the ticket may change. Tickets with
	// overlapping scopes never run at the same time.
	FileScope []string `json:"file_scope"`
	// DependsOn lists ticket IDs that must be done first.
	DependsOn []string `json:"depends_on,omitempty"`
	// AcceptanceCmd is the acceptance gate: a shell command that must exit 0
	// before the work is merged.
	AcceptanceCmd string `json:"acceptance_cmd,omitempty"`
	// Attempts counts how many times the ticket has been started.
	Attempts int    `json:"attempts"`
	Note     string `json:"note,omitempty"`
}

// MergeRequest asks the board to land a finished ticket.
type MergeRequest struct {
	TicketID     string
	WorktreePath string
	Branch       string
	// Message is the commit message, in Conventional Commits format.
	Message string
}

// MergeResult describes a landed ticket.
type MergeResult struct {
	CommitSHA string
	MergedAt  time.Time
}

// Commit is one entry in the recent history shown on the dashboard.
type Commit struct {
	SHA      string    `json:"sha"`
	Subject  string    `json:"subject"`
	TicketID string    `json:"ticket_id,omitempty"`
	At       time.Time `json:"at"`
}

// Board is the ticket queue. All methods are safe for concurrent use.
type Board interface {
	// NextRunnableTicket returns the first todo ticket whose dependencies are
	// done and whose file scope is free. It returns ErrNoRunnableTicket when
	// nothing can start right now. It does not change the ticket: call
	// MarkStatus to claim it.
	NextRunnableTicket() (Ticket, error)

	// MarkStatus moves a ticket to a new status and saves the board to disk.
	// Entering in_progress also counts one attempt. The note is kept for
	// humans, for example the reason a ticket was blocked.
	MarkStatus(id string, status Status, note string) error

	// CommitAndMerge runs the ticket's test gate, then fast-forward merges its
	// branch.
	CommitAndMerge(ctx context.Context, req MergeRequest) (MergeResult, error)

	// RevertCommit undoes a merged commit with `git revert`.
	RevertCommit(ctx context.Context, sha string) error

	// ListTickets returns every ticket in file order.
	ListTickets() ([]Ticket, error)

	// RecentCommits returns up to limit recent atomic commits, newest first.
	RecentCommits(limit int) ([]Commit, error)
}

// Errors returned by a Board. Test for them with errors.Is.
var (
	ErrNoRunnableTicket = errors.New("no runnable ticket")
	ErrUnknownTicket    = errors.New("unknown ticket")
	ErrInvalidStatus    = errors.New("invalid status")
	// ErrNotImplemented marks the git operations that are still Pass 1 stubs.
	ErrNotImplemented = errors.New("not implemented yet")
)
