package kpi

import (
	"math"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestComputeScorecard(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	events := []bus.Event{
		{At: at(4), Type: bus.EventTicketMerged, Data: map[string]any{"first_pass": true, "added": 10, "removed": 2}},
		{At: at(3), Type: bus.EventTicketMerged, Data: map[string]any{"first_pass": false, "added": float64(5), "removed": float64(1)}},
		{At: at(3), Type: bus.EventRunUsage, Project: "a", Data: map[string]any{"cost_usd": 0.30, "prompt_tokens": 1000, "cached_tokens": 900}},
		{At: at(2), Type: bus.EventRunUsage, Project: "b", Data: map[string]any{"cost_usd": 0.10, "prompt_tokens": 1000, "cached_tokens": 950}},
		{At: at(30), Type: bus.EventTicketMerged, Data: map[string]any{"first_pass": true}}, // too old
	}
	sc := Compute(events, now)

	if sc.Commits != 2 || !near(sc.FirstPassPct, 50) {
		t.Errorf("commits=%d firstPass=%v", sc.Commits, sc.FirstPassPct)
	}
	if !sc.HasCacheData || !near(sc.CacheHitPct, 92.5) {
		t.Errorf("cache = %v (has %v)", sc.CacheHitPct, sc.HasCacheData)
	}
	if !near(sc.TotalSpendUSD, 0.40) || !near(sc.CostPerCommitUSD, 0.20) {
		t.Errorf("spend=%v perCommit=%v", sc.TotalSpendUSD, sc.CostPerCommitUSD)
	}
	if sc.LinesAdded != 15 || sc.LinesRemoved != 3 {
		t.Errorf("lines +%d -%d", sc.LinesAdded, sc.LinesRemoved)
	}
	if !near(sc.SpendByProject["a"], 0.30) || !near(sc.SpendByProject["b"], 0.10) {
		t.Errorf("per project = %v", sc.SpendByProject)
	}
	if !near(sc.CommitsPerHour, 0.5) { // 2 commits over the 4 hours of data
		t.Errorf("commits/hour = %v", sc.CommitsPerHour)
	}
}

func TestComputeWithNoEvents(t *testing.T) {
	sc := Compute(nil, time.Now())
	if sc.Commits != 0 || sc.HasCacheData || sc.CostPerCommitUSD != 0 {
		t.Fatalf("empty log should give an empty scorecard: %+v", sc)
	}
}

func TestHoursSplitTheWindowByClockHour(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 20, 0, 0, time.UTC)
	events := []bus.Event{
		{At: now.Add(-5 * time.Minute), Type: bus.EventTicketMerged},
		{At: now.Add(-10 * time.Minute), Type: bus.EventRunUsage, Data: map[string]any{"cost_usd": 0.25}},
		{At: now.Add(-25 * time.Minute), Type: bus.EventTicketFailed},              // 11:55, the hour before
		{At: now.Add(-23*time.Hour - 30*time.Minute), Type: bus.EventTicketMerged}, // inside the window, but before its first clock hour
	}
	sc := Compute(events, now)
	if len(sc.Hours) != 24 {
		t.Fatalf("got %d hours, want 24", len(sc.Hours))
	}
	last, before := sc.Hours[23], sc.Hours[22]
	if !last.Start.Equal(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)) || last.Commits != 1 || !near(last.SpentUSD, 0.25) {
		t.Errorf("last hour = %+v", last)
	}
	if before.Failed != 1 || before.Commits != 0 {
		t.Errorf("hour before = %+v", before)
	}
	total := 0
	for _, h := range sc.Hours {
		total += h.Commits
	}
	if total != 1 {
		t.Errorf("commits across the hours = %d, want 1: the 12:50 the day before starts before the first column", total)
	}
}
