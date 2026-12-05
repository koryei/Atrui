package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/notify"
)

var noon = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func TestAWasteAlertNeedsRealMoneyAndRealWaste(t *testing.T) {
	var w wasteWatch
	if w.shouldAlert(kpi.Money{MergedUSD: 0.01, WastedUSD: 0.04}, noon) {
		t.Error("a few cents should never raise an alarm, even at 80% waste")
	}
	if w.shouldAlert(kpi.Money{MergedUSD: 0.90, WastedUSD: 0.30}, noon) {
		t.Error("25% waste is under the line")
	}
	if !w.shouldAlert(kpi.Money{MergedUSD: 0.60, WastedUSD: 0.40}, noon) {
		t.Error("40% of a dollar wasted should alert")
	}
}

func TestTheAlertIsSentOnceADay(t *testing.T) {
	var w wasteWatch
	bad := kpi.Money{MergedUSD: 0.50, WastedUSD: 0.50}
	if !w.shouldAlert(bad, noon) || w.shouldAlert(bad, noon.Add(2*time.Hour)) {
		t.Error("the same day must alert once")
	}
	if !w.shouldAlert(bad, noon.Add(24*time.Hour)) {
		t.Error("the next day may alert again")
	}
}

func TestTheAlertNamesTheMoneyAndTheTopCause(t *testing.T) {
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	now := time.Now()
	publish := func(typ, ticket string, data map[string]any) {
		_, err := events.Publish(bus.Event{At: now.Add(-time.Minute), Type: typ, Project: "demo", Ticket: ticket, Data: data})
		must(t, err)
	}
	publish(bus.EventRunUsage, "T-1", map[string]any{"cost_usd": 0.40, "attempt": 1})
	publish(bus.EventRunUsage, "T-2", map[string]any{"cost_usd": 0.40, "attempt": 1})
	publish(bus.EventTicketMerged, "T-2", map[string]any{"attempt": 1})
	publish(bus.EventTicketFailed, "T-1", map[string]any{"kind": "impossible_task"})
	publish(bus.EventTicketFailed, "T-1", map[string]any{"kind": "impossible_task"})
	publish(bus.EventTicketFailed, "T-3", map[string]any{"kind": "transient"})

	f := newSwarm(t, devTicket("T-1", "a.txt"))
	f.o.cfg.Bus, f.o.cfg.Project = events, "demo"
	f.o.checkWaste(now)
	f.o.checkWaste(now) // a second look the same day sends nothing

	var waste []notify.Alert
	for _, a := range f.notifier.alerts {
		if a.Kind == notify.KindWaste {
			waste = append(waste, a)
		}
	}
	if len(waste) != 1 {
		t.Fatalf("got %d waste alerts, want 1", len(waste))
	}
	for _, want := range []string{"$0.40 of the $0.80", "50%", "demo", "a task the agent said it could not do (2 times)"} {
		if !strings.Contains(waste[0].Message, want) {
			t.Errorf("alert lacks %q: %s", want, waste[0].Message)
		}
	}
}
