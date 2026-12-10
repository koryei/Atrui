// Package harness runs one ticket through an AI coding agent. There are three
// kinds: headless command-line agents (Codex, Claude) that run as
// separate programs, the gateway, a small built-in agent that talks to any
// OpenAI-compatible HTTP API and edits files through a handful of safe tools,
// and AgentRun, a hosted service that runs the agent itself.
// Each kind sits behind an Adapter, so adding another agent later means writing
// one more adapter and nothing else.
//
// Command-line agents are handed the private login folder of the seat they
// use, so seats never share credentials. Gateway runs are handed an address, a
// key and a Meter, and every request they send is paid for through the Meter,
// which is how spending ceilings and the runaway-loop breaker are enforced.
// AgentRun runs get a RunMeter instead: one spending cap for the whole run.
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
	// AgentVibe runs Mistral Vibe's headless CLI.
	AgentVibe Agent = "vibe"
	// AgentGateway is the built-in agent for OpenAI-compatible HTTP APIs.
	AgentGateway Agent = "gateway"
	// AgentAnthropic is the built-in agent for the native Anthropic Messages API.
	AgentAnthropic Agent = "anthropic"
	// AgentAgentRun runs the ticket on AgentRun Cloud: Atrui creates an agent
	// there, starts a run and waits for it, and AgentRun does the model calls
	// and file work itself, on its own machine.
	AgentAgentRun Agent = "agentrun"
	// AgentBedrock is the same built-in agent loop as AgentGateway, talking
	// to Amazon Bedrock's Converse API instead of an OpenAI-compatible server.
	AgentBedrock Agent = "bedrock"
)

// Limits are the safety limits of one gateway run. A run that passes any of
// them is stopped at once (the "runaway loop circuit breaker").
type Limits struct {
	// MaxTurns is how many requests the agent may send. Each request that asks
	// for tools is one turn.
	MaxTurns int
	// MaxCostUSD is the most one run may spend.
	MaxCostUSD float64
	// MaxContextTokens caps what is sent in a single request: the prompt plus
	// the room kept for the answer. The conversation is only ever appended to
	// (so the provider's prompt cache keeps working); a run that outgrows this
	// limit stops with a clear reason instead of rewriting earlier messages.
	MaxContextTokens int
	// MaxCompletionTokens caps the length of each answer.
	MaxCompletionTokens int
}

// DefaultLimits are used when a request sets none: at most 40 turns, $5.00,
// 2,000,000 tokens of context, and 16,384 completion tokens per request.
// Callers can override any field via Request.Limits (or --max-context), for a
// smaller cap or for a model with an even larger window.
var DefaultLimits = Limits{MaxTurns: 40, MaxCostUSD: 5.00, MaxContextTokens: 2_000_000, MaxCompletionTokens: 16_384}

// Gate limits how many test commands run at the same time across the whole
// program, so that many agents checking their work in parallel cannot use up
// the machine's memory. Acquire waits for a free place (or for ctx to end) and
// returns the function that gives the place back.
type Gate interface {
	Acquire(ctx context.Context) (release func(), err error)
}

// Usage is what one request consumed, as reported by the provider.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	// CachedTokens is the part of PromptTokens served from the provider's
	// prompt cache, which costs less.
	CachedTokens int
}

// Meter pays for gateway requests. The caller connects it to its spending
// ledger; the harness only asks permission and reports usage.
type Meter interface {
	// Reserve sets money aside for one request of at most promptTokens in and
	// maxCompletionTokens out. It returns ErrBudgetExhausted when the account
	// has no budget left for it.
	Reserve(promptTokens, maxCompletionTokens int) (Reservation, error)
}

// Reservation is money set aside for one request. Call exactly one of Settle
// or Cancel.
type Reservation interface {
	// MaxCostUSD is the worst case that was set aside.
	MaxCostUSD() float64
	// Settle records the real usage and returns what the request cost.
	Settle(u Usage) (costUSD float64, err error)
	// Cancel gives the money back for a request that produced nothing.
	Cancel()
}

// RunMeter pays for a whole run on a service that does the model calls itself
// (AgentRun). There are no requests to price one by one: the run is given a
// spending cap up front, and the real cost is booked when it ends.
type RunMeter interface {
	// ReserveRun sets money aside for one run. It grants up to wantUSD, or
	// less when the account has less room, but never less than leastUSD, and it
	// returns ErrBudgetExhausted when not even that fits.
	ReserveRun(wantUSD, leastUSD float64) (RunReservation, error)
}

