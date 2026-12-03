package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

func TestDashboardStatusShowsBudgetsRoutingAndActiveRoutes(t *testing.T) {
	p := loadTestAccounts(t)
	// Spend $0.02 on vibe_1 and start a ticket on it.
	reservation, err := p.Reserve("vibe_1", "T-0", pool.TierVolume, 20000, 0)
	must(t, err)
	_, err = reservation.Settle(pool.Usage{PromptTokens: 20000})
	must(t, err)
	_, err = p.AcquireAccount(pool.Route{TicketID: "T-1", Role: pool.RoleDev})
	must(t, err)

	dir := t.TempDir()
	tasks := filepath.Join(dir, "TASKS.jsonl")
	must(t, os.WriteFile(tasks, []byte(`{"id":"T-1","title":"x","role":"dev","status":"todo","file_scope":["a"]}`+"\n"), 0o644))
	board, err := blackboard.Open(tasks)
	must(t, err)
	app := &app{pool: p, board: board, env: sandbox.New(t.TempDir())}

	status, err := app.Status(context.Background())
	must(t, err)

	vibe := status.Accounts[0]
	if vibe.ID != "vibe_1" || vibe.SpentTodayUSD != 0.02 || vibe.RemainingTodayUSD != 0.03 || vibe.InFlight != 1 {
		t.Errorf("vibe_1 = %+v", vibe)
	}
	if status.Budget.DailyBudgetUSD != 0.25 || status.Budget.SpentTodayUSD != 0.02 {
		t.Errorf("budget = %+v", status.Budget)
	}
	if len(status.Routing) != 2 || status.Routing[0].Tier != "tier1_particle" || len(status.Routing[0].Steps) != 2 {
		t.Fatalf("routing = %+v", status.Routing)
	}
	// vibe_1 (priority 1) is tried before agentrun_1 (priority 2).
	if first := status.Routing[0].Steps[0]; first.AccountID != "vibe_1" || first.Priority != 1 {
		t.Errorf("first step = %+v", first)
	}
	// Only agentrun_1 serves the brain tier.
	if brain := status.Routing[1]; brain.Tier != "tier2_openai" || len(brain.Steps) != 1 || brain.Steps[0].AccountID != "agentrun_1" {
		t.Errorf("brain tier = %+v", brain)
	}
	if len(status.ActiveRoutes) != 1 || status.ActiveRoutes[0].TicketID != "T-1" || status.ActiveRoutes[0].AccountID != "vibe_1" {
		t.Errorf("active routes = %+v", status.ActiveRoutes)
	}
}
