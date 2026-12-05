package pool

import (
	"errors"
	"fmt"
	"math"
	"testing"
)

// The shipped swarm/seats.yaml carries the money limits people rely on. These
// tests pin them, so an edit that weakens a cap or changes the routing shows
// up here instead of on a bill.
func TestShippedRosterKeepsTheAgreedAccountsAndCeilings(t *testing.T) {
	file, err := readRoster("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if file.GlobalDailyUSD != 60.00 || file.GlobalSleepFraction != 0.95 {
		t.Errorf("global cap = $%.2f sleeping at %.2f, want $60.00 sleeping at 0.95 ($57.00)", file.GlobalDailyUSD, file.GlobalSleepFraction)
	}

	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	accounts := map[string]Account{}
	slots := 0
	var daily, total, tier1, tier2, tier3 float64
	for _, a := range p.ListAccounts() {
		accounts[a.ID] = a
		slots += a.MaxConcurrent
		daily += a.DailyBudgetUSD
		total += a.TotalBudgetUSD
		tier1 += a.Tiers[TierVolume].DailyBudgetUSD
		tier2 += a.Tiers[TierBrain].DailyBudgetUSD
		tier3 += a.Tiers[TierAstra].DailyBudgetUSD
	}

	if len(accounts) != 10 {
		t.Fatalf("accounts = %d, want agentrun_1..10", len(accounts))
	}
	if _, stillThere := accounts["vibe_1"]; stillThere {
		t.Error("vibe_1 must be gone from the shipped roster")
	}
	if slots != 30 {
		t.Errorf("request slots = %d, want 30 (10 accounts x 3), enough for 24 workers", slots)
	}
	for name, got := range map[string]struct{ got, want float64 }{
		"daily caps":      {daily, 60.00},
		"tier1_particle":  {tier1, 10.00},
		"tier2_openai":    {tier2, 40.00},
		"tier3_astra":     {tier3, 10.00},
		"total (90 days)": {total, 6000.00},
	} {
		if math.Abs(got.got-got.want) > 1e-9 {
			t.Errorf("%s add up to $%.2f, want $%.2f", name, got.got, got.want)
		}
	}

	for n := 1; n <= 10; n++ {
		id := fmt.Sprintf("agentrun_%d", n)
		a, ok := accounts[id]
		if !ok {
			t.Fatalf("%s is missing", id)
		}
		if a.DailyBudgetUSD != 6.00 || a.TotalBudgetUSD != 600.00 || a.APIKeyEnv != fmt.Sprintf("AGENTRUN_KEY_%d", n) {
			t.Errorf("%s = $%.2f/day, $%.2f total, key %s; want $6/day, $600 total, AGENTRUN_KEY_%d", id, a.DailyBudgetUSD, a.TotalBudgetUSD, a.APIKeyEnv, n)
		}
		if a.ProviderType != ProviderAgentRun {
			t.Errorf("%s provider_type = %q, want %q", id, a.ProviderType, ProviderAgentRun)
		}
		// Particle takes normal first tries, Sol the harder and retried work,
		// Astra the moonshot and third-try work. Every account serves all three.
		want := map[Tier]TierModel{
			TierVolume: {Model: "particle/particle-1", DailyBudgetUSD: 1.00, RunCapUSD: 1.00,
				Prices: Prices{InputPerMTok: 0.25, CachedInputPerMTok: 0.03, OutputPerMTok: 0.50}},
			TierBrain: {Model: "openai/gpt-6.2-sol", DailyBudgetUSD: 4.00, RunCapUSD: 1.00,
				Prices: Prices{InputPerMTok: 2, CachedInputPerMTok: 0.10, OutputPerMTok: 10}},
			TierAstra: {Model: "openai/gpt-6.2-astra", DailyBudgetUSD: 1.00, RunCapUSD: 1.00,
				Prices: Prices{InputPerMTok: 8, CachedInputPerMTok: 0.40, OutputPerMTok: 40}},
		}
		for tier, w := range want {
			if got := a.Tiers[tier]; got != w {
				t.Errorf("%s %s = %+v, want %+v", id, tier, got, w)
			}
		}
	}
	if len(p.ListSeats()) != 20 {
		t.Errorf("seats = %d, want the 20 command-line seats kept", len(p.ListSeats()))
	}
}

// The point of the whole ledger: however hard the agents spend, one day can
// never cost more than the daily caps allow. This spends as fast as it can, on
// every account and all three tiers of the shipped roster, with every request using
// its full worst case, until the ledger refuses.
func TestShippedRosterCannotSpendMoreThanItsDailyCapsInOneDay(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	const promptTokens, completionTokens = 20_000, 4_000
	spentOn := map[Tier]float64{}
	spent, sawSleep := 0.0, false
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
					sawSleep = sawSleep || budget.Scope == "sleep"
					break
				}
				cost, err := r.Settle(Usage{PromptTokens: promptTokens, CompletionTokens: completionTokens})
				if err != nil {
					t.Fatal(err)
				}
				spent += cost
				spentOn[tier] += cost
			}
		}
	}

	if spent > 60.00+1e-9 {
		t.Errorf("one day cost $%.4f, the global cap is $60.00", spent)
	}
	if spent < 57.00 || !sawSleep {
		t.Errorf("one day cost $%.2f (sleep seen: %v): the loop should reach the $57.00 sleep line", spent, sawSleep)
	}
	if spentOn[TierVolume] > 10.00+1e-9 || spentOn[TierBrain] > 40.00+1e-9 || spentOn[TierAstra] > 10.00+1e-9 {
		t.Errorf("by tier: $%.2f on tier1_particle (cap $10), $%.2f on tier2_openai (cap $40), $%.2f on tier3_astra (cap $10)", spentOn[TierVolume], spentOn[TierBrain], spentOn[TierAstra])
	}
	for _, a := range p.ListAccounts() {
		if a.SpentTodayUSD > a.DailyBudgetUSD+1e-9 {
			t.Errorf("%s spent $%.4f today, over its $%.2f cap", a.ID, a.SpentTodayUSD, a.DailyBudgetUSD)
		}
	}
}
