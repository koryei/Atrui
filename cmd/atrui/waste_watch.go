package main

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/notify"
)

const (
	// wasteAlertPct is the share of the last day's spending that must have
	// bought nothing before a person is told.
	wasteAlertPct = 30.0
	// wasteMinSpendUSD keeps a handful of cents from raising an alarm: one
	// failed run out of two is 50% waste and not worth anyone's attention.
	wasteMinSpendUSD = 0.50
)

// wasteWatch tells a person, at most once a day, when too much of the money
// being spent buys work that never merges.
type wasteWatch struct {
	mu       sync.Mutex
	lastDate string // the UTC day an alert was last sent
}

// shouldAlert says whether an alert is due now, and records that it was sent.
func (w *wasteWatch) shouldAlert(m kpi.Money, now time.Time) bool {
	if m.SpentUSD() < wasteMinSpendUSD || m.WastePct() <= wasteAlertPct {
		return false
	}
	day := now.UTC().Format("2006-01-02")
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lastDate == day {
		return false
	}
	w.lastDate = day
	return true
}

// checkWaste looks at the last day's money for this project and sends the
// alert when it is due. It is called after every attempt, so it only reads.
func (o *orchestrator) checkWaste(now time.Time) {
	if o.cfg.Bus == nil {
		return
	}
	events, err := o.cfg.Bus.Query(bus.Filter{
		Types:   []string{bus.EventTicketMerged, bus.EventRunUsage, bus.EventTicketFailed},
		Project: o.cfg.Project, Since: now.Add(-kpi.Window), Limit: 10000,
	})
	if err != nil {
		return
	}
	money := kpi.Compute(events, now).Money
	if !o.waste.shouldAlert(money, now) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
	defer cancel()
	message := fmt.Sprintf("In the last 24 hours $%.2f of the $%.2f spent on %s (%.0f%%) went on work that did not merge.%s Check the failed tasks, or run `atrui status` for the figures.",
		money.WastedUSD, money.SpentUSD(), projectLabel(o.cfg.Project), money.WastePct(), topFailureCause(events))
	if _, err := o.notifier.AlertHuman(ctx, notify.Alert{Kind: notify.KindWaste, Message: message}); err != nil {
		o.logf("could not send the wasted-money alert: %v", err)
	}
}

func projectLabel(name string) string {
	if name == "" {
		return "this project"
	}
	return name
}

// topFailureCause names the most common reason tasks failed in the events, in
// words, or "" when none says.
func topFailureCause(events []bus.Event) string {
	counts := map[string]int{}
	for _, ev := range events {
		if ev.Type != bus.EventTicketFailed {
			continue
		}
		if kind, _ := ev.Data["kind"].(string); kind != "" {
			counts[kind]++
		}
	}
	type pair struct {
		kind string
		n    int
	}
	var ranked []pair
	for k, n := range counts {
		ranked = append(ranked, pair{k, n})
	}
	sort.Slice(ranked, func(i, j int) bool {
		return ranked[i].n > ranked[j].n || (ranked[i].n == ranked[j].n && ranked[i].kind < ranked[j].kind)
	})
	if len(ranked) == 0 {
		return ""
	}
	return fmt.Sprintf(" The most common cause was %s (%d times).", describeKind(ranked[0].kind), ranked[0].n)
}

// describeKind says a failure kind in plain words.
func describeKind(kind string) string {
	switch kind {
	case "impossible_task":
		return "a task the agent said it could not do"
	case "test_repeat":
		return "the same test failing again"
	case "env_error":
		return "a computer that cannot run the tests"
	case "over_cap":
		return "a task using up its money allowance"
	case "transient":
		return "a temporary glitch"
	}
	return "an ordinary failed attempt"
}
