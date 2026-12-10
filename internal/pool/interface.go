// Package pool is the seat registry: it knows every AI subscription seat,
// hands them out to agents, tracks how busy each one has been in the last five
// hours, and parks a seat on a cooldown timer when the provider answers with
// "429 too many requests". When a role runs out of seats, a reserve seat is
// swapped in automatically.
//
// Besides command-line seats, the pool also manages API accounts: paid
// accounts reached over an OpenAI-compatible HTTP API. Accounts are grouped
// into tiers, handed out by a waterfall router, and every request they make is
// recorded in a spending ledger with hard daily and total ceilings, so a bug or
// a runaway agent can never spend more than the budget allows.
//
// This file is the package's whole public surface. Everything else lives in
// private impl_*.go files. Start with Load.
package pool

import (
	"errors"
	"time"
)

// Role says what kind of work a seat is meant for.
type Role string

// The roles a seat can have. Reserve seats are spares that any role may borrow.
const (
	RoleOrchestrator Role = "orchestrator"
	RoleDev          Role = "dev"
	RoleDesign       Role = "design"
	RoleQA           Role = "qa"
	RoleReserve      Role = "reserve"
)

// Provider names the AI command-line tool a seat is logged in to.
type Provider string

// The supported providers.
const (
	ProviderCodex  Provider = "codex"
	ProviderClaude Provider = "claude"
	// ProviderVibe is a Mistral Vibe subscription, run through the `vibe` CLI.
	ProviderVibe Provider = "vibe"
)

// State is what a seat is doing right now.
type State string

// The states a seat can be in. A seat that is cooling down wins over busy.
const (
	StateReady    State = "ready"
	StateBusy     State = "busy"
	StateCooldown State = "cooldown"
)

// UsageWindow is how far back "recent usage" looks.
const UsageWindow = 5 * time.Hour

// Seat is a read-only snapshot of one seat at the moment it was requested.
type Seat struct {
	ID       string   `json:"id"`
	Role     Role     `json:"role"`
	Provider Provider `json:"provider"`
	// Home is the seat's private folder holding its login. It is handed to the
	// agent CLI (CODEX_HOME / CLAUDE_CONFIG_DIR) so seats never share a login.
	Home  string `json:"home"`
	State State  `json:"state"`
	// CooldownUntil and CooldownReason are only set while State is cooldown.
	CooldownUntil  time.Time `json:"cooldown_until,omitzero"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`
	// UsageInWindow counts how many times the seat was handed out within
	// UsageWindow.
	UsageInWindow int       `json:"usage_in_window"`
	LastUsedAt    time.Time `json:"last_used_at,omitzero"`
}

// Pool is the seat registry. All methods are safe for concurrent use.
type Pool interface {
	// AcquireSeat reserves the least-used free seat for role and marks it
	// busy. If every seat of that role is busy or cooling down, a reserve
	// seat is used instead. It returns ErrNoSeatAvailable if none is free.
	AcquireSeat(role Role) (Seat, error)

	// MarkCooldown parks a seat until the given time, usually after the
	// provider answered 429. The seat is not handed out again until then.
	MarkCooldown(seatID string, until time.Time, reason string) error

	// ReleaseSeat tells the pool the agent is finished with the seat. It is
	// safe to call more than once.
	ReleaseSeat(seatID string) error

	// HotSwap is the failover step for a seat that just hit its rate limit.
	// In one go it parks failedSeatID until `until`, frees it, and returns a
	// replacement for role (a reserve seat if the role has none left). If no
	// replacement exists it returns ErrNoSeatAvailable, but the failing seat
	// stays parked, so the caller can simply put the ticket back on the queue.
	HotSwap(failedSeatID string, role Role, until time.Time, reason string) (Seat, error)

	// ListSeats returns a snapshot of every seat in roster order.
	ListSeats() []Seat

	// The pool is also the API-account router and the spending ledger. Both
	// are empty (no accounts) unless seats.yaml has an accounts: list.
	Router
	Ledger

	// Close releases the database behind a persistent pool. It does nothing
	// for an in-memory pool.
	Close() error
}

