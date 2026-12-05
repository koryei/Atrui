package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/profile"
	"github.com/koryei/atrui/internal/projects"
)

// runProjects answers "how many projects do we have and what are they for?".
// It reads only local files and the event log, so it costs nothing and works
// while the daemon is running or stopped.
func runProjects(args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("projects", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	reg, err := projects.Open("")
	if err != nil {
		return err
	}
	list, err := reg.List()
	if err != nil {
		return err
	}
	writeProjects(stdout, list, lastDayScorecard(time.Now()))
	return nil
}

// lastDayScorecard reads the event log, or returns an empty scorecard when
// nothing has been recorded yet.
func lastDayScorecard(now time.Time) kpi.Scorecard {
	path, err := bus.DefaultLogPath()
	if err != nil {
		return kpi.Scorecard{}
	}
	if _, err := os.Stat(path); err != nil {
		return kpi.Scorecard{}
	}
	events, err := bus.Open(path)
	if err != nil {
		return kpi.Scorecard{}
	}
	defer events.Close()
	recent, err := events.Query(bus.Filter{
		Types: []string{bus.EventTicketMerged, bus.EventRunUsage, bus.EventAttemptTimed},
		Since: now.Add(-kpi.Window), Limit: 10000,
	})
	if err != nil {
		return kpi.Scorecard{}
	}
	return kpi.Compute(recent, now)
}

// writeProjects prints one block per project: what it is for, what it is made
// of, how many goals it has had and what the last 24 hours cost.
func writeProjects(w io.Writer, list []projects.Project, sc kpi.Scorecard) {
	if len(list) == 0 {
		fmt.Fprintln(w, "No projects registered. Add one with: atrui project add <path> --daily-budget 20")
		return
	}
	noun := "projects"
	if len(list) == 1 {
		noun = "project"
	}
	fmt.Fprintf(w, "%d %s\n", len(list), noun)
	for _, p := range list {
		prof, ok := profile.Load(p.Path)
		if !ok {
			// Not saved yet (the daemon has not run here): derive it now.
			if derived, err := profile.Read(p.Path); err == nil {
				prof = derived
			}
		}
		fmt.Fprintf(w, "\n%s  (%s, %s)\n", p.Name, p.Mode, p.Path)
		fmt.Fprintf(w, "  Purpose: %s\n", prof.Summary())
		if len(prof.Stack) > 0 {
			fmt.Fprintf(w, "  Made with: %s\n", strings.Join(prof.Stack, ", "))
		}
		goals, _ := newGoalLog(p.Path).list()
		fmt.Fprintf(w, "  Goals: %d\n", len(goals))
		m := sc.MoneyByProject[p.Name]
		fmt.Fprintf(w, "  Last 24 h: $%.2f spent ($%.2f on commits, $%.2f wasted), $%.2f set aside\n",
			m.SpentUSD(), m.MergedUSD, m.WastedUSD, m.HeldUSD)
	}
	if sc.Commits > 0 {
		fmt.Fprintf(w, "\nAcross all projects: %d commits in 24 h, $%.3f per commit\n", sc.Commits, sc.CostPerCommitUSD)
	}
}
