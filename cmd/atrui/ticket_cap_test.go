package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/kpi"
)

func usageEvent(ticket string, data map[string]any) bus.Event {
	return bus.Event{Type: bus.EventRunUsage, Project: "demo", Ticket: ticket, Data: data}
}

func TestATicketsCostAddsUpAcrossItsAttempts(t *testing.T) {
	events := []bus.Event{
		usageEvent("T-1", map[string]any{"cost_usd": 0.10}),
		usageEvent("T-1", map[string]any{"cost_usd": 0.15}),
		usageEvent("T-2", map[string]any{"cost_usd": 9.00}), // another task
	}
	settled, held := kpi.TicketCost(events, "demo", "T-1")
	if settled != 0.25 || held != 0 {
		t.Errorf("settled %v held %v, want 0.25 and none", settled, held)
	}
}

func TestARunWhoseChargeIsUnknownIsPricedAtTheUsualCostNotTheHold(t *testing.T) {
	events := []bus.Event{
		usageEvent("T-0", map[string]any{"cost_usd": 0.04}),
		usageEvent("T-9", map[string]any{"cost_usd": 0.06}),
		usageEvent("T-9", map[string]any{"cost_usd": 0.08}),
		usageEvent("T-1", map[string]any{"cost_usd": 0.0, "held_usd": 1.0, "pending": true}),
	}
	if got := kpi.TypicalRunCost(events); got != 0.06 {
		t.Errorf("typical = %v, want the median 0.06", got)
	}
	if got := kpi.TypicalRunCost(nil); got != kpi.DefaultRunCostUSD {
		t.Errorf("typical with no data = %v", got)
	}
	settled, held := kpi.TicketCost(events, "demo", "T-1")
	if settled != 0 || held != 1 {
		t.Errorf("settled %v held %v, want one unpriced run", settled, held)
	}
	events = append(events, usageEvent("T-1", map[string]any{"cost_usd": 0.05, "settled": true}))
	if settled, held := kpi.TicketCost(events, "demo", "T-1"); settled != 0.05 || held != 0 {
		t.Errorf("after settling: %v and %d held", settled, held)
	}
}

func accountSwarmWithBus(t *testing.T, tickets ...blackboard.Ticket) *swarmFixture {
	t.Helper()
	f := newAccountSwarm(t, tickets...)
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	f.o.cfg.Bus, f.o.cfg.Project = events, "demo"
	return f
}

// Three tries at 30 cents would cost 90 cents; the allowance is 50.
func TestATaskIsStoppedOnceItsTriesHaveCostTheAllowance(t *testing.T) {
	f := accountSwarmWithBus(t, scopedTicket("T-1"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Summary: "could not do it", CostUSD: 0.30}, nil
	}
	f.run()

	got := f.ticket("T-1")
	if got.Attempts != 2 || got.Status != blackboard.StatusBlocked {
		t.Fatalf("ticket tried %d times and is %s, want blocked after 2", got.Attempts, got.Status)
	}
	if !strings.Contains(got.Note, "has cost about $0.60") || !strings.Contains(got.Note, "$0.50") {
		t.Errorf("note = %q, want what it cost and the limit", got.Note)
	}
}

func TestACheapTaskKeepsAllItsTries(t *testing.T) {
	f := accountSwarmWithBus(t, scopedTicket("T-1"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Summary: "could not do it", CostUSD: 0.05}, nil
	}
	f.run()

	if got := f.ticket("T-1"); got.Attempts != blackboard.MaxAttempts {
		t.Errorf("ticket tried %d times, want %d", got.Attempts, blackboard.MaxAttempts)
	}
}

func TestTheCapCanBeTurnedOff(t *testing.T) {
	f := accountSwarmWithBus(t, scopedTicket("T-1"))
	f.o.cfg.TicketCapUSD = -1
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Summary: "could not do it", CostUSD: 0.30}, nil
	}
	f.run()

	if got := f.ticket("T-1"); got.Attempts != blackboard.MaxAttempts {
		t.Errorf("ticket tried %d times, want %d with the cap off", got.Attempts, blackboard.MaxAttempts)
	}
}