// OpenOptions configures Open.
type OpenOptions struct {
	// DBPath is the SQLite file that remembers seat state between runs.
	DBPath string
	// ResetBusy clears "busy" flags left over from a previous run that died.
	// Only the daemon that actually hands out seats should set it; read-only
	// commands such as `atrui seats` must not, or they would wipe the flags of
	// a daemon that is running right now.
	ResetBusy bool
	// SkipAccount, when set, leaves out every API account it returns true
	// for: the account is not listed, not routed to and not budgeted. Used for
	// accounts whose key is still a placeholder.
	SkipAccount func(Account) bool
	// HeldRunCostUSD is what money that is only set aside (a run still going,
	// or one whose real charge has not arrived) counts as against the daily,
	// per-tier, per-project and global limits. Real runs cost a few cents but
	// the provider holds a dollar for each, so counting the whole hold would
	// let a $3 day carry only three runs at a time. Money that has settled
	// always counts in full, and an account's total balance is still checked
	// against the full hold. Zero counts every hold in full.
	HeldRunCostUSD float64
}

// Errors returned by a Pool. Test for them with errors.Is.
var (
	ErrNoSeatAvailable = errors.New("no seat available")
	ErrUnknownSeat     = errors.New("unknown seat")
	ErrInvalidCooldown = errors.New("cooldown must end in the future")
)

// ---------------------------------------------------------------------------
// API accounts, the waterfall router and the spending ledger
// ---------------------------------------------------------------------------

// Tier says how capable (and how expensive) an account's model is.
type Tier string

// The three tiers, from cheapest to strongest.
//
//	TierVolume  everyday work on the first attempt (particle/particle-1).
//	TierBrain   orchestration, high-complexity and architecture tickets, and any
//	            ticket that failed once (openai/gpt-6.2-sol).
//	TierAstra   kept back for moonshot projects and for a ticket on its third
//	            attempt (openai/gpt-6.2-astra).
//
// A roster that has no account for TierAstra still works: that work goes to
// TierBrain instead. Nothing ever falls back down to a cheaper tier.
const (
	TierVolume Tier = "tier1_particle"
	TierBrain  Tier = "tier2_openai"
	TierAstra  Tier = "tier3_astra"
)

// ProviderType says how an account is reached.
type ProviderType string

// ProviderOpenAICompatible is any service that speaks the OpenAI "chat
// completions" HTTP protocol. Atrui runs its own small agent loop against it.
const ProviderOpenAICompatible ProviderType = "openai_compatible"

// ProviderAgentRun is AgentRun Cloud (https://api.agentrun.ai/v2). It is not a
// chat server: you create an agent, start a run on it and wait for the result,
// and AgentRun does the model calls and tool use itself on its own machine.
const ProviderAgentRun ProviderType = "agentrun"

// ProviderBedrock is Amazon Bedrock (the Converse API on
// bedrock-runtime.<region>.amazonaws.com). It speaks its own protocol, signed
// with the AWS credential named by APIKeyEnv, SecretKeyEnv and SessionTokenEnv,
// or sent as a bearer token when no secret key is set (a Bedrock API key).
const ProviderBedrock ProviderType = "bedrock"

// ProviderAnthropic is the Anthropic Messages API (https://api.anthropic.com/v1).
// Atrui runs its own small agent loop against it using /v1/messages.
const ProviderAnthropic ProviderType = "anthropic"

// StateBudgetPaused is the state of an account that has used up its daily or
// total budget. It comes back by itself at the start of the next day (UTC),
// unless the total budget is gone.
const StateBudgetPaused State = "budget_paused"

// Prices are what one million tokens cost, in US dollars. They are what turns
// token counts into dollars, so they must come from the provider's price list.
type Prices struct {
	InputPerMTok       float64 `json:"input_per_mtok" yaml:"input_per_mtok"`
	CachedInputPerMTok float64 `json:"cached_input_per_mtok" yaml:"cached_input_per_mtok"`
	OutputPerMTok      float64 `json:"output_per_mtok" yaml:"output_per_mtok"`
}

