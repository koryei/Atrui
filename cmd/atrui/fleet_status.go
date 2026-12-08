package main

import (
	"context"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/profile"
	"github.com/koryei/atrui/internal/web"
)

// Status makes the swarm a web.StatusProvider: the first project's usual
// status, plus one line per project and the Wrapped scorecard.
func (sw *fleet) Status(ctx context.Context) (web.Status, error) {
	status, err := sw.primary.Status(ctx)
	if err != nil {
		return status, err
	}
	sw.workspaceStatus(&status)
	status.Projects = sw.projectViews()
	if sw.swarm != nil {
		status.Swarm = sw.swarm.SwarmWithHistory()
	}
	status.KPIs = sw.kpiView(time.Now())
	status.IPC = ipcView(sw.ipc)
	status.UpdateAvailable = updateAvailable()
	// A goal that could not start because the project's tests already fail is
	// offered as a choice, so nobody has to edit a file by hand to get going.
	if offer := sw.recoveries.newest(); offer != nil {
		view := offer.view()
		status.Recovery = &view
	}
	return status, nil
}

func (sw *fleet) projectViews() []web.ProjectView {
	var views []web.ProjectView
	for _, r := range sw.runs {
		v := web.ProjectView{Name: r.name, Path: r.dir, Mode: "standard", DailyBudgetUSD: 0}
		if r.orch.cfg.Moonshot {
			v.Mode = "moonshot"
		}
		v.DailyBudgetUSD = r.orch.dailyTarget()
		// The saved copy is used: the status is asked for every two seconds.
		prof, _ := profile.Load(r.orch.repo)
		v.Purpose, v.Stack = prof.Summary(), strings.Join(prof.Stack, ", ")
		for _, t := range r.orch.ticketList() {
			switch t.Status {
			case blackboard.StatusTodo:
				v.Todo++
			case blackboard.StatusInProgress:
				v.InProgress++
			case blackboard.StatusDone:
				v.Done++
			case blackboard.StatusBlocked:
				v.Blocked++
			}
		}
		views = append(views, v)
	}
	return views
}

// scorecard reads the last day of events and computes the Wrapped figures.
func (sw *fleet) scorecard(now time.Time) (kpi.Scorecard, error) {
	events, err := sw.bus.Query(bus.Filter{
		Types: []string{bus.EventTicketMerged, bus.EventRunUsage, bus.EventAttemptTimed},
		Since: now.Add(-kpi.Window), Limit: 10000,
	})
	if err != nil {
		return kpi.Scorecard{}, err
	}
	return kpi.Compute(events, now), nil
}

func (sw *fleet) kpiView(now time.Time) *web.KPIView {
	sc, err := sw.scorecard(now)
	if err != nil {
		return nil
	}
	return &web.KPIView{
		Commits: sc.Commits, CommitsPerHour: sc.CommitsPerHour, FirstPassPct: sc.FirstPassPct,
		CacheHitPct: sc.CacheHitPct, HasCacheData: sc.HasCacheData, CostPerCommitUSD: sc.CostPerCommitUSD,
		LinesAdded: sc.LinesAdded, LinesRemoved: sc.LinesRemoved, SpendByProject: sc.SpendByProject,
		MergedUSD: sc.Money.MergedUSD, WastedUSD: sc.Money.WastedUSD, HeldUSD: sc.Money.HeldUSD,
		WastePct: sc.Money.WastePct(), StageSeconds: sc.StageSeconds,
		Hours: hourViews(sc.Hours),
	}
}

// hourViews copies the scorecard's hours into the shape the dashboard reads.
func hourViews(hours []kpi.Hour) []web.HourView {
	out := make([]web.HourView, len(hours))
	for i, h := range hours {
		out[i] = web.HourView{Start: h.Start, Commits: h.Commits, Failed: h.Failed, SpentUSD: h.SpentUSD}
	}
	return out
}
