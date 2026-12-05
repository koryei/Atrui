package kpi

import (
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
)

var t0 = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

func usage(min int, ticket string, data map[string]any) bus.Event {
	return bus.Event{At: t0.Add(time.Duration(min) * time.Minute), Type: bus.EventRunUsage, Project: "p", Ticket: ticket, Data: data}
}

func merged(min int, ticket string, attempt int) bus.Event {
	return bus.Event{At: t0.Add(time.Duration(min) * time.Minute), Type: bus.EventTicketMerged, Project: "p", Ticket: ticket, Data: map[string]any{"attempt": attempt}}
}

// Tries before the one that merged are wasted; the one that merged is not.
func TestEarlierTriesOfAMergedTaskAreWasted(t *testing.T) {
	events := []bus.Event{
		usage(1, "T-1", map[string]any{"cost_usd": 0.10, "attempt": 1}),
		usage(5, "T-1", map[string]any{"cost_usd": 0.20, "attempt": 2}),
		merged(6, "T-1", 2),
	}
	total, byProject := splitMoney(events)
	if !near(total.MergedUSD, 0.20) || !near(total.WastedUSD, 0.10) || total.HeldUSD != 0 {
		t.Fatalf("money = %+v", total)
	}
	if byProject["p"] != total {
		t.Errorf("per project = %+v, want %+v", byProject["p"], total)
	}
	if !near(total.WastePct(), 100*0.10/0.30) {
		t.Errorf("waste pct = %v", total.WastePct())
	}
}

func TestEveryTryOfATaskThatNeverMergedIsWasted(t *testing.T) {
	total, _ := splitMoney([]bus.Event{
		usage(1, "T-1", map[string]any{"cost_usd": 0.05}),
		usage(2, "T-1", map[string]any{"cost_usd": 0.07}),
	})
	if !near(total.WastedUSD, 0.12) || total.MergedUSD != 0 {
		t.Fatalf("money = %+v", total)
	}
}

// A run priced later takes the place of the held figure for the same run.
func TestAHeldRunBecomesItsRealCostWhenItSettles(t *testing.T) {
	held := map[string]any{"cost_usd": 0.0, "held_usd": 1.0, "pending": true, "attempt": 1}
	events := []bus.Event{usage(1, "T-1", held), merged(2, "T-1", 1)}

	total, _ := splitMoney(events)
	if total.HeldUSD != 1 || total.SpentUSD() != 0 {
		t.Fatalf("before settling: %+v, want $1 held and nothing spent", total)
	}

	events = append(events, usage(5, "T-1", map[string]any{"cost_usd": 0.06, "settled": true}))
	total, _ = splitMoney(events)
	if total.HeldUSD != 0 || !near(total.MergedUSD, 0.06) || total.WastedUSD != 0 {
		t.Fatalf("after settling: %+v, want $0.06 on the commit and nothing held", total)
	}
}

// Charges settle in the order the runs finished, so the first settled event
// belongs to the first held run, which here was the wasted try.
func TestSettledChargesFollowTheOrderOfTheRuns(t *testing.T) {
	events := []bus.Event{
		usage(1, "T-1", map[string]any{"held_usd": 1.0, "pending": true, "attempt": 1}),
		usage(3, "T-1", map[string]any{"held_usd": 1.0, "pending": true, "attempt": 2}),
		merged(4, "T-1", 2),
		usage(8, "T-1", map[string]any{"cost_usd": 0.03, "settled": true}),
		usage(9, "T-1", map[string]any{"cost_usd": 0.09, "settled": true}),
	}
	total, _ := splitMoney(events)
	if !near(total.WastedUSD, 0.03) || !near(total.MergedUSD, 0.09) || total.HeldUSD != 0 {
		t.Fatalf("money = %+v", total)
	}
}

func TestOldEventsWithoutAnAttemptStillSplitSensibly(t *testing.T) {
	events := []bus.Event{
		usage(1, "T-1", map[string]any{"cost_usd": 0.10}),
		usage(2, "T-1", map[string]any{"cost_usd": 0.30}),
		{At: t0.Add(3 * time.Minute), Type: bus.EventTicketMerged, Project: "p", Ticket: "T-1"},
	}
	total, _ := splitMoney(events)
	if !near(total.WastedUSD, 0.10) || !near(total.MergedUSD, 0.30) {
		t.Fatalf("money = %+v, want the last run to be the one that merged", total)
	}
}

func TestMoneyIsKeptApartPerProject(t *testing.T) {
	a := usage(1, "T-1", map[string]any{"cost_usd": 0.10})
	b := usage(2, "T-1", map[string]any{"cost_usd": 0.50})
	b.Project = "other"
	_, byProject := splitMoney([]bus.Event{a, b})
	if !near(byProject["p"].WastedUSD, 0.10) || !near(byProject["other"].WastedUSD, 0.50) {
		t.Fatalf("per project = %+v", byProject)
	}
}

func TestStageAveragesIgnoreStagesAnAttemptNeverReached(t *testing.T) {
	timed := func(min int, data map[string]any) bus.Event {
		return bus.Event{At: t0.Add(time.Duration(min) * time.Minute), Type: bus.EventAttemptTimed, Data: data}
	}
	now := t0.Add(time.Hour)
	events := []bus.Event{
		timed(1, map[string]any{"workspace_ms": 2000, "agent_ms": 60000, "gate_ms": 30000, "total_ms": 92000}),
		timed(2, map[string]any{"workspace_ms": 4000, "agent_ms": 0, "gate_ms": 0, "total_ms": 4000}), // failed to prepare
	}
	got, n := averageStages(events, now.Add(-Window), now)
	if n != 2 {
		t.Fatalf("attempts = %d, want 2", n)
	}
	if !near(got[StageAgent], 60) || !near(got[StageWorkspace], 3) || !near(got[StageTotal], 48) {
		t.Errorf("averages = %v", got)
	}
}

func TestScorecardCarriesTheMoneySplitAndTimes(t *testing.T) {
	now := t0.Add(time.Hour)
	sc := Compute([]bus.Event{
		usage(1, "T-1", map[string]any{"cost_usd": 0.10, "attempt": 1}),
		usage(5, "T-1", map[string]any{"cost_usd": 0.20, "attempt": 2}),
		merged(6, "T-1", 2),
		{At: t0.Add(7 * time.Minute), Type: bus.EventAttemptTimed, Data: map[string]any{"total_ms": 10000}},
	}, now)
	if !near(sc.TotalSpendUSD, sc.Money.SpentUSD()) {
		t.Errorf("total %v and split %v disagree", sc.TotalSpendUSD, sc.Money.SpentUSD())
	}
	if !near(sc.Money.WastedUSD, 0.10) || sc.TimedAttempts != 1 || !near(sc.StageSeconds[StageTotal], 10) {
		t.Errorf("scorecard = %+v", sc)
	}
}
