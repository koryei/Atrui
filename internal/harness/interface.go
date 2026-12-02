// Package harness runs one ticket through a headless AI coding agent: the
// Codex CLI or the Claude CLI. Each CLI sits behind an Adapter, so adding a
// third agent later means writing one more adapter and nothing else.
//
// Every run is handed the private login folder of the seat it uses, so seats
// never share credentials.
//
// This file is the package's whole public surface. Start with New.
package harness

import (
	"context"
	"errors"
	"time"
)

// Agent names a supported agent CLI. Its values match pool.Provider.
type Agent string

// The supported agents.
const (
	AgentCodex  Agent = "codex"
	AgentClaude Agent = "claude"
)

// Request is everything needed to run one ticket.
type Request struct {
	TicketID string
	Title    string
	// Prompt is the full instruction text given to the agent.
	Prompt string
	// Agent picks which adapter runs the ticket.
	Agent Agent
	// WorkDir is the sandbox folder the agent works in.
	WorkDir string
	// SeatID and SeatHome identify the seat paying for this run. SeatHome is
	// the seat's private login folder.
	SeatID   string
	SeatHome string
	// Timeout stops the run after this long. Zero means no limit.
	Timeout time.Duration
	// Model and Reasoning are optional. Empty means "use the CLI's own
	// default". Reasoning is an effort level such as "low", "medium" or "high".
	Model     string
	Reasoning string
}

// Result is the outcome of one run.
type Result struct {
	// Success is true when the agent finished its work without errors.
	Success bool
	// RateLimited is true when the provider refused because the seat hit its
	// limit (HTTP 429). The caller should cool that seat down and retry the
	// ticket on another one.
	RateLimited bool
	// RetryAfter is how long the provider said to wait, when it said so
	// (zero means unknown). Only meaningful when RateLimited is true.
	RetryAfter time.Duration
	// ExitCode is the process exit code; -1 means it was killed (for example
	// by the timeout).
	ExitCode int
	// Summary is a one-line, human-readable outcome.
	Summary  string
	Output   string
	Duration time.Duration
}

// Adapter runs one kind of agent CLI.
type Adapter interface {
	Agent() Agent
	Execute(ctx context.Context, req Request) (Result, error)
}

// Harness picks the right adapter for a request and runs it. Safe for
// concurrent use.
type Harness interface {
	// ExecuteTicket validates the request and runs it with the adapter for
	// req.Agent.
	ExecuteTicket(ctx context.Context, req Request) (Result, error)

	// Agents lists the agents this harness can run, sorted by name.
	Agents() []Agent
}

// Errors returned by a Harness. Test for them with errors.Is.
var (
	ErrUnknownAgent   = errors.New("unknown agent")
	ErrInvalidRequest = errors.New("invalid request")
)
