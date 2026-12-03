package pool

import (
	"strings"
	"testing"
)

// capRoster is a valid agentrun account with a $0.50 day, a $0.30 day on tier 1
// and a run cap on each tier. The cases below change one thing at a time.
const capRoster = `
accounts:
  - id: ar_1
    provider_type: agentrun
    base_url: https://api.example.test/v2
    api_key_env: AR1_KEY
    tiers:
      tier1_particle: { model: particle/particle-1, daily_budget_usd: 0.30, run_cap_usd: 0.10, prices: { input_per_mtok: 0.25, output_per_mtok: 1 } }
      tier2_openai:   { model: openai/gpt-6.2-sol, run_cap_usd: 0.40, prices: { input_per_mtok: 2, output_per_mtok: 10 } }
    daily_budget_usd: 0.50
    total_budget_usd: 5
`

func TestRunCapIsReadFromTheRoster(t *testing.T) {
	file, err := parseRoster([]byte(capRoster))
	if err != nil {
		t.Fatal(err)
	}
	account := file.Accounts[0]
	if got := account.Tiers[TierVolume].RunCapUSD; got != 0.10 {
		t.Errorf("tier 1 run cap = %v, want 0.10", got)
	}
	if got := account.Tiers[TierBrain].RunCapUSD; got != 0.40 {
		t.Errorf("tier 2 run cap = %v, want 0.40", got)
	}
}

func TestARunCapIsOptional(t *testing.T) {
	yaml := strings.NewReplacer("run_cap_usd: 0.10, ", "", "run_cap_usd: 0.40, ", "").Replace(capRoster)
	file, err := parseRoster([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	account := file.Accounts[0]
	if account.Tiers[TierVolume].RunCapUSD != 0 {
		t.Errorf("run cap = %v, want 0 (not set)", account.Tiers[TierVolume].RunCapUSD)
	}
}

func TestRosterRefusesARunCapThatCouldNeverBeGranted(t *testing.T) {
	cases := map[string]string{
		"above the tier's day":     strings.Replace(capRoster, "run_cap_usd: 0.10", "run_cap_usd: 0.31", 1),
		"above the account's day":  strings.Replace(capRoster, "run_cap_usd: 0.40", "run_cap_usd: 0.51", 1),
		"negative":                 strings.Replace(capRoster, "run_cap_usd: 0.10", "run_cap_usd: -0.10", 1),
		"not a number":             strings.Replace(capRoster, "run_cap_usd: 0.10", "run_cap_usd: .nan", 1),
		"typo in the field's name": strings.Replace(capRoster, "run_cap_usd: 0.10", "run_cap: 0.10", 1),
	}
	for name, yaml := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseRoster([]byte(yaml)); err == nil {
				t.Error("expected an error, got nil")
			}
		})
	}
}
