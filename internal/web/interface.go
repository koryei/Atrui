// Package web serves the live dashboard on 127.0.0.1:28784: a single dark
// page, embedded in the binary, that asks /api/status every couple of seconds.
// It shows the goals people have set (threads), what the agents are doing in
// plain English, the connected providers and what they cost, and the code each
// finished task changed.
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
	"errors"
	"time"
)

// DefaultPort is the port the dashboard prefers. 28784 spells ATRUI on a phone
// keypad, and it sits below the range operating systems hand out to programs
// at random (32768 and up on Linux), so it rarely meets anything else. Port
// 3000, which Node, Rails and many other tools use, is deliberately avoided.
const DefaultPort = "28784"

// DefaultAddr is where the dashboard listens unless told otherwise. It is the
// loopback address on purpose: the dashboard can submit goals, ship commits
// and change the budget, so it must not answer to the whole coffee shop by
// default. Reaching it from another computer is an explicit choice
// (`--addr :28784`) and is then the owner's decision to protect.
const DefaultAddr = "127.0.0.1:" + DefaultPort

// FallbackPorts is how many ports after DefaultPort are tried when it is
// taken, before the computer is asked for any free one.
const FallbackPorts = 10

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

	// Swarm is the live view of every agent at work and what they say to each
	// other. It is also pushed to the browser by /api/swarm/stream.
	Swarm SwarmView `json:"swarm"`

	// KPIs is the "Wrapped" scorecard for the last 24 hours, computed from
	// recorded events. Nil when the daemon keeps no event log.
	KPIs *KPIView `json:"kpis,omitempty"`

	// IPC is how long a round trip over the daemon's local socket takes, as
	// measured by the daemon itself. Nil until the first measurement.
	IPC *IPCView `json:"ipc,omitempty"`

	// UpdateAvailable is the newest Atrui version when it is newer than the
	// one running, and empty when there is nothing to offer. The screen shows
	// a quiet note when it is set.
	UpdateAvailable string `json:"update_available,omitempty"`

	// Recovery is set when a goal could not start because the project's own
	// tests already fail. It carries the two ways out, so the screen can offer
	// them as a choice instead of telling a person to edit a file by hand.
	Recovery *RecoveryView `json:"recovery,omitempty"`
}

// RecoveryView is a goal that could not start because the project's tests
// already fail, and the two ways out of it.
type RecoveryView struct {
	// Goal is the goal that did not start, and Project the project it was for.
	Goal    string `json:"goal"`
	Project string `json:"project"`
	// Message is the one plain sentence the feed already shows.
	Message string `json:"message"`
	// Detail is the end of what the failing tests printed, so a person can see
	// what actually broke.
	Detail string `json:"detail,omitempty"`
	// BuildCmd is the quicker check that can stand in for the failing tests.
	// It is empty when Atrui could not work one out, and the screen then offers
	// only the repair.
	BuildCmd string `json:"build_cmd,omitempty"`
}

// SwarmView is the live swarm theater: the agents at work (and any that
// finished a moment ago) and the messages passing between them.
type SwarmView struct {
	// Agents are in the order they started, newest first.
	Agents []SwarmAgentView `json:"agents"`
	// Collab is the agent-to-agent feed, newest first.
	Collab []SwarmCollabView `json:"collab"`
	// Projects are the projects that have agents, so a screen can filter.
	Projects []string `json:"projects"`
	// Orchestrator is the planner at the centre of the topology map.
	Orchestrator SwarmOrchestrator `json:"orchestrator"`
	// History holds agents that finished some time ago, newest first, with
	// short streams. Only the terminal's replay uses it, and it is left out
	// of the live stream to keep each push small.
	History []SwarmAgentView `json:"history,omitempty"`
}

// SwarmOrchestrator is the orchestrator as the swarm views draw it.
type SwarmOrchestrator struct {
	// Name is always "Orchestrator"; it is what collaboration messages use.
	Name string `json:"name"`
	// Model is the friendly model name, for example "Particle-1".
	Model string `json:"model"`
	// Busy is true while any agent works or the orchestrator spoke lately.
	Busy bool `json:"busy"`
}

