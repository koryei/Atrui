package pool

import (
	"errors"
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

// The point of the whole ledger: however hard the agents spend, one day can
// never cost more than the daily caps allow. This spends as fast as it can, on
// every account and both tiers of the shipped roster, with every request using
// its full worst case, until the ledger refuses.
func TestShippedRosterCannotSpendMoreThanItsDailyCapsInOneDay(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// Big requests keep the test quick: the ledger applies the same arithmetic
	// to any size, and fewer, larger requests reach the ceiling sooner.
	const promptTokens, completionTokens = 100_000, 20_000
	spent := 0.0
	for _, account := range p.ListAccounts() {
		for tier := range account.Tiers {
			for requests := 0; ; requests++ {
				if requests > 20000 {
					t.Fatalf("%s/%s was never refused after %d requests", account.ID, tier, requests)
				}
				r, err := p.Reserve(account.ID, "burn", tier, promptTokens, completionTokens)
				if err != nil {
					var budget *BudgetError
					if !errors.As(err, &budget) {
						t.Fatalf("%s/%s: %v, want a budget refusal", account.ID, tier, err)
					}
					break
				}
				cost, err := r.Settle(Usage{PromptTokens: promptTokens, CompletionTokens: completionTokens})
				if err != nil {
					t.Fatal(err)
				}
				spent += cost
			}
		}
	}

	if spent > 28.35+1e-9 {
		t.Errorf("one day cost $%.4f, the caps allow $28.35", spent)
	}
	if spent < 20 {
		t.Errorf("only $%.2f was spent before refusals: the loop did not really test the ceiling", spent)
	}
	for _, a := range p.ListAccounts() {
		if a.SpentTodayUSD > a.DailyBudgetUSD+1e-9 {
			t.Errorf("%s spent $%.4f today, over its $%.2f cap", a.ID, a.SpentTodayUSD, a.DailyBudgetUSD)
		}
	}
}
