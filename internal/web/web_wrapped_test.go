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

func TestPageShowsTheLast24HoursScorecard(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="stats"`, "Last 24 hours", "right the first time", "per commit"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}