// SwarmAgentView is one worker agent and its live edits.
type SwarmAgentView struct {
	// ID is unique across projects, for example "Atrui/T-003".
	ID      string `json:"id"`
	Project string `json:"project"`
	Ticket  string `json:"ticket"`
	// Name is what the agent is called on screen, for example "Worker T-003".
	Name  string `json:"name"`
	Title string `json:"title"`
	Role  string `json:"role"`
	// Model is the friendly model name, for example "Sol" or "Particle-1".
	Model string `json:"model"`
	// State is "working", "testing", "done" or "stopped".
	State string `json:"state"`
	// Step is what the agent is doing right now, in plain words.
	Step    string    `json:"step"`
	Started time.Time `json:"started"`
	// Ended is set once the agent has finished.
	Ended   time.Time `json:"ended,omitzero"`
	CostUSD float64   `json:"cost_usd"`
	Added   int       `json:"added"`
	Removed int       `json:"removed"`
	// Files are the files the agent may change.
	Files []string `json:"files"`
	// Stream is the agent's recent file edits and test runs, oldest first.
	Stream []SwarmStreamView `json:"stream"`
}

// SwarmStreamView is one live edit or test run of an agent.
type SwarmStreamView struct {
	At time.Time `json:"at"`
	// Kind is "file", "check" or "step".
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Path    string `json:"path,omitempty"`
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
	// Done and OK describe a test run: finished, and passed.
	Done bool `json:"done,omitempty"`
	OK   bool `json:"ok,omitempty"`
	// Tail is the last lines of a finished test run's output.
	Tail string `json:"tail,omitempty"`
}

