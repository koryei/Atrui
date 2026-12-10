// Package bus is Atrui's message spine. Three things live here:
//
//   - an in-memory publish/subscribe core, so parts of the program can react
//     to what others do (a ticket merged, a worker asked a question) without
//     knowing about each other;
//   - a log of every event in a SQLite database (WAL mode), so nothing is lost
//     when the program stops and the dashboard can compute statistics later;
//   - a small server on a Unix domain socket, so that command-line tools used
//     by agents and humans, such as "atrui contract" or "atrui lock", can ask
//     the running daemon for an answer in well under a millisecond, without
//     starting anything heavy. The daemon listens on two sockets: agent.sock
//     answers the commands an agent may run (contract, lock, emit, ping,
//     done), and control.sock answers the owner-only screen operations. Agents
//     are only ever told the agent.sock path.
//
// The bus knows nothing about git, tickets or models. The program that wires
// things together registers a Handler for each operation name; the bus only
// carries the request there and the reply back.
//
// The socket's folder is private to the user (mode 0700), the socket itself is
// mode 0600, and where the platform can say who is on the other end of a
// connection the server refuses anyone but the user who started it, so only
// programs running as the same user can reach it.
//
// This file is the package's whole public surface. Start with Open and Listen.
package bus

import (
	"context"
	"errors"
	"time"
)

// Well-known event types. Any other string may be used too ("atrui emit" lets
// agents invent their own), but these are the ones Atrui itself reads.
const (
	EventTicketStarted = "ticket.started"
	EventTicketMerged  = "ticket.merged"
	EventTicketFailed  = "ticket.failed"
	EventRunUsage      = "run.usage"
	// EventAttemptTimed is published once when an attempt at a ticket ends,
	// however it ends. Its Data holds how long each stage took, in
	// milliseconds (workspace_ms, agent_ms, gate_ms, total_ms), the attempt
	// number, and the outcome ("merged", "failed", "requeued" or "blocked").
	EventAttemptTimed  = "attempt.timed"
	EventAsk           = "ask"
	EventAnswer        = "answer"
	EventStagePushed   = "stage.pushed"
	EventStagePromoted = "stage.promoted"
	// EventStageVerifying, EventStageVerified and EventStageReverted track the
	// full test run on the stage branch before it is pushed: started, passed, and
	// a commit undone because it broke the full tests.
	EventStageVerifying   = "stage.verifying"
	EventStageVerified    = "stage.verified"
	EventStageReverted    = "stage.reverted"
	EventMilestoneShipped = "milestone.shipped"
	EventNote             = "note"
)

// Events that make up the live swarm view: who is working, what they say to
// each other and what they are writing right now. Their Data keys are:
//
//	agent_spawned   role, model, account, files ([]string), title
//	agent_collab    from, to (names of the two sides of a message)
//	agent_stream    kind ("file", "check" or "step"), path, added, removed,
//	                done, ok, tail
//	agent_finished  outcome ("committed", "stopped" or "waiting")
const (
	EventAgentSpawned  = "agent_spawned"
	EventAgentCollab   = "agent_collab"
	EventAgentStream   = "agent_stream"
	EventAgentFinished = "agent_finished"
)

// Events about goals (what a person asked for, in their own words). Their
// Data carries "thread", the goal's id, except where noted:
//
//	goal.planning    the planner started cutting the goal into tasks
//	goal.planned     it finished; "tasks" is how many
//	goal.failed      it could not plan the goal
//	goal.completed   every task of the goal is done and merged; "commits" is how many
//	goal.rolledback  a person undid the goal's commits; "by" says who
//	goal.shipped     a person sent the goal's work towards main; "by" says who
const (
	EventGoalPlanning   = "goal.planning"
	EventGoalPlanned    = "goal.planned"
	EventGoalFailed     = "goal.failed"
	EventGoalCompleted  = "goal.completed"
	EventGoalRolledBack = "goal.rolledback"
	EventGoalShipped    = "goal.shipped"
)

