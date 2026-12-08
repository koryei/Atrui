package kpi

import (
	"time"

	"github.com/koryei/atrui/internal/bus"
)

func compute(events []bus.Event, now time.Time) Scorecard {
	sc := Scorecard{SpendByProject: map[string]float64{}, MoneyByProject: map[string]Money{}, StageSeconds: map[string]float64{}}
	var firstPass, promptTokens, cachedTokens int
	earliest := now

	for _, ev := range events {
		if ev.At.Before(now.Add(-Window)) || ev.At.After(now) {
			continue
		}
		if ev.At.Before(earliest) {
			earliest = ev.At
		}
		switch ev.Type {
		case bus.EventTicketMerged:
			sc.Commits++
			if ok, _ := ev.Data["first_pass"].(bool); ok {
				firstPass++
			}
			sc.LinesAdded += int(number(ev.Data["added"]))
			sc.LinesRemoved += int(number(ev.Data["removed"]))
		case bus.EventRunUsage:
			cost := number(ev.Data["cost_usd"])
			sc.TotalSpendUSD += cost
			sc.SpendByProject[ev.Project] += cost
			promptTokens += int(number(ev.Data["prompt_tokens"]))
			cachedTokens += int(number(ev.Data["cached_tokens"]))
		}
	}

	window := make([]bus.Event, 0, len(events))
	for _, ev := range events {
		if !ev.At.Before(now.Add(-Window)) && !ev.At.After(now) {
			window = append(window, ev)
		}
	}
	sc.Hours = hourly(window, now)
	sc.Money, sc.MoneyByProject = splitMoney(window)
	sc.StageSeconds, sc.TimedAttempts = averageStages(window, now.Add(-Window), now)

	if sc.Commits > 0 {
		sc.FirstPassPct = 100 * float64(firstPass) / float64(sc.Commits)
		sc.CostPerCommitUSD = sc.TotalSpendUSD / float64(sc.Commits)
		hours := min(max(now.Sub(earliest).Hours(), 1), Window.Hours())
		sc.CommitsPerHour = float64(sc.Commits) / hours
	}
	if promptTokens > 0 {
		sc.HasCacheData = true
		sc.CacheHitPct = 100 * float64(cachedTokens) / float64(promptTokens)
	}
	return sc
}

// number reads a value that may be any kind of number: events held in memory
// carry ints and floats, events read back from the log carry float64.
func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

// hourly splits the window into hours ending with the one now running, and
// counts the merges, failed attempts and settled spending in each. Hours are
// whole clock hours, so a chart's columns line up with the times people see.
func hourly(window []bus.Event, now time.Time) []Hour {
	n := int(Window / time.Hour)
	last := now.Truncate(time.Hour)
	hours := make([]Hour, n)
	for i := range hours {
		hours[i].Start = last.Add(-time.Duration(n-1-i) * time.Hour)
	}
	for _, ev := range window {
		i := n - 1 - int(last.Sub(ev.At.Truncate(time.Hour))/time.Hour)
		if i < 0 || i >= n {
			continue
		}
		switch ev.Type {
		case bus.EventTicketMerged:
			hours[i].Commits++
		case bus.EventTicketFailed:
			hours[i].Failed++
		case bus.EventRunUsage:
			hours[i].SpentUSD += number(ev.Data["cost_usd"])
		}
	}
	return hours
}
