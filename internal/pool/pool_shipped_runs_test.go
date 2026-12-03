package pool

import (
	"errors"
	"testing"
)

// The same promise as in pool_shipped_test.go, for AgentRun runs. A run is paid
// for as a whole: its spending cap is set aside first, and what the run really
// cost replaces it. The worst case is a run that spends its whole cap every
// time, so that is what this does, on every account and both tiers, with each
// tier's own run cap, until the ledger refuses.
func TestShippedRosterCannotSpendMoreThanItsDailyCapsInOneDayOnRuns(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	const smallestRun = 0.02 // the least a run is worth starting with
	spentOn := map[Tier]float64{}
	spent, sawSleep := 0.0, false
	for _, account := range p.ListAccounts() {
		for tier, model := range account.Tiers {
			for runs := 0; ; runs++ {
				if runs > 20000 {
					t.Fatalf("%s/%s was never refused after %d runs", account.ID, tier, runs)
				}
				r, err := p.ReserveRun(account.ID, "burn", tier, model.RunCapUSD, smallestRun)
				if err != nil {
					var budget *BudgetError
					if !errors.As(err, &budget) {
						t.Fatalf("%s/%s: %v, want a budget refusal", account.ID, tier, err)
					}
					sawSleep = sawSleep || budget.Scope == "sleep"
					break
				}
				// The run spends everything it was given: the worst case.
				cost, err := r.SettleUSD(r.MaxCostUSD(), Usage{})
				if err != nil {
					t.Fatal(err)
				}
				spent += cost
				spentOn[tier] += cost
			}
		}
	}

	if spent > 57.00+1e-9 {
		t.Errorf("one day cost $%.4f, past the $57.00 sleep line (the hard cap is $60.00)", spent)
	}
	if spent < 56.00 || !sawSleep {
		t.Errorf("one day cost $%.2f (sleep seen: %v): the loop should reach the $57.00 sleep line", spent, sawSleep)
	}
	if spentOn[TierVolume] > 10.00+1e-9 || spentOn[TierBrain] > 50.00+1e-9 {
		t.Errorf("by tier: $%.2f on tier1_particle (cap $10), $%.2f on tier2_openai (cap $50)", spentOn[TierVolume], spentOn[TierBrain])
	}
	for _, a := range p.ListAccounts() {
		if a.SpentTodayUSD > a.DailyBudgetUSD+1e-9 {
			t.Errorf("%s spent $%.4f today, over its $%.2f cap", a.ID, a.SpentTodayUSD, a.DailyBudgetUSD)
		}
	}
}
