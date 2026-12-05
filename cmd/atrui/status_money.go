package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
)

// printMoneySummary adds the last day's spending and timing to `atrui status`,
// read from the event log. It prints nothing when there is no log yet, so a
// fresh install shows the same output as before.
func printMoneySummary(w io.Writer, now time.Time) {
	path, err := bus.DefaultLogPath()
	if err != nil {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	events, err := bus.Open(path)
	if err != nil {
		return
	}
	defer events.Close()
	recent, err := events.Query(bus.Filter{
		Types: []string{bus.EventTicketMerged, bus.EventRunUsage, bus.EventAttemptTimed},
		Since: now.Add(-kpi.Window), Limit: 10000,
	})
	if err != nil {
		return
	}
	writeMoneySummary(w, kpi.Compute(recent, now))
}

// writeMoneySummary prints the figures in plain words. Money that is only set
// aside is shown apart from money spent, because the two differ by a lot.
func writeMoneySummary(w io.Writer, sc kpi.Scorecard) {
	m := sc.Money
	if m.SpentUSD() == 0 && m.HeldUSD == 0 && sc.TimedAttempts == 0 {
		return
	}
	fmt.Fprintf(w, "Money:   last 24 h: $%.2f spent ($%.2f on commits, $%.2f on work that did not merge, %.0f%%), $%.2f set aside\n",
		m.SpentUSD(), m.MergedUSD, m.WastedUSD, m.WastePct(), m.HeldUSD)
	if sc.Commits > 0 {
		fmt.Fprintf(w, "         %d commits, $%.3f per commit\n", sc.Commits, sc.CostPerCommitUSD)
	}
	if sc.TimedAttempts > 0 {
		fmt.Fprintf(w, "Time:    %d attempts, %s each on average (workspace %s, agent %s, tests and merge %s)\n",
			sc.TimedAttempts, seconds(sc.StageSeconds[kpi.StageTotal]), seconds(sc.StageSeconds[kpi.StageWorkspace]),
			seconds(sc.StageSeconds[kpi.StageAgent]), seconds(sc.StageSeconds[kpi.StageGate]))
	}
	names := make([]string, 0, len(sc.MoneyByProject))
	for name := range sc.MoneyByProject {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		pm := sc.MoneyByProject[name]
		if name != "" && len(names) > 1 {
			fmt.Fprintf(w, "         %s: $%.2f spent, $%.2f of it wasted\n", name, pm.SpentUSD(), pm.WastedUSD)
		}
	}
}

// seconds writes a duration given in seconds as short words ("42 s", "3.5 min").
func seconds(s float64) string {
	if s >= 120 {
		return fmt.Sprintf("%.1f min", s/60)
	}
	return fmt.Sprintf("%.0f s", s)
}
