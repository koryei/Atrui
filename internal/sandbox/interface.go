// Package sandbox gives each ticket its own isolated working folder to run an
// agent in, so several agents can work side by side without trampling each
// other's files.
//
// To prevent two agents from editing the same files, every environment claims
// a "file scope" (a list of files or folders). Two environments whose scopes
// overlap cannot exist at the same time; the second CreateEnv is refused.
//
// This file is the package's whole public surface. Environments are local git
// worktrees (NewWorktree), or plain folders for tests (New); the Environment
// interface lets a remote VM backend slot in later without touching callers.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Spec describes the environment a ticket needs.
type Spec struct {
	// TicketID names the environment. It must be a plain name with no path
	// separators, and only one environment per ticket can exist at a time.
	TicketID string
	// BaseBranch is the branch the ticket's work branches from (default "main").
	BaseBranch string
	// FileScope lists the files or folders (relative to the repo root) the
	// agent may change, for example "internal/pool/". It must not be empty.
	FileScope []string
}

// Env is a live environment.
type Env struct {
	// ID is the handle used with RunCmd and DestroyEnv. It equals the ticket ID.
	ID        string    `json:"id"`
	TicketID  string    `json:"ticket_id"`
	Path      string    `json:"path"`
	Branch    string    `json:"branch"`
	FileScope []string  `json:"file_scope"`
	CreatedAt time.Time `json:"created_at"`
}

// CmdResult is the outcome of a command run inside an environment. A command
// that ran and failed is not a Go error: look at ExitCode.
type CmdResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	Duration time.Duration
}

// ScopeConflict says that a requested path is already claimed by another
// environment.
type ScopeConflict struct {
	Path   string `json:"path"`
	HeldBy string `json:"held_by"` // ID of the environment holding the claim
}

// ScopeError is returned by CreateEnv when the requested scope collides with
// environments that already exist. It matches ErrScopeConflict via errors.Is.
type ScopeError struct {
	Conflicts []ScopeConflict
}

func (e *ScopeError) Error() string {
	parts := make([]string, len(e.Conflicts))
	for i, c := range e.Conflicts {
		parts[i] = fmt.Sprintf("%s (held by %s)", c.Path, c.HeldBy)
	}
	return "file scope already claimed: " + strings.Join(parts, ", ")
}

func (e *ScopeError) Unwrap() error { return ErrScopeConflict }

// Environment creates, runs commands in, and removes isolated environments.
// All methods are safe for concurrent use.
type Environment interface {
	// CreateEnv builds an environment and claims its file scope. It returns
	// a *ScopeError if the scope overlaps one that is already claimed.
	CreateEnv(ctx context.Context, spec Spec) (Env, error)

	// RunCmd runs a program inside the environment's folder and waits for it.
	RunCmd(ctx context.Context, envID, name string, args ...string) (CmdResult, error)

	// DestroyEnv removes the environment and releases its file scope.
	DestroyEnv(ctx context.Context, envID string) error

	// DestroyAll removes every live environment. Call it on shutdown so no
	// worktrees or branches are left behind. It keeps going after a failure
	// and reports all of them.
	DestroyAll(ctx context.Context) error

	// CheckScope reports which parts of a scope are already claimed, without
	// creating anything. An empty result means the scope is free.
	CheckScope(scope []string) []ScopeConflict

	// ListEnvs returns every live environment, oldest first.
	ListEnvs() []Env
}

// Errors returned by an Environment. Test for them with errors.Is.
var (
	ErrScopeConflict = errors.New("file scope conflict")
	ErrUnknownEnv    = errors.New("unknown environment")
	ErrEnvExists     = errors.New("environment already exists for this ticket")
	ErrInvalidSpec   = errors.New("invalid environment spec")
)

// MarkSensitiveEnv records environment variable names (such as keys loaded from
// .env) that ScrubbedEnv strips from child subprocesses.
func MarkSensitiveEnv(names ...string) { markSensitiveEnv(names...) }

// ScrubbedEnv returns os.Environ() with API keys, webhook URLs, relay secrets,
// and any variables marked via MarkSensitiveEnv removed, followed by extra.
func ScrubbedEnv(extra ...string) []string { return scrubbedEnv(extra...) }