// TierModel is the model an account uses for one tier, and what it costs.
type TierModel struct {
	Model  string `json:"model" yaml:"model"`
	Prices Prices `json:"prices" yaml:"prices"`
	// DailyBudgetUSD optionally caps what this account may spend on this tier
	// per day, inside the account's own daily budget. Zero means no separate
	// cap for the tier.
	DailyBudgetUSD float64 `json:"daily_budget_usd,omitempty" yaml:"daily_budget_usd"`
	// RunCapUSD is the spending cap each whole run asks for on this tier. It
	// matters for services that run the agent themselves (AgentRun): the run
	// is capped up front, and the cap is set aside from the day's budget while
	// the run works, so a small cap lets several runs share one tier. Zero
	// means "use the harness's own per-run limit".
	RunCapUSD float64 `json:"run_cap_usd,omitempty" yaml:"run_cap_usd"`
}

// Account is one API-backed account. The first group of fields comes from
// seats.yaml; the second group is live and changes while Atrui runs.
type Account struct {
	ID           string       `json:"id"`
	ProviderType ProviderType `json:"provider_type"`
	// BaseURL and APIKeyEnv say where to connect. BaseURL may contain ${NAME}
	// placeholders that are filled from the environment. APIKeyEnv is the NAME
	// of the environment variable holding the key; the key itself is never
	// stored in the roster.
	BaseURL   string `json:"base_url"`
	APIKeyEnv string `json:"api_key_env"`
	// SecretKeyEnv and SessionTokenEnv are the names of the environment
	// variables holding the rest of an Amazon Web Services credential
	// (Bedrock): the secret access key and the optional session token. They
	// are empty for every other provider.
	SecretKeyEnv    string `json:"secret_key_env,omitempty"`
	SessionTokenEnv string `json:"session_token_env,omitempty"`
	// Tiers lists the tiers this account can serve, with the model for each.
	// One account can serve both: its daily and total budget are shared.
	Tiers map[Tier]TierModel `json:"tiers"`
	// Priority orders the waterfall: lower numbers are used first. Accounts
	// with the same priority take turns (round-robin).
	Priority int `json:"priority"`
	// MaxConcurrent is how many requests may run on the account at once.
	MaxConcurrent  int     `json:"max_concurrent"`
	DailyBudgetUSD float64 `json:"daily_budget_usd"`
	TotalBudgetUSD float64 `json:"total_budget_usd"`

	State          State     `json:"state"`
	InFlight       int       `json:"in_flight"`
	CooldownUntil  time.Time `json:"cooldown_until,omitzero"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`
	LastUsedAt     time.Time `json:"last_used_at,omitzero"`

	// SpentTodayUSD is what the ledger has booked today: money already paid
	// plus money still set aside (see HeldTodayUSD). The ceilings are checked
	// against this worst-case figure.
	SpentTodayUSD float64 `json:"spent_today_usd"`
	// HeldTodayUSD is the part of SpentTodayUSD that is only set aside: runs in
	// flight, and finished runs whose real charge is not known yet. It is a
	// ceiling, usually many times the real cost, so a screen must never show it
	// as money spent.
	HeldTodayUSD      float64 `json:"held_today_usd"`
	SpentTotalUSD     float64 `json:"spent_total_usd"`
	RemainingTodayUSD float64 `json:"remaining_today_usd"`
	// TierRemainingTodayUSD is what the account may still spend today on each
	// tier that has its own daily cap (never more than RemainingTodayUSD).
	TierRemainingTodayUSD map[Tier]float64 `json:"tier_remaining_today_usd,omitempty"`
	RemainingTotalUSD     float64          `json:"remaining_total_usd"`
	RequestsToday         int              `json:"requests_today"`
	// BurnPerDayUSD is the average spend per day since the first request, and
	// DaysLeftAtBurn how many days the remaining total budget lasts at that
	// pace (zero when nothing has been spent yet).
	BurnPerDayUSD  float64 `json:"burn_per_day_usd"`
	DaysLeftAtBurn float64 `json:"days_left_at_burn"`
}

