package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// A run that AgentRun has not priced yet must never be shown as spent: the
// dollar it holds is a ceiling, and the real figure is usually cents.
func TestAHeldCapIsReportedAsHeldNeverAsSpent(t *testing.T) {
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	o := &orchestrator{}
	o.cfg.Bus, o.cfg.Project = events, "demo"
	run := &ticketRun{o: o, ticket: blackboard.Ticket{ID: "T-1", Title: "Add login"}}

	run.publishUsage(harness.Result{CostUSD: 1, ChargePending: true})
	run.publishUsage(harness.Result{CostUSD: 0.0546})

	got, err := events.Query(bus.Filter{Types: []string{bus.EventRunUsage}})
	must(t, err)
	if len(got) != 2 {
		t.Fatalf("got %d usage events, want 2", len(got))
	}
	// The log answers newest first, so tell the two apart by what they carry.
	held, priced := got[0], got[1]
	if held.Data["pending"] != true {
		held, priced = got[1], got[0]
	}
	if cost, _ := held.Data["cost_usd"].(float64); cost != 0 {
		t.Errorf("the held run counted $%.2f as cost, want 0", cost)
	}
	if usd, _ := held.Data["held_usd"].(float64); usd != 1 {
		t.Errorf("held run data = %v, want held_usd 1", held.Data)
	}
	if cost, _ := priced.Data["cost_usd"].(float64); cost != 0.0546 || priced.Data["pending"] != nil {
		t.Errorf("a priced run lost its cost: %v", priced.Data)
	}
}

func TestTheFeedSaysMoneyIsSetAsideNotSpent(t *testing.T) {
	ev := bus.Event{Type: bus.EventRunUsage, Ticket: "T-1", Data: map[string]any{"cost_usd": 0.0, "held_usd": 1.0, "pending": true}}
	line, ok := describeEvent(ev, func(string) string { return "Add login" })
	if !ok {
		t.Fatal("a held run should still get a line, so the person sees work happened")
	}
	if strings.Contains(line.Text, "spent") || !strings.Contains(line.Text, "set aside") || !strings.Contains(line.Text, "$1.00") {
		t.Errorf("text = %q, want it to say up to $1.00 is set aside, not spent", line.Text)
	}
	if line.CostUSD != 0 {
		t.Errorf("the line carries cost %v, want 0", line.CostUSD)
	}
}

func TestTheRealCostIsAnnouncedOnceItSettles(t *testing.T) {
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })

	publishSettledCost(events, pool.ParkedCharge{TicketID: "remy/g1-4-99", AccountID: "agentrun_1"}, 0.0546)

	got, err := events.Query(bus.Filter{Types: []string{bus.EventRunUsage}})
	must(t, err)
	if len(got) != 1 || got[0].Project != "remy" || got[0].Ticket != "g1-4-99" {
		t.Fatalf("events = %+v, want one for project remy, ticket g1-4-99", got)
	}
	if cost, _ := got[0].Data["cost_usd"].(float64); cost != 0.0546 {
		t.Errorf("cost = %v, want 0.0546", got[0].Data)
	}
	line, ok := describeEvent(got[0], func(string) string { return "Add login" })
	if !ok || !strings.Contains(line.Text, "$0.05 spent") {
		t.Errorf("feed line = %q, want the real cost shown as spent", line.Text)
	}
}

func TestTheReconcilerTellsWhoWantsToKnowWhatARunCost(t *testing.T) {
	r, _, _ := chargeFixture(t, func(_ context.Context, _, _, _ string) (harness.Charge, error) {
		return harness.Charge{Final: true, USD: 0.08}, nil
	})
	var told float64
	r.onSettled = func(_ pool.ParkedCharge, usd float64) { told = usd }
	r.settleAll(t.Context())
	if told != 0.08 {
		t.Errorf("told %v, want 0.08", told)
	}
}

func TestBackgroundMessagesGoToALogFileNotTheScreen(t *testing.T) {
	dir := t.TempDir()
	file, path, err := openRunLog(dir)
	must(t, err)
	file.WriteString("first\n")
	file.Close()

	file, _, err = openRunLog(dir) // a second start appends
	must(t, err)
	file.WriteString("second\n")
	file.Close()

	data, err := os.ReadFile(path)
	must(t, err)
	if string(data) != "first\nsecond\n" || filepath.Base(path) != "atrui.log" {
		t.Errorf("log %s = %q, want both lines appended", path, data)
	}
}

func TestABigLogIsMovedAsideAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, stateDirName), 0o755))
	path := filepath.Join(dir, stateDirName, runLogName)
	must(t, os.WriteFile(path, make([]byte, runLogMaxBytes+1), 0o600))

	file, _, err := openRunLog(dir)
	must(t, err)
	file.Close()

	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Errorf("the new log should start empty: %v %v", info, err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("the old log should be kept as atrui.log.1: %v", err)
	}

}

// vitest ends its output with a performance tip. The failure the feed shows
// has to be the failing test, not the tip.
func TestTheFailureLineIsTheFailedTestNotTheFooter(t *testing.T) {
	output := `
 ✓ apps/cli/src/a.test.ts (50 tests) 403ms
 FAIL  apps/cli/src/serve-link.test.ts > remy serve link > opens the page
AssertionError: expected [ …(8) ] to have a length of 1 but got 8

 Test Files  1 failed | 230 passed (232)
      Tests  1 failed | 3615 passed (3628)

    Isolate  232 workers spawned
             at least ~32.30s faster with isolate: false — reuses workers across files instead of one per file
`
	got := lastOutputLine(output)
	if !strings.Contains(got, "AssertionError") {
		t.Errorf("line = %q, want the assertion that failed, not the footer", got)
	}
	if strings.Contains(got, "isolate: false") {
		t.Errorf("line = %q, the footer tip must not be shown", got)
	}
}

func TestAnOutputWithNoFailureWordsShowsItsLastLine(t *testing.T) {
	if got := lastOutputLine("starting\nsh: 1: pnpm: not found\n"); got != ": sh: 1: pnpm: not found" {
		t.Errorf("line = %q", got)
	}
	if got := lastOutputLine(""); got != "" {
		t.Errorf("line = %q, want nothing for no output", got)
	}
}

func TestTheNearestFailedTestWins(t *testing.T) {
	got := lastOutputLine("FAIL  a.test.ts > first\nsomething\nFAIL  b.test.ts > second\nTests  2 failed\n")
	if !strings.Contains(got, "b.test.ts") {
		t.Errorf("line = %q, want the nearest failed test", got)
	}
}