// RunReservation is money set aside for one run. Call exactly one of
// SettleRun or Cancel.
type RunReservation interface {
	// MaxCostUSD is what was granted: the most the run may spend. It is the
	// cap sent to the service.
	MaxCostUSD() float64
	// SettleRun books what the run really cost, and returns it. Token counts
	// are for the record only.
	SettleRun(costUSD float64, u Usage) (float64, error)
	// Park ends the reservation while the real cost is still unknown. The cap
	// stays booked, and ref (the service's run id) lets the cost be settled
	// later with CheckCharge. SettleRun and Cancel are not called after it.
	Park(ref string, u Usage) error
	// Cancel gives the money back, for a run that never started.
	Cancel()
}

// Progress kinds, for Progress.Kind.
const (
	// ProgressFile: the agent wrote a file in the worktree.
	ProgressFile = "file"
	// ProgressCheck: the agent ran the project's checks (Done says it finished).
	ProgressCheck = "check"
	// ProgressStep: a plain stage of the run, for example "Agent is working".
	ProgressStep = "step"
)

// Progress is one live sign that a run is doing something. It is how the
// swarm view can show files appearing and tests running while the agent is
// still at work. Agents run in the background, so a Progress is only ever
// words and numbers, never file contents.
type Progress struct {
	Kind string
	// Step says in plain words what is happening, for example "Wrote auth.go".
	Step string
	// Path, Added and Removed describe a file change (ProgressFile).
	Path    string
	Added   int
	Removed int
	// Done and OK describe a check (ProgressCheck): whether it has finished
	// and whether it passed.
	Done bool
	OK   bool
	// Tail is the last lines of a finished check's output.
	Tail string
}

// ProgressFunc receives Progress. It is called from the agent's own goroutine
// and must return quickly and never block.
type ProgressFunc func(Progress)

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

	// The fields below are for gateway runs only.

	// Endpoint is the API's base address, for example "https://host/v1".
	Endpoint string
	// APIKey is the secret key. It is sent as a bearer token and never logged
	// or included in a Result. For Bedrock it is the AWS access key id, or a
	// Bedrock API key when SecretKey is empty.
	APIKey string
	// SecretKey and SessionToken are the rest of an AWS credential, for
	// Bedrock only: the secret access key and the optional session token of a
	// temporary credential. With a SecretKey the request is signed (SigV4);
	// without one APIKey is sent as a bearer token.
	SecretKey    string
	SessionToken string
	// FileScope lists the files and folders the agent may change.
	FileScope []string
	// Check is the acceptance command the agent may run to test its work.
	Check string
	// TestGate, when set, makes the run_check tool wait for a free place
	// before it starts the acceptance command.
	TestGate Gate
	// Meter pays for every request; it is required for gateway runs.
	Meter Meter
	// RunMeter pays for the whole run; it is required for AgentRun runs. The
	// run's spending cap is the smaller of Limits.MaxCostUSD and what the
	// RunMeter grants.
	RunMeter RunMeter
	// Limits override DefaultLimits (zero fields keep the default).
	Limits Limits

	// Env lists extra KEY=VALUE settings for the agent's environment, for
	// example ATRUI_TICKET, so the agent's own "atrui" commands know who is
	// calling. Every agent also gets CI=1 and GIT_TERMINAL_PROMPT=0, so that
	// no tool ever stops to wait for a person to type something.
	Env []string
	// SystemPrefix, when set, replaces the gateway's standard instructions. It
	// should be byte-for-byte the same for every run of a package, so the
	// provider can serve it from its prompt cache.
	SystemPrefix string
	// OnProgress, when set, is told about files written and checks run while
	// the agent works (gateway and AgentRun runs). It is optional.
	OnProgress ProgressFunc
	// CacheKey is sent as the gateway's prompt_cache_key, so that runs sharing
	// a prefix are sent to the same cache. Empty means none is sent.
	CacheKey string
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
	// (zero means unknown). Only meaningful when RateLimited or Unavailable is true.
	RetryAfter time.Duration
	// Unavailable is true when the provider could not answer at all (HTTP 502,
	// 503 or 504) and kept failing after the adapter's own retries. Nothing was
	// spent and the ticket is not at fault: the caller should rest the account
	// for a while, with longer rests each time it happens again, and carry on
	// elsewhere without counting a failed attempt. RetryAfter holds the
	// provider's own advice when it gave any.
	Unavailable bool
	// KeyRefused is true when the provider refused the account's key (HTTP 401
	// or 403). The ticket is not at fault and nothing was spent: the caller
	// should rest the account for a long while (a wrong key stays wrong) and
	// carry on with another one without counting a failed attempt.
	KeyRefused bool
	// ExitCode is the process exit code; -1 means it was killed (for example
	// by the timeout).
	ExitCode int
	// Summary is a one-line, human-readable outcome.
	Summary  string
	Output   string
	Duration time.Duration

	// The fields below are filled in by gateway runs.

	// Usage is the total tokens used and CostUSD the total money spent.
	Usage   Usage
	CostUSD float64
	// Turns is how many requests the run sent.
	Turns int
	// BudgetExhausted is true when the run stopped because the account has no
	// budget left. The caller should move the ticket to another account.
	BudgetExhausted bool
	// Tripped names the safety limit that stopped the run ("turns" or
	// "cost"), or is empty. The caller should alert a human.
	Tripped string
	// ChargePending is true when the run ended but AgentRun had not yet said
	// what it cost. CostUSD is then the cap, held until the real figure is
	// booked later (see CheckCharge).
	ChargePending bool
	// RemoteRunID is the run's id on the service that ran it (AgentRun), for
	// finding it in that service's own console. Empty for local agents.
	RemoteRunID string
	// CheckExits lists the exit code of every check the agent ran, in order
	// (-1 when one could not finish). Go records these; the model cannot.
	CheckExits []int
	// FailedCheck describes the agent's last check when it failed and no
	// later check passed. Empty when every failure was fixed, or when no
	// check ran. The work loop refuses to merge such work.
	FailedCheck string
}