// Route describes the work that needs an account.
type Route struct {
	// TicketID names the work. An id of the form "<project>/<ticket>" also
	// counts against that project's daily budget (see SetProjectDailyBudget).
	TicketID string
	Role     Role
	// Retries is how many times this ticket has already failed: 0 on the first
	// attempt, 1 on the second, and so on.
	Retries int
	// Complex marks high-complexity work, such as architecture tickets.
	Complex bool
	// Moonshot says the ticket's project is in moonshot mode, where complex
	// work goes straight to the strongest model.
	Moonshot bool
	// Force, when set, picks the tier directly instead of the rule in Tier.
	// It is how the caller sends the orchestrator's questions to the cheap tier.
	Force Tier
	// Model, when set, only accepts accounts whose model for the tier
	// contains this text, for example "sol" or "astra".
	Model string
	// Pin is the lowest tier this work may run on, chosen by a person for a
	// goal or for kinds of work (for example the strongest model for physics
	// code). The routing rule can still send work higher, never lower.
	Pin Tier
}

// Rank orders the tiers from cheapest (1) to strongest (3). An unknown tier
// has rank 0.
func (t Tier) Rank() int {
	switch t {
	case TierVolume:
		return 1
	case TierBrain:
		return 2
	case TierAstra:
		return 3
	}
	return 0
}

// Tier applies the routing rule. Force wins when it is set. Otherwise:
//
//   - a ticket on its third attempt (or later) goes to TierAstra: two tries
//     have failed, so it gets the strongest model;
//   - complex work in a moonshot project goes to TierAstra at once;
//   - orchestrator work, other complex work, and a ticket on its second
//     attempt go to TierBrain;
//   - everything else, the usual first attempt, uses the cheap TierVolume.
//
// A Pin raises the result to at least the pinned tier.
func (r Route) Tier() Tier {
	if r.Force != "" {
		return r.Force
	}
	tier := r.ruleTier()
	if r.Pin.Rank() > tier.Rank() {
		return r.Pin
	}
	return tier
}

func (r Route) ruleTier() Tier {
	switch {
	case r.Retries >= 2, r.Complex && r.Moonshot:
		return TierAstra
	case r.Role == RoleOrchestrator, r.Complex, r.Retries >= 1:
		return TierBrain
	}
	return TierVolume
}

// Lease is an account handed out for one ticket. Give it back with
// ReleaseAccount when the run is over.
type Lease struct {
	Account  Account
	Tier     Tier
	Model    string
	TicketID string
}

// ActiveRoute is one ticket currently running on an account.
type ActiveRoute struct {
	TicketID  string    `json:"ticket_id"`
	AccountID string    `json:"account_id"`
	Tier      Tier      `json:"tier"`
	Model     string    `json:"model"`
	Since     time.Time `json:"since"`
}

// Router hands out API accounts by tier, in waterfall order.
type Router interface {
	// ListAccounts returns a live snapshot of every account in roster order.
	ListAccounts() []Account

	// AcquireAccount picks the healthiest account for the route: the lowest
	// priority number first, round-robin among equals, skipping accounts that
	// are cooling down, out of budget or already at MaxConcurrent. It returns
	// ErrNoAccountAvailable when none qualifies, and never falls back to a
	// different tier.
	AcquireAccount(route Route) (Lease, error)

	// ReleaseAccount frees the slot the ticket held. Safe to call twice.
	ReleaseAccount(accountID, ticketID string) error

	// FailoverAccount moves a ticket off an account that just failed: a
	// 429 (pass the time the account may be used again) or an exhausted
	// budget (pass the zero time; the budget pause is worked out by the pool).
	// In one step it frees the failed account, parks it if until is set, and
	// returns the next healthy account for the route. If none is left it
	// returns ErrNoAccountAvailable and the failed account stays parked.
	FailoverAccount(failedID string, route Route, until time.Time, reason string) (Lease, error)

	// ActiveRoutes lists the tickets currently running on accounts.
	ActiveRoutes() []ActiveRoute
}

// Usage is what one request consumed.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	// CachedTokens is the part of PromptTokens that was served from the
	// provider's prompt cache, which is billed at a lower price.
	CachedTokens int
}

