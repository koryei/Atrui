// Package kpi turns the event log into the "Wrapped" scorecard: a handful of
// numbers that say how well the swarm is doing.
//
// The numbers are only ever computed from recorded events (see package bus),
// never estimated. When there is no data for a figure it is zero, and the
// Has* flags say so, so a screen can show "no data yet" instead of a
// misleading 0%.
//
// This file is the package's whole public surface. Start with Compute.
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
