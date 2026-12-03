package pool

import (
	"strings"
	"testing"
)

// accountsRoster has one cheap "volume" account and two accounts that serve
// both tiers. Prices are round numbers so test sums are easy to check:
// $1 per million input tokens is exactly 1 micro-dollar per token.
const accountsRoster = `
global_daily_budget_usd: 0
accounts:
  - id: vibe_1
    provider_type: openai_compatible
    base_url: "${VIBE_BASE_URL}"
    api_key_env: VIBE_API_KEY
    tier: tier1_particle
    model: cheap-model
    prices: { input_per_mtok: 1, cached_input_per_mtok: 0.1, output_per_mtok: 2 }
    priority: 1
    max_concurrent: 2
    daily_budget_usd: 0.05
    total_budget_usd: 1.00
  - id: agentrun_1
    provider_type: openai_compatible
    base_url: "https://api.example.test/v1"
    api_key_env: AGENTRUN_API_KEY_1
    tiers:
      tier1_particle: { model: volume-model, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:  { model: brain-model,  prices: { input_per_mtok: 5, cached_input_per_mtok: 1, output_per_mtok: 10 } }
    priority: 2
    max_concurrent: 1
    daily_budget_usd: 0.20
    total_budget_usd: 2.00
  - id: agentrun_2
    provider_type: openai_compatible
    base_url: "https://api.example.test/v1"
    api_key_env: AGENTRUN_API_KEY_2
    tiers:
      tier1_particle: { model: volume-model, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:  { model: brain-model,  prices: { input_per_mtok: 5, cached_input_per_mtok: 1, output_per_mtok: 10 } }
    priority: 2
    max_concurrent: 1
    daily_budget_usd: 0.20
    total_budget_usd: 2.00
`

func TestRosterReadsAccountsInBothForms(t *testing.T) {
	file, err := parseRoster([]byte(accountsRoster))
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Seats) != 0 || len(file.Accounts) != 3 {
		t.Fatalf("seats %d, accounts %d; want 0 and 3", len(file.Seats), len(file.Accounts))
	}

	vibe, agentrun := file.Accounts[0], file.Accounts[1]
	if vibe.Tiers[TierVolume].Model != "cheap-model" || len(vibe.Tiers) != 1 {
		t.Errorf("short form: %+v", vibe.Tiers)
	}
	if agentrun.Tiers[TierBrain].Model != "brain-model" || len(agentrun.Tiers) != 2 {
		t.Errorf("long form: %+v", agentrun.Tiers)
	}
	// An omitted cached price means "no discount", the safe over-estimate.
	if got := agentrun.Tiers[TierVolume].Prices.CachedInputPerMTok; got != 1 {
		t.Errorf("default cached price = %v, want the input price (1)", got)
	}
	if vibe.MaxConcurrent != 2 || vibe.DailyBudgetUSD != 0.05 {
		t.Errorf("vibe = %+v", vibe)
	}
}

func TestRosterMayMixSeatsAndAccounts(t *testing.T) {
	yaml := "seats:\n  - {id: dev-01, role: dev, provider: codex, home: /h}\n" + accountsRoster
	file, err := parseRoster([]byte(yaml))
	if err != nil || len(file.Seats) != 1 || len(file.Accounts) != 3 {
		t.Fatalf("err %v, seats %d, accounts %d", err, len(file.Seats), len(file.Accounts))
	}
}

func TestRosterRefusesAccountsThatCouldWeakenAnyCeiling(t *testing.T) {
	const prefix = "accounts:\n  - id: a\n    provider_type: openai_compatible\n    base_url: https://x.test/v1\n    api_key_env: A_KEY\n"
	const good = "    tier: tier1_particle\n    model: m\n    prices: {input_per_mtok: 1, output_per_mtok: 2}\n    daily_budget_usd: 1\n    total_budget_usd: 10\n"
	cases := map[string]string{
		"missing prices":         prefix + "    tier: tier1_particle\n    model: m\n    daily_budget_usd: 1\n    total_budget_usd: 10\n",
		"zero input price":       strings.Replace(prefix+good, "input_per_mtok: 1", "input_per_mtok: 0", 1),
		"zero output price":      strings.Replace(prefix+good, "output_per_mtok: 2", "output_per_mtok: 0", 1),
		"cached above input":     strings.Replace(prefix+good, "output_per_mtok: 2", "output_per_mtok: 2, cached_input_per_mtok: 3", 1),
		"no daily budget":        strings.Replace(prefix+good, "daily_budget_usd: 1", "daily_budget_usd: 0", 1),
		"no total budget":        strings.Replace(prefix+good, "total_budget_usd: 10", "total_budget_usd: 0", 1),
		"daily above total":      strings.Replace(prefix+good, "daily_budget_usd: 1", "daily_budget_usd: 11", 1),
		"negative concurrency":   prefix + good + "    max_concurrent: -1\n",
		"key itself in the file": strings.Replace(prefix+good, "A_KEY", "sk-live-123456", 1),
		"password in base_url":   strings.Replace(prefix+good, "https://x.test/v1", "https://user:secret@x.test/v1", 1),
		"base_url not http":      strings.Replace(prefix+good, "https://x.test/v1", "ftp://x.test", 1),
		"unknown tier":           strings.Replace(prefix+good, "tier1_particle", "tier9", 1),
		"unknown provider_type":  strings.Replace(prefix+good, "openai_compatible", "carrier_pigeon", 1),
		"unsafe model name":      strings.Replace(prefix+good, "model: m", "model: \"m; rm -rf\"", 1),
		"both forms at once":     prefix + good + "    tiers:\n      tier2_openai: {model: b, prices: {input_per_mtok: 1, output_per_mtok: 2}}\n",
		"typo in a field name":   prefix + good + "    dailly_budget_usd: 1\n",
		"duplicate account id":   prefix + good + "  - id: a\n    provider_type: openai_compatible\n    base_url: https://x.test/v1\n    api_key_env: B_KEY\n" + good,
		"negative global cap":    "global_daily_budget_usd: -1\n" + prefix + good,
	}
	for name, yaml := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseRoster([]byte(yaml)); err == nil {
				t.Error("expected an error, got nil")
			}
		})
	}
	if _, err := parseRoster([]byte(prefix + good)); err != nil {
		t.Fatalf("the base account used by these cases should be valid: %v", err)
	}
}

func TestAccountAndSeatNamesMustNotClash(t *testing.T) {
	yaml := "seats:\n  - {id: vibe_1, role: dev, provider: codex, home: /h}\n" + accountsRoster
	if _, err := parseRoster([]byte(yaml)); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("err = %v, want a duplicate id error", err)
	}
}