// Event is one thing that happened.
type Event struct {
	// ID is assigned when the event is stored, counting up from 1.
	ID int64 `json:"id"`
	// At is when it happened; Publish fills it in when it is zero.
	At time.Time `json:"at"`
	// Type says what kind of event it is, for example "ticket.merged".
	Type string `json:"type"`
	// Project and Ticket say where it came from (either may be empty).
	Project string `json:"project,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
	// Message is a short human-readable line.
	Message string `json:"message,omitempty"`
	// Data carries numbers and names for programs to read, for example the
	// cost of a run. Values must be JSON-friendly.
	Data map[string]any `json:"data,omitempty"`
}

// Filter narrows a query of the event log. Zero fields match everything.
type Filter struct {
	Types   []string  // match any of these types
	Project string    // match this project only
	Since   time.Time // events at or after this moment
	Limit   int       // at most this many, newest first (default 100, at most 10000)
}

// Bus stores events and passes them to whoever is listening. All methods are
// safe for concurrent use.
type Bus interface {
	// Publish stores the event, then hands it to every subscriber. A slow
	// subscriber never blocks the publisher: its copy is dropped instead.
	// The stored event, with its ID and time filled in, is returned.
	Publish(ev Event) (Event, error)

	// Subscribe returns a channel of future events whose type is in types (all
	// types when none are given), and a function that stops the subscription.
	// The channel holds up to buffer events; further ones are dropped for this
	// subscriber while it is full.
	Subscribe(buffer int, types ...string) (events <-chan Event, cancel func())

	// Query reads stored events, newest first.
	Query(f Filter) ([]Event, error)

	// Close stops every subscription and closes the log.
	Close() error
}

// Request is what a command-line tool sends to the daemon.
type Request struct {
	// Op names the operation, for example "contract" or "lock".
	Op string `json:"op"`
	// Args are the operation's plain arguments, for example a package name.
	Args []string `json:"args,omitempty"`
	// Params are named options, for example {"ask": "should this be public?"}.
	Params map[string]string `json:"params,omitempty"`
	// Project and Ticket say who is asking. Agents get them from the
	// ATRUI_PROJECT and ATRUI_TICKET environment variables.
	Project string `json:"project,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
}

// Reply is the daemon's answer.
type Reply struct {
	OK bool `json:"ok"`
	// Output is what the command prints on success.
	Output string `json:"output,omitempty"`
	// Error explains a failure, in words a person can act on.
	Error string `json:"error,omitempty"`
	// TookMicros is how long the daemon spent on the request, in microseconds.
	TookMicros int64 `json:"took_us"`
}

// Handler answers one kind of request. A returned error becomes a failed Reply.
type Handler func(ctx context.Context, req Request) (output string, err error)

// Server answers requests that arrive on a socket.
type Server interface {
	// Handle registers the handler for an operation. Call it before Serve.
	Handle(op string, h Handler)

	// Serve answers requests until ctx ends or Close is called. It removes the
	// socket file on the way out.
	Serve(ctx context.Context) error

	// Path is the socket file being listened on.
	Path() string

	// Close stops the server and removes the socket file.
	Close() error
}

// Errors returned by this package. Test for them with errors.Is.
var (
	// ErrNoDaemon means nothing is listening on the socket: Atrui is not running.
	ErrNoDaemon = errors.New("atrui is not running (no daemon on the socket)")
	// ErrUnknownOp means the daemon has no handler for the requested operation.
	ErrUnknownOp = errors.New("unknown operation")
)

// OpProbe is an operation every server answers by itself, with no work behind
// it. Timing it measures the socket and nothing else.
const OpProbe = "probe"

// LatencyBudget is the promise made about the local socket: a round trip (connect,
// send, answer, hang up) takes under half a millisecond.
const LatencyBudget = 500 * time.Microsecond

// Latency summarises how long round trips to the daemon take.
type Latency struct {
	// Samples is how many round trips the figures come from. Zero means "not
	// measured": the other fields are then zero too.
	Samples int           `json:"samples"`
	P50     time.Duration `json:"p50"`
	P95     time.Duration `json:"p95"`
	Max     time.Duration `json:"max"`
}

// WithinBudget is true when the slow end (the 95th percentile) is inside
// LatencyBudget. An unmeasured Latency is not within budget.
func (l Latency) WithinBudget() bool { return l.Samples > 0 && l.P95 < LatencyBudget }
