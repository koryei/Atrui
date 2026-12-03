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
	// KPIs is the "Wrapped" scorecard for the last 24 hours, computed from
	// recorded events. Nil when the daemon keeps no event log.
	KPIs *KPIView `json:"kpis,omitempty"`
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

// Server is a running dashboard.
type Server interface {
	// Addr is the address actually being listened on, for example
	// "127.0.0.1:3000". Useful when the requested port was 0.
	Addr() string

	// Shutdown stops the server, waiting for requests in flight until ctx ends.
	Shutdown(ctx context.Context) error
}