// Question is one direct question to a model, outside any ticket. It is how
// a worker's "atrui ping --ask" reaches the orchestrator.
type Question struct {
	// Agent picks the adapter; AgentGateway, AgentAnthropic, AgentBedrock and
	// AgentAgentRun can answer.
	Agent Agent
	// Text is the question; Context is optional background, such as the
	// asking ticket's title.
	Text    string
	Context string
	// Endpoint, APIKey and Model say where to ask, as for a Request.
	Endpoint string
	APIKey   string
	// SecretKey and SessionToken are the rest of an AWS credential (Bedrock).
	SecretKey    string
	SessionToken string
	Model        string
	// Meter (gateway) or RunMeter (AgentRun) pays for the answer.
	Meter    Meter
	RunMeter RunMeter
	// MaxAnswerTokens caps the answer (default 600). MaxCostUSD caps an
	// AgentRun answer (default $0.10).
	MaxAnswerTokens int
	MaxCostUSD      float64
}

// Answer is the reply to a Question.
type Answer struct {
	Text    string
	Usage   Usage
	CostUSD float64
	// RateLimited and BudgetExhausted say why no answer came, so the caller
	// can try another account.
	RateLimited     bool
	BudgetExhausted bool
	// ChargePending means AgentRun had not yet settled the real charge when
	// the answer came back, so CostUSD is the amount held (the run's whole
	// cap), not what the answer cost.
	ChargePending bool
}

// Asker is implemented by adapters that can answer a single Question.
type Asker interface {
	Ask(ctx context.Context, q Question) (Answer, error)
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

	// Ask puts one question to a model and waits for the answer. It returns
	// ErrCannotAsk for an agent that cannot answer questions this way.
	Ask(ctx context.Context, q Question) (Answer, error)
}

// Errors returned by a Harness. Test for them with errors.Is.
var (
	ErrUnknownAgent   = errors.New("unknown agent")
	ErrInvalidRequest = errors.New("invalid request")
	// ErrBudgetExhausted is what a Meter returns when the budget is used up.
	ErrBudgetExhausted = errors.New("budget exhausted")
	// ErrCannotAsk means the chosen agent cannot answer a single question.
	ErrCannotAsk = errors.New("this agent cannot answer questions")
)
