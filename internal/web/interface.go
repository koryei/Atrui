// Package web serves the live dashboard on :3000: a single dark page, embedded
// in the binary, that asks /api/status every couple of seconds. It shows the
// goals people have set (threads), what the agents are doing in plain English,
// the connected providers and what they cost, and the code each finished task
// changed.
//
// Who may do what: the person at the machine (a request from the same
// computer) is the owner. Anyone else needs an invite token. A viewer can only
// look; a collaborator can also type new goals. Nothing else on the page can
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

	// The fields below describe API accounts and are empty when none are set up.

	// Accounts has one row per API account, with its budget.
	Accounts []AccountView `json:"accounts"`
	// Budget adds all the accounts together.
	Budget BudgetView `json:"budget"`
	// Routing shows, for each tier, the order accounts are tried in.
	Routing []RoutingView `json:"routing"`
	// ActiveRoutes shows which account every running ticket is using.
	ActiveRoutes []ActiveRouteView `json:"active_routes"`

	// Projects lists every project this daemon works on (empty when the
	// daemon runs a single unnamed project).
	Projects []ProjectView `json:"projects"`
	// Threads are the goals people have set, each with its tasks, newest first.
	Threads []ThreadView `json:"threads"`
	// Activity is what has happened lately, newest first, written for people.
	Activity []ActivityView `json:"activity"`
	// Providers are the connected AI services, each with what it has cost today.
	Providers []ProviderView `json:"providers"`

	// KPIs is the "Wrapped" scorecard for the last 24 hours, computed from
	// recorded events. Nil when the daemon keeps no event log.
	KPIs *KPIView `json:"kpis,omitempty"`
}

// ThreadView is one goal and the tasks it was split into.
type ThreadView struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
	// State is "planning", "working", "done" or "needs you".
	State   string     `json:"state"`
	Created time.Time  `json:"created,omitzero"`
	Tasks   []TaskView `json:"tasks"`
}

// TaskView is one small piece of a goal.
type TaskView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is "waiting", "working", "done" or "stuck".
	State string `json:"state"`
	// Commit is the short id of the commit a finished task made.
	Commit string `json:"commit,omitempty"`
}

// ActivityView is one line of the live feed.
type ActivityView struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	// Kind is "plan", "work", "done", "problem" or "info": it picks the symbol
	// and colour the line gets.
	Kind   string `json:"kind"`
	Thread string `json:"thread,omitempty"`
	// Detail is the raw text behind a line (an error message, for example). It
	// is kept out of the sentence and shown only when the person asks.
	Detail string `json:"detail,omitempty"`
	// Commit lets the page offer the change this line is about.
	Commit string `json:"commit,omitempty"`
}

// ProviderView is one connected AI service.
type ProviderView struct {
	Name string `json:"name"`
	// Detail is a short plain-words line, for example "3 keys" or "2 seats".
	Detail string `json:"detail"`
	// State is "ready", "busy", "resting" or "out of budget".
	State string `json:"state"`
	// Active is how many tasks it is working on right now.
	Active        int     `json:"active"`
	SpentTodayUSD float64 `json:"spent_today_usd"`
	// DailyCapUSD is zero for a subscription, which has no dollar cap.
	DailyCapUSD float64 `json:"daily_cap_usd"`
}

// ProjectView is one project's line in the dashboard.
type ProjectView struct {
	Name           string  `json:"name"`
	Mode           string  `json:"mode"`
	Todo           int     `json:"todo"`
	InProgress     int     `json:"in_progress"`
	Done           int     `json:"done"`
	Blocked        int     `json:"blocked"`
	SpentTodayUSD  float64 `json:"spent_today_usd"`
	DailyBudgetUSD float64 `json:"daily_budget_usd"`
}

// KPIView is the Wrapped scorecard.
type KPIView struct {
	Commits          int                `json:"commits"`
	CommitsPerHour   float64            `json:"commits_per_hour"`
	FirstPassPct     float64            `json:"first_pass_pct"`
	CacheHitPct      float64            `json:"cache_hit_pct"`
	HasCacheData     bool               `json:"has_cache_data"`
	CostPerCommitUSD float64            `json:"cost_per_commit_usd"`
	LinesAdded       int                `json:"lines_added"`
	LinesRemoved     int                `json:"lines_removed"`
	SpendByProject   map[string]float64 `json:"spend_by_project"`
}

