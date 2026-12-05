package kpi

import (
	"slices"
	"time"

	"github.com/koryei/atrui/internal/bus"
)

// run is one paid agent run of a ticket, as the event log remembers it.
type run struct {
	// attempt is which try of the ticket this run belongs to; 0 means the log
	// does not say (a charge that settled long after, or an old event).
	attempt int
	cost    float64 // what it really cost, once known
	held    float64 // what is set aside while the real cost is unknown
}

// ticketMoney follows one ticket's runs through the log.
type ticketMoney struct {
	project string
	runs    []*run
	waiting []*run // runs whose cost is still held, oldest first
	merged  int    // the attempt that ended in a commit; 0 when none did
}

// splitMoney reads usage and merge events (oldest first) and says, for each
// project, how much money produced a commit, how much did not and how much is
// still only set aside.
//
// A run's cost arrives in one of two ways: at once, or later as a "settled"
// event after a held placeholder. The later one belongs to the oldest held
// run of the same ticket, because charges settle in the order runs finished.
func splitMoney(events []bus.Event) (Money, map[string]Money) {
	tickets := map[string]*ticketMoney{}
	get := func(ev bus.Event) *ticketMoney {
		key := ev.Project + "/" + ev.Ticket
		if tickets[key] == nil {
			tickets[key] = &ticketMoney{project: ev.Project}
		}
		return tickets[key]
	}

	ordered := slices.Clone(events)
	slices.SortStableFunc(ordered, func(a, b bus.Event) int { return a.At.Compare(b.At) })
	for _, ev := range ordered {
		switch ev.Type {
		case bus.EventRunUsage:
			recordUsage(get(ev), ev)
		case bus.EventTicketMerged:
			t := get(ev)
			t.merged = int(number(ev.Data["attempt"]))
			if t.merged == 0 && len(t.runs) > 0 {
				t.merged = t.runs[len(t.runs)-1].attempt
			}
			if t.merged == 0 {
				t.merged = len(t.runs)
			}
		}
	}

	total, byProject := Money{}, map[string]Money{}
	for _, t := range tickets {
		m := byProject[t.project]
		for _, r := range t.runs {
			m.HeldUSD += r.held
			switch {
			case r.cost == 0:
			case t.merged > 0 && (r.attempt == t.merged || r.attempt == 0):
				m.MergedUSD += r.cost
			default:
				m.WastedUSD += r.cost
			}
		}
		byProject[t.project] = m
	}
	for _, m := range byProject {
		total.MergedUSD += m.MergedUSD
		total.WastedUSD += m.WastedUSD
		total.HeldUSD += m.HeldUSD
	}
	return total, byProject
}

func recordUsage(t *ticketMoney, ev bus.Event) {
	if settled, _ := ev.Data["settled"].(bool); settled {
		cost := number(ev.Data["cost_usd"])
		if len(t.waiting) > 0 {
			r := t.waiting[0]
			t.waiting = t.waiting[1:]
			r.cost, r.held = cost, 0
			return
		}
		t.runs = append(t.runs, &run{cost: cost})
		return
	}
	r := &run{attempt: int(number(ev.Data["attempt"])), cost: number(ev.Data["cost_usd"])}
	if r.attempt == 0 {
		r.attempt = len(t.runs) + 1
	}
	if pending, _ := ev.Data["pending"].(bool); pending {
		r.held = number(ev.Data["held_usd"])
		t.waiting = append(t.waiting, r)
	}
	t.runs = append(t.runs, r)
}

// averageStages returns the mean seconds per stage over every attempt that
// reported a time, and how many attempts that was.
func averageStages(events []bus.Event, from, to time.Time) (map[string]float64, int) {
	keys := map[string]string{
		StageWorkspace: "workspace_ms", StageAgent: "agent_ms",
		StageGate: "gate_ms", StageTotal: "total_ms",
	}
	sums, counts := map[string]float64{}, map[string]int{}
	attempts := 0
	for _, ev := range events {
		if ev.Type != bus.EventAttemptTimed || ev.At.Before(from) || ev.At.After(to) {
			continue
		}
		attempts++
		for stage, key := range keys {
			// A stage the attempt never reached is absent or zero: leave it
			// out of the average rather than pulling it down.
			if ms := number(ev.Data[key]); ms > 0 {
				sums[stage] += ms / 1000
				counts[stage]++
			}
		}
	}
	averages := map[string]float64{}
	for stage, sum := range sums {
		averages[stage] = sum / float64(counts[stage])
	}
	return averages, attempts
}

func ticketCost(events []bus.Event, project, ticket string) (settled float64, held int) {
	var mine []bus.Event
	for _, ev := range events {
		if ev.Project == project && ev.Ticket == ticket {
			mine = append(mine, ev)
		}
	}
	total, _ := splitMoney(mine)
	pending := 0
	for _, ev := range mine {
		if ev.Type != bus.EventRunUsage {
			continue
		}
		if p, _ := ev.Data["pending"].(bool); p {
			pending++
		}
		if s, _ := ev.Data["settled"].(bool); s {
			pending--
		}
	}
	return total.SpentUSD(), max(0, pending)
}

func typicalRunCost(events []bus.Event) float64 {
	var costs []float64
	for _, ev := range events {
		if ev.Type != bus.EventRunUsage {
			continue
		}
		if p, _ := ev.Data["pending"].(bool); p {
			continue
		}
		if cost := number(ev.Data["cost_usd"]); cost > 0 {
			costs = append(costs, cost)
		}
	}
	if len(costs) == 0 {
		return DefaultRunCostUSD
	}
	slices.Sort(costs)
	return costs[len(costs)/2]
}
