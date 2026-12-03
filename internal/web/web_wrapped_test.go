package web

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatusCarriesKPIsAndProjects(t *testing.T) {
	want := Status{
		Projects: []ProjectView{{Name: "demo", Mode: "standard", Done: 3, SpentTodayUSD: 1.2, DailyBudgetUSD: 20}},
		KPIs:     &KPIView{Commits: 4, CacheHitPct: 93.5, HasCacheData: true, SpendByProject: map[string]float64{"demo": 1.2}},
	}
	srv := startTestServer(t, fakeProvider{status: want})
	_, body := get(t, "http://"+srv.Addr()+"/api/status")

	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.KPIs == nil || got.KPIs.CacheHitPct != 93.5 || len(got.Projects) != 1 || got.Projects[0].Name != "demo" {
		t.Fatalf("got %+v", got)
	}
}

func TestPageShowsTheWrappedScorecard(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="wrapped"`, `id="kpis"`, `id="projects"`, "first_pass_pct", "cache_hit_pct", "cost_per_commit_usd", "no data yet"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// Every KPI field the page reads must exist in the JSON the server sends.
	body, _ := json.Marshal(Status{KPIs: &KPIView{}, Projects: []ProjectView{{}}})
	for _, field := range []string{"commits_per_hour", "first_pass_pct", "cache_hit_pct", "has_cache_data", "cost_per_commit_usd", "lines_added", "lines_removed", "in_progress", "blocked"} {
		if strings.Contains(page, "."+field) && !strings.Contains(string(body), `"`+field+`"`) {
			t.Errorf("page reads %q but the server never sends it", field)
		}
	}
}
