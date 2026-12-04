// Package kpi turns the event log into the "Wrapped" scorecard: a handful of
// numbers that say how well the swarm is doing.
//
// The numbers are only ever computed from recorded events (see package bus),
// never estimated. When there is no data for a figure it is zero, and the
// Has* flags say so, so a screen can show "no data yet" instead of a
// misleading 0%.
//
// The package also keeps the replay timeline: for each goal, the moments that
// made up its build (planning, agents starting, messages between them, file
// edits, test runs, merges), saved in a small SQLite file so a finished goal
// can be played back later at 1x, 5x or 20x.
//
// This file is the package's whole public surface. Start with Compute and
// OpenTimeline.
package kpi

import (
	"time"

	"github.com/koryei/atrui/internal/bus"
)

// Window is how far back Compute looks.
const Window = 24 * time.Hour

// Scorecard is the Wrapped summary of the last Window.
type Scorecard struct {
	// Commits is the number of tickets merged.
	Commits int `json:"commits"`
	// CommitsPerHour is Commits spread over the time covered by the data
	// (at least one hour, at most Window).
	CommitsPerHour float64 `json:"commits_per_hour"`
	// FirstPassPct is the share of merged tickets that needed one attempt.
	FirstPassPct float64 `json:"first_pass_pct"`
	// CacheHitPct is the share of prompt tokens served from the provider's
	// prompt cache, as reported by the provider.
	CacheHitPct  float64 `json:"cache_hit_pct"`
	HasCacheData bool    `json:"has_cache_data"`
	// CostPerCommitUSD is total spending divided by Commits.
	CostPerCommitUSD float64 `json:"cost_per_commit_usd"`
	TotalSpendUSD    float64 `json:"total_spend_usd"`
	// LinesAdded and LinesRemoved add up the merged commits.
	LinesAdded   int `json:"lines_added"`
	LinesRemoved int `json:"lines_removed"`
	// SpendByProject is the money spent per project name.
	SpendByProject map[string]float64 `json:"spend_by_project"`
}

// Compute reads events (in any order) and returns the scorecard for the
// Window that ends at now. Events outside the window are ignored.
func Compute(events []bus.Event, now time.Time) Scorecard { return compute(events, now) }

// The kinds of moment a timeline keeps.
const (
	FramePlan      = "plan"       // the planner started on the goal
	FramePlanned   = "planned"    // the plan is ready (Count tasks)
	FrameSpawn     = "spawn"      // an agent started on a task
	FrameCollab    = "collab"     // a message from one side to another
	FrameFile      = "file"       // an agent wrote a file (Added, Removed)
	FrameTestStart = "test_start" // an agent began running the tests
	FrameTest      = "test"       // the tests finished (OK says whether they passed)
	FrameStep      = "step"       // any other thing an agent said it was doing
	FrameFinish    = "finish"     // an agent's run ended
	FrameMerged    = "merged"     // a task's work was committed
	FrameFailed    = "failed"     // a task or the plan did not work out
	FrameCompleted = "completed"  // every task of the goal is done
)

// Keyframe is one moment in a goal's build. It holds only words and numbers:
// file names and line counts, never the code itself.
type Keyframe struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Project string    `json:"project,omitempty"`
	// Ticket is the task the moment belongs to ("" for the goal as a whole).
	Ticket string `json:"ticket,omitempty"`
	// Agent is the worker's name on screen, for example "Worker T-3".
	Agent string `json:"agent,omitempty"`
	Role  string `json:"role,omitempty"`
	Model string `json:"model,omitempty"`
	// From and To name the two sides of a message.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Text is the plain-words line for the moment.
	Text string `json:"text,omitempty"`
	Path string `json:"path,omitempty"`
	// Added and Removed are line counts of a file edit.
	Added   int `json:"added,omitempty"`
	Removed int `json:"removed,omitempty"`
	// Count is a number of tasks (for FramePlanned).
	Count int `json:"count,omitempty"`
	// OK says whether a test run or an agent's run went well.
	OK bool `json:"ok,omitempty"`
	// Tail is the last lines of a test run's output.
	Tail string `json:"tail,omitempty"`
}

// KeyframeOf turns a bus event into a timeline moment. ok is false for events
// a replay has no use for (money, pushes and so on).
func KeyframeOf(ev bus.Event) (Keyframe, bool) { return keyframeOf(ev) }

// MaxFramesPerGoal bounds how many moments one goal keeps. Past it only the
// milestones (plan, spawn, message, test verdict, merge) are still saved, so a
// very long build cannot grow the file without limit.
const MaxFramesPerGoal = 3000

// Timeline stores the keyframes of goals. It is safe for concurrent use.
type Timeline interface {
	// Record saves one moment of a goal's build.
	Record(goal string, k Keyframe) error
	// Frames returns a goal's moments, oldest first.
	Frames(goal string) ([]Keyframe, error)
	// Counts says how many moments each goal has, so a screen knows which
	// goals can be replayed.
	Counts() (map[string]int, error)
	// Close closes the file.
	Close() error
}

// OpenTimeline opens (or creates) the timeline kept in the SQLite file at
// path. Pass ":memory:" for one that is not kept.
func OpenTimeline(path string) (Timeline, error) { return openTimeline(path) }

// Playback is a goal's build laid out for a player: every moment with its
// time in milliseconds from the start, and the whole length.
type Playback struct {
	DurationMS int64       `json:"duration_ms"`
	Frames     []PlayFrame `json:"frames"`
}

// PlayFrame is a keyframe placed on the player's clock.
type PlayFrame struct {
	AtMS int64 `json:"at_ms"`
	Keyframe
}

// Replay places frames (oldest first) on a clock that starts at zero. A pause
// longer than maxGap between two moments is shortened to maxGap, so waiting
// for a slow model does not make the replay drag. Frames are not reordered.
func Replay(frames []Keyframe, maxGap time.Duration) Playback { return replay(frames, maxGap) }
