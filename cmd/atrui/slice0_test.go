package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
)

func TestAnAttemptReportsHowLongEachStageTookAndHowItEnded(t *testing.T) {
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	o := &orchestrator{}
	o.cfg.Bus, o.cfg.Project = events, "demo"
	r := &ticketRun{o: o, ticket: blackboard.Ticket{ID: "T-1"}}
	r.timing.begin()
	r.timing.workspace, r.timing.agent, r.timing.gate = 2*time.Second, 40*time.Second, 9*time.Second
	r.outcome = outcomeMerged

	r.publishTiming()

	got, err := events.Query(bus.Filter{Types: []string{bus.EventAttemptTimed}})
	must(t, err)
	if len(got) != 1 {
		t.Fatalf("got %d timing events, want 1", len(got))
	}
	d := got[0].Data
	if d["outcome"] != "merged" || d["workspace_ms"] != float64(2000) || d["agent_ms"] != float64(40000) || d["gate_ms"] != float64(9000) {
		t.Errorf("data = %v", d)
	}
}

// An attempt cut short by shutdown has no verdict; it is reported as requeued
// because that is what happens to it.
func TestAnAttemptWithoutAVerdictIsReportedAsRequeued(t *testing.T) {
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	o := &orchestrator{}
	o.cfg.Bus, o.cfg.Project = events, "demo"
	(&ticketRun{o: o, ticket: blackboard.Ticket{ID: "T-1"}}).publishTiming()

	got, _ := events.Query(bus.Filter{Types: []string{bus.EventAttemptTimed}})
	if len(got) != 1 || got[0].Data["outcome"] != "requeued" {
		t.Fatalf("events = %+v", got)
	}
}

func TestStatusSaysSpentWastedAndHeldSeparately(t *testing.T) {
	var out bytes.Buffer
	writeMoneySummary(&out, kpi.Scorecard{
		Commits: 4, CostPerCommitUSD: 0.05,
		Money:         kpi.Money{MergedUSD: 0.15, WastedUSD: 0.05, HeldUSD: 2},
		StageSeconds:  map[string]float64{kpi.StageTotal: 150, kpi.StageWorkspace: 5, kpi.StageAgent: 100, kpi.StageGate: 45},
		TimedAttempts: 5,
		MoneyByProject: map[string]kpi.Money{
			"a": {MergedUSD: 0.15}, "b": {WastedUSD: 0.05},
		},
	})
	text := out.String()
	for _, want := range []string{"$0.20 spent", "$0.05 on work that did not merge, 25%", "$2.00 set aside", "4 commits", "5 attempts, 2.5 min each", "b: $0.05 spent, $0.05 of it wasted"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestStatusStaysQuietWhenNothingHasHappened(t *testing.T) {
	var out bytes.Buffer
	writeMoneySummary(&out, kpi.Scorecard{})
	if out.Len() != 0 {
		t.Errorf("printed %q for an empty scorecard", out.String())
	}
}
