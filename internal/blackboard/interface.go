// Package blackboard is the shared to-do board all agents work from. Tickets
// live in a plain text file (TASKS.jsonl, one JSON ticket per line) so humans
// can read and edit them and git can track them. The file is re-read on every
// operation, so tickets added by hand while the daemon runs are picked up and
// never overwritten.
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
	"fmt"
	"strings"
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

// Gate limits how many test commands run at the same time across the whole
// program. Acquire waits for a free place (or for ctx to end) and returns the
// function that gives the place back.
type Gate interface {
	Acquire(ctx context.Context) (release func(), err error)
}

// MergeRequest asks the board to land a finished ticket.
type MergeRequest struct {
	TicketID     string
	WorktreePath string
	Branch       string
	// Message is the commit message, in Conventional Commits format.
	Message string
	// TestGate, when set, makes the acceptance command wait for a free place
	// before it starts.
	TestGate Gate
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

	// RunnableTickets returns every ticket NextRunnableTicket could return,
	// in board order. The first entry is what NextRunnableTicket returns. It
	// lets the work loop skip a ticket that cannot start for a reason the
	// board does not know about (for example, all the paid accounts it needs
	// are resting) instead of stalling every ticket behind it. It returns an
	// empty list, not an error, when nothing can start.
	RunnableTickets() ([]Ticket, error)

	// MarkStatus moves a ticket to a new status and saves the board to disk.
	// Entering in_progress also counts one attempt. The note is kept for
	// humans, for example the reason a ticket was blocked.
	MarkStatus(id string, status Status, note string) error

	// CommitAndMerge commits the agent's work (every changed file must be inside
	// the ticket's file scope), rebases it onto main, runs the ticket's
	// acceptance command, and fast-forward merges it into main. If anything
	// fails, main is left untouched. It needs a board opened with OpenRepo.
	CommitAndMerge(ctx context.Context, req MergeRequest) (MergeResult, error)

	// RevertCommit undoes a merged commit with `git revert`.
	RevertCommit(ctx context.Context, sha string) error

	// Requeue puts a ticket back on the queue as todo, for example after a
	// rate limit (not the ticket's fault) or after a human unblocks it.
	// By default the attempt that was just spent is given back; with
	// resetAttempts the ticket starts again from zero attempts.
	Requeue(id, note string, resetAttempts bool) error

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

	// ErrNoRepo: the board was opened without a git repository, so it cannot merge.
	ErrNoRepo = errors.New("board has no git repository")
	// ErrNotOnMain: the main checkout is not on the main branch, so a
	// fast-forward merge would land somewhere unexpected.
	ErrNotOnMain = errors.New("main checkout is not on the main branch")
	// ErrNothingToCommit: the agent finished without changing any files.
	ErrNothingToCommit = errors.New("nothing to commit")
	// ErrOutOfScope: the agent changed files outside the ticket's file scope.
	// The error is a *ScopeViolationError listing them.
	ErrOutOfScope = errors.New("changes outside the ticket's file scope")
	// ErrMergeConflict: the branch could not be rebased onto main or
	// fast-forwarded. Nothing was merged.
	ErrMergeConflict = errors.New("merge conflict")
	// ErrAcceptanceFailed: the ticket's acceptance command did not pass.
	// The error is an *AcceptanceError carrying the command's output.
	ErrAcceptanceFailed = errors.New("acceptance command failed")
)

// ScopeViolationError lists the files a ticket changed outside its file scope.
type ScopeViolationError struct {
	Paths []string
}

func (e *ScopeViolationError) Error() string {
	return "changed files outside the file scope: " + strings.Join(e.Paths, ", ")
}

func (e *ScopeViolationError) Unwrap() error { return ErrOutOfScope }

// AcceptanceError reports a failed acceptance command. Output holds the end of
// what the command printed, which usually names the failing test.
type AcceptanceError struct {
	Cmd      string
	ExitCode int // -1 when the command timed out
	Output   string
}

func (e *AcceptanceError) Error() string {
	if e.ExitCode < 0 {
		return fmt.Sprintf("acceptance command %q timed out", e.Cmd)
	}
	return fmt.Sprintf("acceptance command %q exited with code %d", e.Cmd, e.ExitCode)
}

func (e *AcceptanceError) Unwrap() error { return ErrAcceptanceFailed }
