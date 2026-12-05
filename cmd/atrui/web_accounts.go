package main

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/web"
)

// tierRules explain, in plain words on the dashboard, which tickets use a tier.
var tierRules = map[pool.Tier]string{
	pool.TierVolume: "Normal tickets on their first try. The cheapest credits are used first.",
	pool.TierBrain:  "Complex and architecture tickets, orchestrator work, and any ticket on its second try.",
	pool.TierAstra:  "Kept for moonshot projects and for a ticket on its third try.",
}

// accountViews translates the pool's accounts into the dashboard's own types.
func accountViews(accounts []pool.Account) []web.AccountView {
	var views []web.AccountView
	for _, a := range accounts {
		var tiers []string
		for tier := range a.Tiers {
			tiers = append(tiers, string(tier))
		}
		sort.Strings(tiers)
		views = append(views, web.AccountView{
			ID: a.ID, Tiers: tiers, Priority: a.Priority, State: string(a.State),
			InFlight: a.InFlight, MaxConcurrent: a.MaxConcurrent,
			DailyBudgetUSD: a.DailyBudgetUSD, SpentTodayUSD: paidToday(a), HeldTodayUSD: a.HeldTodayUSD, RemainingTodayUSD: a.RemainingTodayUSD,
			TotalBudgetUSD: a.TotalBudgetUSD, SpentTotalUSD: a.SpentTotalUSD, RemainingTotalUSD: a.RemainingTotalUSD,
			BurnPerDayUSD: a.BurnPerDayUSD, DaysLeftAtBurn: a.DaysLeftAtBurn,
			CooldownUntil: a.CooldownUntil, CooldownReason: a.CooldownReason,
		})
	}
	return views
}

// budgetView adds every account's budget together. The overall burn rate is the
// sum of the accounts' burn rates, and days left follows from it.
func budgetView(accounts []pool.Account) web.BudgetView {
	var b web.BudgetView
	for _, a := range accounts {
		b.DailyBudgetUSD += a.DailyBudgetUSD
		b.SpentTodayUSD += paidToday(a)
		b.HeldTodayUSD += a.HeldTodayUSD
		b.RemainingTodayUSD += a.RemainingTodayUSD
		b.TotalBudgetUSD += a.TotalBudgetUSD
		b.SpentTotalUSD += a.SpentTotalUSD
		b.RemainingTotalUSD += a.RemainingTotalUSD
		b.BurnPerDayUSD += a.BurnPerDayUSD
	}
	if b.BurnPerDayUSD > 0 {
		b.DaysLeftAtBurn = b.RemainingTotalUSD / b.BurnPerDayUSD
	}
	return b
}

// routingViews draws each tier's waterfall: the accounts that serve it, in the
// order they are tried (lowest priority number first).
func routingViews(accounts []pool.Account) []web.RoutingView {
	var views []web.RoutingView
	for _, tier := range []pool.Tier{pool.TierVolume, pool.TierBrain, pool.TierAstra} {
		var steps []web.RoutingStep
		for _, a := range accounts {
			if tm, serves := a.Tiers[tier]; serves {
				steps = append(steps, web.RoutingStep{AccountID: a.ID, Model: tm.Model, Priority: a.Priority, State: string(a.State), InFlight: a.InFlight})
			}
		}
		if len(steps) == 0 {
			continue
		}
		slices.SortStableFunc(steps, func(x, y web.RoutingStep) int { return cmp.Compare(x.Priority, y.Priority) })
		views = append(views, web.RoutingView{Tier: string(tier), Rule: tierRules[tier], Steps: steps})
	}
	return views
}

func activeRouteViews(routes []pool.ActiveRoute) []web.ActiveRouteView {
	var views []web.ActiveRouteView
	for _, r := range routes {
		views = append(views, web.ActiveRouteView{TicketID: r.TicketID, AccountID: r.AccountID, Tier: string(r.Tier), Model: r.Model, Since: r.Since})
	}
	return views
}

// paidToday is what an account has really spent today: the ledger's booked
// figure without the money that is only set aside for runs not yet priced.
// It is rounded to a millionth of a dollar, the ledger's own unit, so that
// subtracting two figures never leaves floating-point dust.
func paidToday(a pool.Account) float64 {
	return math.Round(max(0, a.SpentTodayUSD-a.HeldTodayUSD)*1e6) / 1e6
}