// Reservation is money set aside before a request is sent. Exactly one of
// Settle or Cancel should be called.
type Reservation interface {
	// MaxCostUSD is the worst-case cost that was set aside.
	MaxCostUSD() float64
	// Settle replaces the worst case with the real cost and returns it. The
	// cost is worked out from the token counts and the tier's prices.
	Settle(u Usage) (costUSD float64, err error)
	// SettleUSD is Settle for a service that reports the exact cost itself
	// (AgentRun does). The cost is recorded as given, rounded up to a millionth
	// of a dollar, even when it is more than was set aside, because the ledger
	// must show what was really spent. u fills the token columns only.
	SettleUSD(costUSD float64, u Usage) (float64, error)
	// Park ends the reservation without a final cost: the run is over but the
	// service has not yet said what it charged. The amount set aside stays on
	// the books as it is (the safe, worst-case figure) and is remembered with
	// ref, the service's own name for the run, so SettleParked can replace it
	// later, even after a restart. u fills the token columns only.
	Park(ref string, u Usage) error
	// Cancel gives the money back, for a request that never produced a result.
	Cancel()
}

// ParkedCharge is a run that has ended but whose real cost is not yet booked.
type ParkedCharge struct {
	// ID is what SettleParked takes.
	ID        int64
	AccountID string
	TicketID  string
	Tier      Tier
	// Ref is the service's own name for the run (AgentRun's run id).
	Ref string
	// CapUSD is what is booked for it until it is settled.
	CapUSD float64
	At     time.Time
}

// Ledger is the spending record, kept in SQLite so it survives restarts.
type Ledger interface {
	// Reserve sets aside the worst-case cost of a request with at most
	// promptTokens in and maxCompletionTokens out, on the account's model for
	// tier. It fails with ErrBudgetExhausted, without recording anything, when
	// that would pass the account's daily or total ceiling, or the global
	// daily ceiling. Checking and recording happen in one atomic step, so many
	// concurrent workers can never overshoot a ceiling together.
	Reserve(accountID, ticketID string, tier Tier, promptTokens, maxCompletionTokens int) (Reservation, error)

	// ReserveRun sets aside money for one whole run on a service that does the
	// model calls itself, so there are no token counts to price beforehand. It
	// takes up to wantUSD, or whatever room the ceilings leave when that is
	// less, as long as that is at least leastUSD; otherwise it fails like
	// Reserve. MaxCostUSD on the result says how much was granted, which is the
	// spending cap to give the run. Finish it with SettleUSD, or Cancel when
	// the run never started.
	ReserveRun(accountID, ticketID string, tier Tier, wantUSD, leastUSD float64) (Reservation, error)

	// Parked lists the runs whose cost is still waiting to be settled, oldest
	// first.
	Parked() ([]ParkedCharge, error)
	// SettleParked books the real cost of a parked run, replacing the worst
	// case that was held. Settling a run that is not parked is an error, so
	// the same charge can never be booked twice.
	SettleParked(id int64, costUSD float64) error

	// SetProjectDailyBudget caps what one project may spend per UTC day,
	// across every account, on top of all the other ceilings. Money counts
	// against a project when its ticket id is "<project>/<ticket>". Zero or
	// less removes the cap. A refusal has the scope "project".
	SetProjectDailyBudget(project string, usd float64)
}

// BudgetError says which ceiling stopped a request. It matches
// ErrBudgetExhausted with errors.Is.
type BudgetError struct {
	AccountID string
	// Scope says which limit was reached: "daily" (the account's day), "tier"
	// (the account's day on one tier), "total" (the whole credit), "global"
	// (all accounts together), or "sleep" (all accounts together have reached
	// the sleep threshold, so everything rests until the next UTC day).
	Scope string
}

func (e *BudgetError) Error() string {
	return "account " + e.AccountID + " has used up its " + e.Scope + " budget"
}

// Is makes errors.Is(err, ErrBudgetExhausted) true for a BudgetError.
func (e *BudgetError) Is(target error) bool { return target == ErrBudgetExhausted }

// Errors returned by the router and the ledger.
var (
	ErrNoAccountAvailable = errors.New("no account available")
	ErrUnknownAccount     = errors.New("unknown account")
	ErrBudgetExhausted    = errors.New("budget exhausted")
)
