package web

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStatusCarriesAccountBudgetsAndRouting(t *testing.T) {
	want := Status{
		Accounts: []AccountView{{
			ID: "vibe_1", Tiers: []string{"tier1_particle"}, State: "ready", InFlight: 1, MaxConcurrent: 3,
			DailyBudgetUSD: 4.8, SpentTodayUSD: 1.5, RemainingTodayUSD: 3.3,
			TotalBudgetUSD: 144, SpentTotalUSD: 10, RemainingTotalUSD: 134, BurnPerDayUSD: 2, DaysLeftAtBurn: 67,
		}},
		Budget:       BudgetView{RemainingTodayUSD: 3.3, RemainingTotalUSD: 134, BurnPerDayUSD: 2},
		Routing:      []RoutingView{{Tier: "tier1_particle", Rule: "dev", Steps: []RoutingStep{{AccountID: "vibe_1", Model: "m", Priority: 1, State: "ready"}}}},
		ActiveRoutes: []ActiveRouteView{{TicketID: "T-1", AccountID: "vibe_1", Tier: "tier1_particle", Model: "m", Since: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}},
	}
	srv := startTestServer(t, fakeProvider{status: want})

	_, body := get(t, "http://"+srv.Addr()+"/api/status")
	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("bad JSON %q: %v", body, err)
	}
	if len(got.Accounts) != 1 || got.Accounts[0].RemainingTodayUSD != 3.3 || got.Accounts[0].DaysLeftAtBurn != 67 {
		t.Errorf("accounts = %+v", got.Accounts)
	}
	if got.Budget.RemainingTotalUSD != 134 || len(got.Routing) != 1 || len(got.ActiveRoutes) != 1 {
		t.Errorf("budget %+v, routing %+v, routes %+v", got.Budget, got.Routing, got.ActiveRoutes)
	}
	// The field names are the contract with the page.
	for _, key := range []string{`"remaining_today_usd"`, `"burn_per_day_usd"`, `"routing"`, `"active_routes"`, `"budget"`} {
		if !strings.Contains(body, key) {
			t.Errorf("JSON is missing %s", key)
		}
	}
}

func TestPageHasTheBudgetAndRoutingSectionsAndOnlyReadsFieldsTheServerSends(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")

	for _, want := range []string{`id="accounts"`, `id="routing"`, `id="routes"`, `id="budget"`, "burn_per_day_usd", "remaining_today_usd", "days_left_at_burn", `id="api" hidden`} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// Every account field the page reads must exist in the status JSON.
	body, _ := json.Marshal(Status{Accounts: []AccountView{{}}, Routing: []RoutingView{{Steps: []RoutingStep{{}}}}, ActiveRoutes: []ActiveRouteView{{}}})
	for _, field := range []string{"spent_today_usd", "daily_budget_usd", "total_budget_usd", "remaining_total_usd", "max_concurrent", "in_flight", "since", "account_id", "model", "priority"} {
		if strings.Contains(page, "."+field) && !strings.Contains(string(body), `"`+field+`"`) {
			t.Errorf("page reads %q but the server never sends it", field)
		}
	}
	if strings.Contains(page, "innerHTML") {
		t.Error("page must not use innerHTML")
	}
}