// AccountView is one API account: its state and how much of its budget is left.
type AccountView struct {
	ID            string   `json:"id"`
	Tiers         []string `json:"tiers"`
	Priority      int      `json:"priority"`
	State         string   `json:"state"`
	InFlight      int      `json:"in_flight"`
	MaxConcurrent int      `json:"max_concurrent"`

	DailyBudgetUSD    float64 `json:"daily_budget_usd"`
	SpentTodayUSD     float64 `json:"spent_today_usd"`
	RemainingTodayUSD float64 `json:"remaining_today_usd"`
	TotalBudgetUSD    float64 `json:"total_budget_usd"`
	SpentTotalUSD     float64 `json:"spent_total_usd"`
	RemainingTotalUSD float64 `json:"remaining_total_usd"`
	// BurnPerDayUSD is the average daily spend so far and DaysLeftAtBurn how
	// long the remaining total budget lasts at that pace (zero if unknown).
	BurnPerDayUSD  float64 `json:"burn_per_day_usd"`
	DaysLeftAtBurn float64 `json:"days_left_at_burn"`

	CooldownUntil  time.Time `json:"cooldown_until,omitzero"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`
}

// BudgetView is the sum over every account.
type BudgetView struct {
	DailyBudgetUSD    float64 `json:"daily_budget_usd"`
	SpentTodayUSD     float64 `json:"spent_today_usd"`
	RemainingTodayUSD float64 `json:"remaining_today_usd"`
	TotalBudgetUSD    float64 `json:"total_budget_usd"`
	SpentTotalUSD     float64 `json:"spent_total_usd"`
	RemainingTotalUSD float64 `json:"remaining_total_usd"`
	BurnPerDayUSD     float64 `json:"burn_per_day_usd"`
	DaysLeftAtBurn    float64 `json:"days_left_at_burn"`
}

// RoutingView is one tier of the waterfall.
type RoutingView struct {
	Tier string `json:"tier"`
	// Rule says which tickets use the tier, in plain words.
	Rule string `json:"rule"`
	// Steps lists the accounts in the order they are tried. Steps with the
	// same priority take turns.
	Steps []RoutingStep `json:"steps"`
}

// RoutingStep is one account within a tier.
type RoutingStep struct {
	AccountID string `json:"account_id"`
	Model     string `json:"model"`
	Priority  int    `json:"priority"`
	State     string `json:"state"`
	InFlight  int    `json:"in_flight"`
}

// ActiveRouteView is one running ticket and the account serving it.
type ActiveRouteView struct {
	TicketID  string    `json:"ticket_id"`
	AccountID string    `json:"account_id"`
	Tier      string    `json:"tier"`
	Model     string    `json:"model"`
	Since     time.Time `json:"since"`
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

// Access decides what an invite token may do. Role returns "viewer" or
// "collaborator", or "" for a token that is unknown, expired or revoked.
type Access interface {
	Role(token string) string
}

// Actions are the few things a person can do from the page. They are optional:
// without them the page is read-only.
type Actions interface {
	// SubmitGoal starts work on a new goal. It returns as soon as the goal is
	// accepted; planning happens in the background and shows up in the feed.
	// by says who asked ("owner", or an invite's role).
	SubmitGoal(ctx context.Context, text, by string) error
	// Diff returns the change a commit made, as plain unified-diff text.
	Diff(ctx context.Context, sha string) (string, error)
}

// Options are the optional parts of a dashboard.
type Options struct {
	Access  Access
	Actions Actions
}

// Server is a running dashboard.
type Server interface {
	// Addr is the address actually being listened on, for example
	// "127.0.0.1:3000". Useful when the requested port was 0.
	Addr() string

	// Shutdown stops the server, waiting for requests in flight until ctx ends.
	Shutdown(ctx context.Context) error
}
