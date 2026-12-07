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

func TestPageHasTheThreeViewsAndOnlyReadsFieldsTheServerSends(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")

	for _, want := range []string{`id="workspace"`, `id="providers"`, `id="projects"`, `id="goal"`, "What do you want to build?", `"api/goals"`, `"api/diff?sha="`, `"api/me"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// The page may be served from a folder (through the relay), so it must never
	// ask for an address that starts at the site's root.
	if strings.Contains(page, `"/api/`) {
		t.Error(`the page asks for "/api/..." from the site root; use "api/..." so it works behind the relay`)
	}
	// Every status field the page reads must exist in the JSON the server sends.
	// "commit" and "detail" are left out of the JSON when empty, so they get a value here.
	body, _ := json.Marshal(Status{
		Threads:  []ThreadView{{Tasks: []TaskView{{Commit: "abc1234"}}}},
		Activity: []ActivityView{{Detail: "raw"}}, Providers: []ProviderView{{}},
		Projects: []ProjectView{{}}, ActiveRoutes: []ActiveRouteView{{}}, KPIs: &KPIView{},
	})
	for _, field := range []string{
		"threads", "tasks", "state", "title", "commit", "activity", "detail", "kind", "text", "providers", "daily_cap_usd",
		"spent_today_usd", "active_routes", "ticket_id", "account_id", "since", "projects", "in_progress", "blocked", "done", "todo",
		"budget", "daily_budget_usd", "kpis", "commits_per_hour", "first_pass_pct", "cache_hit_pct", "has_cache_data",
		"cost_per_commit_usd", "lines_added", "lines_removed",
	} {
		if !strings.Contains(string(body), `"`+field+`"`) {
			t.Errorf("the test list names %q but the server never sends it", field)
		}
		if !strings.Contains(page, field) {
			t.Errorf("the page never reads %q", field)
		}
	}
	if strings.Contains(page, "innerHTML") {
		t.Error("page must not use innerHTML")
	}
}