// SwarmCollabView is one message between two agents, or between an agent and
// the orchestrator or the QA step.
type SwarmCollabView struct {
	At      time.Time `json:"at"`
	Project string    `json:"project,omitempty"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Text    string    `json:"text"`
}

// SwarmFeed supplies the live swarm. It is optional.
type SwarmFeed interface {
	// Swarm returns the current view.
	Swarm() SwarmView
	// Watch returns a channel that gets a signal whenever the swarm changes
	// (signals may be merged), and a function that stops watching.
	Watch() (changes <-chan struct{}, stop func())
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
	// Wave is the round the goal is in, and Progress one line saying where it
	// stands ("Wave 3 · 18 tasks merged · Auditing remaining gaps…"). Both are
	// empty for goals that are not built in waves.
	Wave     int    `json:"wave,omitempty"`
	Progress string `json:"progress,omitempty"`
	// NeedsYou is why this goal stopped and is waiting for a person, in the
	// words the daemon already wrote for the alert. It is empty for a goal that
	// is not waiting. A screen that shows "needs you" without this is telling
	// someone that something is wrong and refusing to say what.
	NeedsYou string `json:"needs_you,omitempty"`
	// Checks are the things only a person can check for this goal (a real
	// outside service, a real device). They are never given to an agent, so
	// they are the one part of a goal that cannot finish on its own.
	Checks []string `json:"checks,omitempty"`
	// Frames is how many moments of this goal's build were saved. When it is
	// above zero the page offers "Replay build".
	Frames int `json:"frames,omitempty"`
	// Author is the name of the person who asked for the goal, when known.
	Author string `json:"author,omitempty"`

	// PreviewURL is a link to try the finished work, when the project has a
	// preview set up and the goal is done.
	PreviewURL string `json:"preview_url,omitempty"`
	// RolledBack is true once the goal's commits were undone.
	RolledBack bool `json:"rolled_back,omitempty"`
	// Shipped is true once the goal was sent to main; ShipURL is where (a
	// pull request), when there is one.
	Shipped bool   `json:"shipped,omitempty"`
	ShipURL string `json:"ship_url,omitempty"`
	// CanRollback and CanShip say which one-tap controls make sense now.
	CanRollback bool `json:"can_rollback,omitempty"`
	CanShip     bool `json:"can_ship,omitempty"`
}

// TaskView is one small piece of a goal.
type TaskView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is "waiting", "working", "done" or "stuck".
	State string `json:"state"`
	// Commit is the short id of the commit a finished task made.
	Commit string `json:"commit,omitempty"`
	// Note is why a stuck task is stuck, in plain words. It is the only place
	// the actual failure is written down, so a screen that offers to retry or
	// skip a task shows it first.
	Note string `json:"note,omitempty"`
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
	// CostUSD is what this step cost, when it is known. Zero means free or
	// not measured, and is never shown as "$0.00".
	CostUSD float64 `json:"cost_usd,omitempty"`
	// CostOnly is true for a line that exists only to report money. A feed
	// that shows every one of them buries the lines that say what happened, so
	// a screen is free to add them up into one row instead.
	CostOnly bool `json:"cost_only,omitempty"`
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
	Active int `json:"active"`
	// SpentTodayUSD is money actually paid; HeldTodayUSD is money only set aside
	// for runs that are in flight or not priced yet. They are never added up.
	SpentTodayUSD float64 `json:"spent_today_usd"`
	HeldTodayUSD  float64 `json:"held_today_usd"`
	// DailyCapUSD is zero for a subscription, which has no dollar cap.
	DailyCapUSD float64 `json:"daily_cap_usd"`
}

// ProjectView is one project's line in the dashboard.
type ProjectView struct {
	Name string `json:"name"`
	// Path is the project's folder, so a switcher can tell two projects with
	// similar names apart.
	Path string `json:"path,omitempty"`
	// Purpose is one line on what the project is for, and Stack what it is
	// built with, both read from the project's own files (see internal/profile).
	Purpose        string  `json:"purpose,omitempty"`
	Stack          string  `json:"stack,omitempty"`
	Mode           string  `json:"mode"`
	Todo           int     `json:"todo"`
	InProgress     int     `json:"in_progress"`
	Done           int     `json:"done"`
	Blocked        int     `json:"blocked"`
	SpentTodayUSD  float64 `json:"spent_today_usd"`
	DailyBudgetUSD float64 `json:"daily_budget_usd"`
}

// HourView is one clock hour of the last day.
type HourView struct {
	Start    time.Time `json:"start"`
	Commits  int       `json:"commits"`
	Failed   int       `json:"failed"`
	SpentUSD float64   `json:"spent_usd"`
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
	// MergedUSD, WastedUSD and HeldUSD split the spending: money behind a
	// commit, money behind nothing, and money only set aside for runs whose
	// real cost is not known yet. WastePct is wasted over merged plus wasted.
	MergedUSD float64 `json:"merged_usd"`
	WastedUSD float64 `json:"wasted_usd"`
	HeldUSD   float64 `json:"held_usd"`
	WastePct  float64 `json:"waste_pct"`
	// StageSeconds is the average time an attempt spent per stage.
	StageSeconds map[string]float64 `json:"stage_seconds"`
	// Hours is the last 24 hours, hour by hour, oldest first: the series the
	// dashboard's charts draw. Empty when the daemon keeps no event log.
	Hours []HourView `json:"hours,omitempty"`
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
	HeldTodayUSD      float64 `json:"held_today_usd"`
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
	HeldTodayUSD      float64 `json:"held_today_usd"`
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

// Identifier is an optional extra for an Access: it says who holds a token, so
// the page can show who is online and goals can name their author. Identify
// returns a stable id for the person (the same for every visit) and the name
// to show; both are empty for an unknown token.
type Identifier interface {
	Identify(token string) (id, name string)
}

// PersonView is one person who has the dashboard open right now.
type PersonView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Role is "owner", "collaborator" or "viewer".
	Role string `json:"role"`
	// Focus is the id of the goal they have open, if any.
	Focus string `json:"focus,omitempty"`
	// You is true for the person asking.
	You bool `json:"you,omitempty"`
}

// PresenceView is who is online, as one person sees it.
type PresenceView struct {
	People []PersonView `json:"people"`
}

// Actions are the few things a person can do from the page. They are optional:
// without them the page is read-only.
type Actions interface {
	// SubmitGoal starts work on a new goal. It returns as soon as the goal is
	// accepted; planning happens in the background and shows up in the feed.
	// by says who asked: the person's name when the dashboard knows it,
	// otherwise their role ("owner", "collaborator").
	SubmitGoal(ctx context.Context, text, by string) error
	// Diff returns the change a commit made, as plain unified-diff text.
	Diff(ctx context.Context, sha string) (string, error)
}

// FileLister is an optional extra of Actions: it lists a project's files so
// the prompt bar can complete an @path. Project "" means the daemon's own
// project. Names are relative to the project folder.
type FileLister interface {
	ProjectFiles(ctx context.Context, project string) ([]string, error)
}

// Dispatcher is an optional extra of Actions. When the actions can also say
// which goal a request became, the Remy.plus endpoint /api/v1/remy/dispatch is
// switched on, so a caller gets an id it can ask about later.
type Dispatcher interface {
	// DispatchGoal starts a goal like SubmitGoal and says what it became. The
	// text may begin with @project to pick the project.
	DispatchGoal(ctx context.Context, text, by string) (DispatchedGoal, error)
}

// DispatchedGoal is the answer to a dispatch.
type DispatchedGoal struct {
	ID      string `json:"goal_id"`
	Project string `json:"project"`
	Title   string `json:"title"`
}

// DigestView is what GET /api/v1/remy/digest returns: the state of the work in
// plain English, with the numbers behind it, for an assistant (Remy.plus) to
// read out or relay. Everything in it is also on the dashboard.
type DigestView struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Summary is a few plain sentences. Speech is one or two short ones that
	// are comfortable to read aloud (no links, no symbols).
	Summary string `json:"summary"`
	Speech  string `json:"speech"`
	// Goal is set when one goal was asked for; Goals lists the latest goals
	// otherwise.
	Goal   *DigestGoal  `json:"goal,omitempty"`
	Goals  []DigestGoal `json:"goals,omitempty"`
	Budget *DigestSpend `json:"budget,omitempty"`
}

// DigestGoal is one goal in a digest.
type DigestGoal struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Project  string         `json:"project,omitempty"`
	Author   string         `json:"author,omitempty"`
	State    string         `json:"state"`
	Progress DigestProgress `json:"progress"`
	Summary  string         `json:"summary"`
	Speech   string         `json:"speech"`
	// Tasks and Commits are only filled in when a single goal is asked for.
	Tasks      []TaskView `json:"tasks,omitempty"`
	Commits    []string   `json:"commits,omitempty"`
	PreviewURL string     `json:"preview_url,omitempty"`
	RolledBack bool       `json:"rolled_back,omitempty"`
	Shipped    bool       `json:"shipped,omitempty"`
	ShipURL    string     `json:"ship_url,omitempty"`
}

// DigestProgress counts a goal's tasks by what they are doing.
type DigestProgress struct {
	Total   int `json:"total"`
	Done    int `json:"done"`
	Working int `json:"working"`
	Waiting int `json:"waiting"`
	Stuck   int `json:"stuck"`
}

// DigestSpend is what has been spent today.
type DigestSpend struct {
	SpentTodayUSD float64 `json:"spent_today_usd"`
	DailyLimitUSD float64 `json:"daily_limit_usd,omitempty"`
}

// ReplayView is one goal's build laid out for the replay player.
type ReplayView struct {
	Goal  ReplayGoal `json:"goal"`
	Tasks []TaskView `json:"tasks"`
	// DurationMS is the length of the replay at 1x, in milliseconds. Long
	// pauses in the real build are already shortened.
	DurationMS int64         `json:"duration_ms"`
	Frames     []ReplayFrame `json:"frames"`
}

// ReplayGoal says which goal a replay is of.
type ReplayGoal struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
	State   string `json:"state"`
}

// ReplayFrame is one moment of the build, placed AtMS milliseconds after the
// start. Kind is one of plan, planned, spawn, collab, file, test_start, test,
// step, finish, merged, failed or completed. A frame holds words and numbers,
// never code.
type ReplayFrame struct {
	AtMS    int64  `json:"at_ms"`
	Kind    string `json:"kind"`
	Project string `json:"project,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Role    string `json:"role,omitempty"`
	Model   string `json:"model,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Text    string `json:"text,omitempty"`
	Path    string `json:"path,omitempty"`
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
	Count   int    `json:"count,omitempty"`
	OK      bool   `json:"ok,omitempty"`
	Tail    string `json:"tail,omitempty"`
}

// ErrNotFound is what a feed returns for a goal it knows nothing about.
var ErrNotFound = errors.New("not found")

// ErrGoalMovedOn is what a controller returns when a person acts on a goal
// that has already changed state (it finished, paused or moved to another
// wave), so the app says so instead of applying the action to something else.
var ErrGoalMovedOn = errors.New("goal moved on")

// ReplayFeed supplies the "Replay build" player. It is optional.
type ReplayFeed interface {
	// Replay returns the saved build of a goal, or ErrNotFound.
	Replay(ctx context.Context, goal string) (ReplayView, error)
}

// Controller is what the app's prompt bar and its controls call: the same
// actions the terminal already has, behind one boundary so the web package
// never needs to know how the daemon carries them out. It is optional.
type Controller interface {
	// Say sends one typed line to the orchestrator. A line may be a question,
	// a steering command or a request to build something; the answer says
	// which, and GoalID is set when a goal actually started.
	Say(ctx context.Context, project, text, by string) (SayResult, error)
	// Answer carries out a choice about a goal that is waiting for a person.
	Answer(ctx context.Context, goalID, choice, by string) (string, error)
	// Steer pauses, resumes, retries, skips or cancels. Task is optional.
	Steer(ctx context.Context, project, action, task, by string) (string, error)
	// Recover carries out a person's choice about a goal that could not
	// start because the project's own tests already fail.
	Recover(ctx context.Context, goalID, choice, by string) (string, error)
	// SetBudget changes a project's daily limit, in dollars.
	SetBudget(ctx context.Context, project string, usd float64, by string) (string, error)
}

// The prompt bar's two modes. The person picks one, so it is always plain
// whether a line is talk or a request for code: talk can answer and steer but
// never starts a goal, and build always starts one.
const (
	// SayTalk answers a line about the project. It never starts a goal.
	SayTalk = "talk"
	// SayBuild starts a goal from the line, as typed.
	SayBuild = "build"
)

// ModeController is an optional extra of Controller for the prompt bar's two
// modes. A Controller without it only takes lines with no mode (Say decides),
// and a line sent with a mode is refused rather than guessed at, because a
// guess could start paid work the person only meant to talk about.
type ModeController interface {
	// Talk answers a line and may steer the work, but never starts a goal.
	// A line that asks for code is answered with a note to switch to build.
	Talk(ctx context.Context, project, text, by string) (SayResult, error)
	// Build starts a goal from the line and reports which one.
	Build(ctx context.Context, project, text, by string) (SayResult, error)
}

// SayResult is what the orchestrator did with a typed line.
type SayResult struct {
	// Answer is the reply to show the person, verbatim.
	Answer string `json:"answer"`
	// GoalID is filled when the line started a goal.
	GoalID string `json:"goal_id,omitempty"`
	// Handled is true when the line was answered or steered, so no goal
	// started.
	Handled bool `json:"handled"`
}

// StatusFeed signals whenever the dashboard's picture may have changed. It is
// what the live stream listens to. It is optional.
type StatusFeed interface {
	// Watch returns a channel that gets a signal on every change (signals may
	// be merged), and a function that stops watching.
	Watch() (<-chan struct{}, func())
}

// Options are the optional parts of a dashboard.
type Options struct {
	Access  Access
	Actions Actions
	// Swarm, when set, turns on the live swarm stream at /api/swarm/stream.
	Swarm SwarmFeed
	// Replay, when set, turns on /api/goals/{id}/replay.
	Replay ReplayFeed
	// Safety, when set, turns on the one-tap controls: undoing a goal and
	// sending it to main.
	Safety Safety
	// OwnerName is how the person running Atrui is shown to others ("Owner"
	// when empty).
	OwnerName string
	// Passcode, when set and not off, puts a six-digit code in front of the
	// dashboard: a remote visitor signs in with it, and the session cookie it
	// sets carries owner rights. The person at the machine never needs it.
	Passcode *Passcode
	// Controller, when set, turns on the app's actions: the prompt bar, the
	// answer card, the steering controls and the budget.
	Controller Controller
	// Stream, when set, turns on /api/stream: the whole status pushed on
	// every change instead of the page asking for it.
	Stream StatusFeed
}

// Safety is what the one-tap controls ask of the program that runs the work.
// Each call returns one plain sentence saying what happened, or an error whose
// text is safe to show to the person. ErrNotFound means there is no such goal.
// Only the owner and collaborators may call these; the dashboard checks that.
type Safety interface {
	// RollbackGoal undoes every commit the goal made, in one new commit. It
	// either undoes all of them or none.
	RollbackGoal(ctx context.Context, goalID, by string) (string, error)
	// ShipGoal sends the goal's commits to main through a pull request.
	ShipGoal(ctx context.Context, goalID, by string) (string, error)
}

// Server is a running dashboard.
type Server interface {
	// Addr is the address actually being listened on, for example
	// "127.0.0.1:28784". Useful when the requested port was 0 or the
	// preferred port was taken.
	Addr() string

	// Shutdown stops the server, waiting for requests in flight until ctx ends.
	Shutdown(ctx context.Context) error
}

// IPCView is the live speed of the local socket the agents talk to.
type IPCView struct {
	// Samples is how many recent round trips the figures come from.
	Samples int `json:"samples"`
	// P50Micros and P95Micros are the typical and the slow-end round trip, in
	// microseconds.
	P50Micros float64 `json:"p50_micros"`
	P95Micros float64 `json:"p95_micros"`
	// WithinBudget is true when P95 is under half a millisecond.
	WithinBudget bool `json:"within_budget"`
}
