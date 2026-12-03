package pool

import (
	"math"
	"testing"
)

// The shipped swarm/seats.yaml carries the money limits people rely on. These
// tests pin them, so an edit that weakens a cap or changes the routing shows
// up here instead of on a bill.
func TestShippedRosterKeepsTheAgreedAccountsAndCeilings(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	accounts := map[string]Account{}
	slots, dailyTotal := 0, 0.0
	for _, a := range p.ListAccounts() {
		accounts[a.ID] = a
		slots += a.MaxConcurrent
		dailyTotal += a.DailyBudgetUSD
	}
	if len(accounts) != 4 {
		t.Fatalf("accounts = %d, want vibe_1 and agentrun_1..3", len(accounts))
	}
	if slots != 12 {
		t.Errorf("request slots = %d, want 12", slots)
	}
	if math.Abs(dailyTotal-28.35) > 1e-9 {
		t.Errorf("daily caps add up to $%.2f, want $28.35 (4.80 + 3 x 7.85)", dailyTotal)
	}

	vibe := accounts["vibe_1"]
	if vibe.DailyBudgetUSD != 4.80 || vibe.TotalBudgetUSD != 144.00 || vibe.Priority != 1 {
		t.Errorf("vibe_1 = %+v, want $4.80/day, $144 in all, first in line", vibe)
	}
	if _, serves := vibe.Tiers[TierBrain]; serves || len(vibe.Tiers) != 1 {
		t.Errorf("vibe_1 serves %v, want the volume tier only", vibe.Tiers)
	}

	for _, id := range []string{"agentrun_1", "agentrun_2", "agentrun_3"} {
		a := accounts[id]
		if a.DailyBudgetUSD != 7.85 || a.TotalBudgetUSD != 706.50 || a.Priority <= vibe.Priority {
			t.Errorf("%s = %+v, want $7.85/day, $706.50 in all, after vibe_1", id, a)
		}
		_, volume := a.Tiers[TierVolume]
		_, brain := a.Tiers[TierBrain]
		if !volume || !brain {
			t.Errorf("%s serves %v, want both tiers", id, a.Tiers)
		}
	}
	if p.ListSeats() == nil || len(p.ListSeats()) != 20 {
		t.Errorf("seats = %d, want the 20 command-line seats kept", len(p.ListSeats()))
	}
}
