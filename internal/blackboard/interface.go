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
	// Complex marks a ticket that needs more careful work: its runs think
	// harder, and in moonshot or catch-up mode it may go to a stronger model.
	Complex bool `json:"complex,omitempty"`
	// Tier pins the lowest model tier the ticket may run on ("tier3_astra" for
	// the strongest). Empty leaves the choice to the routing rule.
	Tier string `json:"tier,omitempty"`
	// Thread names the goal this ticket was planned from. Tickets written by
	// hand have none.
	Thread string `json:"thread,omitempty"`
	// Wave is which round of its goal this ticket belongs to: 1 for the tasks
	// first planned, then one more for each round of gaps and fixes the audit
	// asked for. Zero means the ticket was not planned in rounds.
	Wave int `json:"wave,omitempty"`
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
	// Target is the branch the work lands on. Empty means main (the branch the
	// main checkout is on). Any other branch, such as an integration branch
	// called "stage", is moved forward without being checked out, and is
	// created from main the first time it is needed.
	Target string
	// FailedCheck, when not empty, says the agent's own last test run failed
	// and was never followed by a passing one. The harness records exit codes;
	// this field lets Go refuse the work instead of trusting the agent's word.
	FailedCheck string
	// Setup, when not empty, runs in the ticket's worktree just before the
	// acceptance command, inside the same test-gate place. It makes a fresh
	// checkout able to run the tests, for example by installing the project's
	// dependencies, which a new git worktree never has.
	Setup string
	// RebaseCheck, when not empty, is a fast compile/typecheck command run
	// inside the merge lock only if the target branch moved while the full
	// acceptance command was running outside the lock.
	RebaseCheck string
	// AuthorName and AuthorEmail, when set, supply GIT_AUTHOR_NAME and
	// GIT_AUTHOR_EMAIL for the ticket commit (and matching committer identity
	// when none is configured) so commits are attributed to the human owner.
	AuthorName  string
	AuthorEmail string
	// CoAuthors lists "Name <email>" identities appended as Co-authored-by
	// trailers on the ticket commit (for example the worker role/ID and model).
	CoAuthors []string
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
	// the ticket's file scope), rebases it onto the target branch (main unless
	// req.Target says otherwise), runs the ticket's acceptance command, and
	// fast-forwards the target to it. If anything fails, the target is left
	// untouched. Work that is empty, adds a stub marker, leaves the file scope
	// or ends on a failed check is refused with ErrUnresolvedBlocker. It needs
	// a board opened with OpenRepo.
	CommitAndMerge(ctx context.Context, req MergeRequest) (MergeResult, error)

	// AddTicket appends a new ticket to the board, for example one the
	// orchestrator split off a larger goal. Its status starts as todo and its
	// id must not be taken yet.
	AddTicket(t Ticket) error

	// RevertCommit undoes a merged commit with `git revert`.
	RevertCommit(ctx context.Context, sha string) error

	// RevertCommits undoes several commits of one branch (for example every
	// commit a goal made on stage) in a single new commit, all or nothing: if
	// any of them cannot be undone cleanly, nothing changes. It returns the new
	// commit's id.
	RevertCommits(ctx context.Context, req RevertRequest) (string, error)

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

// RevertRequest names the commits to undo and where.
type RevertRequest struct {
	// Branch is the branch that holds the commits ("main" or "stage").
	Branch string
	// Commits are the commits to undo, in any order. Every one must already be
	// part of Branch.
	Commits []string
	// Subject is the new commit's first line (at most 72 characters; longer
	// is shortened).
	Subject string
	// Body explains why, in the commit message.
	Body string
}

// Errors returned by a Board. Test for them with errors.Is.
var (
	ErrNoRunnableTicket = errors.New("no runnable ticket")
	ErrUnknownTicket    = errors.New("unknown ticket")
	ErrInvalidStatus    = errors.New("invalid status")
	ErrInvalidFileScope = errors.New("invalid file scope")

	// ErrNoRepo: the board was opened without a git repository, so it cannot merge.
	ErrNoRepo = errors.New("board has no git repository")
	// ErrNotOnMain: the main checkout is not on the main branch, so a
	// fast-forward merge would land somewhere unexpected.
	ErrNotOnMain = errors.New("main checkout is not on the main branch")
	// ErrNothingToCommit: the agent finished without changing any files.
	// It also matches ErrUnresolvedBlocker.
	ErrNothingToCommit = errors.New("nothing to commit")
	// ErrUnresolvedBlocker: the agent said it was done, but the work shows it
	// is not: nothing changed, a placeholder such as "// TODO" or
	// panic("not implemented") was added, files outside the scope were
	// touched, or its last test run failed. The error is a *BlockerError
	// (or wraps ErrNothingToCommit / *ScopeViolationError).
	ErrUnresolvedBlocker = errors.New("unresolved blocker")
	// ErrOutOfScope: the agent changed files outside the ticket's file scope.
	// The error is a *ScopeViolationError listing them.
	ErrOutOfScope = errors.New("changes outside the ticket's file scope")
	// ErrCannotRevert: the commits could not all be undone cleanly (a later
	// change builds on them, or one of them is not on the branch). Nothing was
	// changed.
	ErrCannotRevert = errors.New("cannot undo these commits cleanly")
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

// Unwrap lets the error match both ErrOutOfScope and ErrUnresolvedBlocker.
func (e *ScopeViolationError) Unwrap() []error {
	return []error{ErrOutOfScope, ErrUnresolvedBlocker}
}

// BlockerError explains why finished-looking work was refused.
type BlockerError struct {
	// Reason is a sentence the next attempt (and a human) can act on.
	Reason string
	// Lines lists the offending added lines, as "file: text", when there are any.
	Lines []string
}

func (e *BlockerError) Error() string {
	if len(e.Lines) == 0 {
		return "unresolved blocker: " + e.Reason
	}
	return "unresolved blocker: " + e.Reason + ": " + strings.Join(e.Lines, "; ")
}

func (e *BlockerError) Unwrap() error { return ErrUnresolvedBlocker }

// AcceptanceError reports a failed acceptance command (or the setup step that
// comes before it). Output holds the end of what the command printed, which
// usually names the failing test.
type AcceptanceError struct {
	Cmd      string
	ExitCode int // -1 when the command timed out
	Output   string
	// Setup is true when Cmd was the worktree's setup step, not the tests.
	Setup bool
}

func (e *AcceptanceError) Error() string {
	what := "acceptance command"
	if e.Setup {
		what = "setup command"
	}
	if e.ExitCode < 0 {
		return fmt.Sprintf("%s %q timed out", what, e.Cmd)
	}
	return fmt.Sprintf("%s %q exited with code %d", what, e.Cmd, e.ExitCode)
}

// Environment is true when the command failed because this computer cannot run
// it (a program it needs is not installed or not allowed to start), not
// because the agent's work is wrong. Shells report that as exit code 127
// ("command not found") or 126 ("cannot execute"). Trying again, or asking
// an agent to try again, can never fix it; only the person at this computer can.
func (e *AcceptanceError) Environment() bool {
	return e.ExitCode == 127 || e.ExitCode == 126
}

func (e *AcceptanceError) Unwrap() error { return ErrAcceptanceFailed }

// FailureKind says why an attempt at a ticket failed, so that each cause gets
// the right response instead of the same three tries.
type FailureKind string

// The kinds of failure.
const (
	// FailureImpossible: the agent did no work and said, in its own words, that
	// the task cannot be done here (for example it needs a real outside
	// service). More tries would only repeat the same answer and cost money.
	FailureImpossible FailureKind = "impossible_task"
	// FailureTestRepeat: the same test failed in two attempts running. A third
	// attempt without a new idea would fail the same way.
	FailureTestRepeat FailureKind = "test_repeat"
	// FailureEnvironment: this computer cannot run the tests or the setup step
	// (a missing program). Only a person can fix it.
	FailureEnvironment FailureKind = "env_error"
	// FailureTransient: a hiccup that is likely to pass by itself, such as a
	// network error, a timeout or a provider outage.
	FailureTransient FailureKind = "transient"
	// FailureOther: anything else, including a first-time failing test. These
	// keep the ordinary retries.
	FailureOther FailureKind = "other"
)

// Stops says whether a failure of this kind should end the retries now.
func (k FailureKind) Stops() bool {
	return k == FailureImpossible || k == FailureTestRepeat || k == FailureEnvironment
}

// Failure is a classified failed attempt.
type Failure struct {
	Kind FailureKind
	// Signature identifies what failed (the failing test or message, without
	// numbers or timings), so two attempts can be compared. Empty when the
	// failure has no stable identity.
	Signature string
}

// ClassifyFailure decides what kind of failure an attempt ended in.
//
// err is why the attempt failed. agentWords is what the agent said when it
// finished (empty if it never ran). previous is the Signature of the ticket's
// last failed attempt, or empty on the first.
func ClassifyFailure(err error, agentWords, previous string) Failure {
	return classifyFailure(err, agentWords, previous)
}

// TellingLine picks the one line of a command's output that best says what
// went wrong. The last line is often only a tip or a summary footer (vitest
// ends with a hint about worker reuse), so, looking back from the end, a line
// that names a failed test wins, then one that mentions an error, and
// otherwise the last line with any words in it. It returns "" for empty output.
func TellingLine(output string) string { return tellingLine(output) }

// SignatureOfNote returns the Signature of the failure that a ticket's Note
// describes, or "" when the note holds none. It lets a repeated failure be
// spotted even after the program has restarted.
func SignatureOfNote(note string) string { return signatureOfNote(note) }

// ValidScopePath reports whether entry is a safe relative file or folder path
// for a ticket's FileScope. It allows only [A-Za-z0-9._/@+-] and rejects empty
// strings, leading slashes or hyphens, ".." or "." segments, double slashes,
// and control or shell characters.
func ValidScopePath(entry string) bool {
	if entry == "" || entry[0] == '/' || entry[0] == '-' || strings.Contains(entry, "..") {
		return false
	}
	for i := 0; i < len(entry); i++ {
		c := entry[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '/' || c == '@' || c == '+' || c == '-') {
			return false
		}
	}
	trimmed := strings.TrimSuffix(entry, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
