package pool

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// tierRoster has two identical accounts. Each may spend $0.04 a day on the
// first tier and $0.10 a day on the second, inside a $0.12 account budget.
// Prices make 1 token cost 1 micro-dollar on tier 1 and 5 on tier 2, so
// 20,000 tier-1 prompt tokens cost $0.02.
const tierRoster = `
accounts:
  - id: a_1
    provider_type: openai_compatible
    base_url: https://api.example.test/v1
    api_key_env: A1_KEY
    tiers:
      tier1_particle: { model: small, daily_budget_usd: 0.04, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:   { model: big,   daily_budget_usd: 0.10, prices: { input_per_mtok: 5, output_per_mtok: 10 } }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 0.12
    total_budget_usd: 10
  - id: a_2
    provider_type: openai_compatible
    base_url: https://api.example.test/v1
    api_key_env: A2_KEY
    tiers:
      tier1_particle: { model: small, daily_budget_usd: 0.04, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:   { model: big,   daily_budget_usd: 0.10, prices: { input_per_mtok: 5, output_per_mtok: 10 } }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 0.12
    total_budget_usd: 10
`

// spend pays for one request of the given prompt size and settles it in full.
func spend(t *testing.T, p *registry, account string, tier Tier, promptTokens int) {
	t.Helper()
	res, err := p.Reserve(account, "T", tier, promptTokens, 0)
	if err != nil {
		t.Fatalf("spend %d tokens on %s/%s: %v", promptTokens, account, tier, err)
	}
	if _, err := res.Settle(Usage{PromptTokens: promptTokens}); err != nil {
		t.Fatal(err)
	}
}

func TestTierCapStopsThatTierOnly(t *testing.T) {
	p := openTest(t, t.TempDir(), tierRoster, true, newClock())

	spend(t, p, "a_1", TierVolume, 20000) // $0.02
	spend(t, p, "a_1", TierVolume, 20000) // $0.04: the tier-1 cap
	_, err := p.Reserve("a_1", "T", TierVolume, 20000, 0)
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "tier" || !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("err = %v, want a tier budget error", err)
	}

	// The account still has $0.08 of its day and the second tier its own cap.
	spend(t, p, "a_1", TierBrain, 10000) // 10,000 x 5 = $0.05
	if got := p.ListAccounts()[0].SpentTodayUSD; got != 0.09 {
		t.Errorf("spent today = %v, want 0.09 (0.04 on tier 1 + 0.05 on tier 2)", got)
	}
}

func TestAccountCapStillHoldsAcrossTiers(t *testing.T) {
	p := openTest(t, t.TempDir(), tierRoster, true, newClock())

	spend(t, p, "a_1", TierVolume, 20000)               // $0.02
	spend(t, p, "a_1", TierVolume, 20000)               // $0.04
	spend(t, p, "a_1", TierBrain, 16000)                // $0.08, account at $0.12
	_, err := p.Reserve("a_1", "T", TierBrain, 2000, 0) // $0.01 more would pass tier 2's $0.10 but not the account's $0.12
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "daily" {
		t.Fatalf("err = %v, want the account's daily cap to refuse", err)
	}
}

func TestRouterSkipsAnAccountWhoseTierIsSpentButOnlyForThatTier(t *testing.T) {
	p := openTest(t, t.TempDir(), tierRoster, true, newClock())
	spend(t, p, "a_1", TierVolume, 20000)
	spend(t, p, "a_1", TierVolume, 20000)

	volume := mustAcquire(t, p, route("T-1", RoleDev, 0))
	if volume.Account.ID != "a_2" {
		t.Errorf("volume work went to %s, want a_2 (a_1 has spent its tier-1 cap)", volume.Account.ID)
	}
	brain := mustAcquire(t, p, route("T-2", RoleOrchestrator, 0))
	if brain.Account.ID != "a_1" {
		t.Errorf("brain work went to %s, want a_1 (its tier-2 money is untouched and a_2 is busy)", brain.Account.ID)
	}
}

func TestBudgetRefusalParksTheAccountOnlyForTheTierItHappenedOn(t *testing.T) {
	p := openTest(t, t.TempDir(), tierRoster, true, newClock())

	first := mustAcquire(t, p, route("T-1", RoleDev, 0))
	next, err := p.FailoverAccount(first.Account.ID, route("T-1", RoleDev, 0), time.Time{}, "tier budget")
	if err != nil || next.Account.ID == first.Account.ID {
		t.Fatalf("failover = %+v, %v; want the other account", next, err)
	}
	p.ReleaseAccount(next.Account.ID, "T-1")

	// The parked account still serves the other tier...
	brain := mustAcquire(t, p, route("T-2", RoleOrchestrator, 0))
	p.ReleaseAccount(brain.Account.ID, "T-2")
	again := mustAcquire(t, p, route("T-3", RoleOrchestrator, 0))
	p.ReleaseAccount(again.Account.ID, "T-3")
	seen := map[string]bool{brain.Account.ID: true, again.Account.ID: true}
	if !seen[first.Account.ID] {
		t.Errorf("brain work used %v, but %s should still take it", seen, first.Account.ID)
	}
	// ...and the account does not read as paused while one tier is still open.
	for _, a := range p.ListAccounts() {
		if a.ID == first.Account.ID && a.State == StateBudgetPaused {
			t.Errorf("%s shows as budget_paused although its other tier is open", a.ID)
		}
	}
}

func TestAccountsReportWhatIsLeftPerTierAndItResetsDaily(t *testing.T) {
	clock := newClock()
	p := openTest(t, t.TempDir(), tierRoster, true, clock)
	spend(t, p, "a_1", TierVolume, 30000) // $0.03

	left := p.ListAccounts()[0].TierRemainingTodayUSD
	// Tier 2's own cap is $0.10, but the account has only $0.09 of its $0.12 left.
	if left[TierVolume] != 0.01 || left[TierBrain] != 0.09 {
		t.Errorf("left per tier = %v, want tier 1 $0.01 and tier 2 $0.09", left)
	}

	spend(t, p, "a_1", TierBrain, 16000) // $0.08, account has $0.01 left
	if got := p.ListAccounts()[0].TierRemainingTodayUSD[TierBrain]; got != 0.01 {
		t.Errorf("tier 2 left = %v, want 0.01: a tier can never show more than the account has", got)
	}

	clock.advance(24 * time.Hour)
	left = p.ListAccounts()[0].TierRemainingTodayUSD
	if left[TierVolume] != 0.04 || left[TierBrain] != 0.10 {
		t.Errorf("after midnight left = %v, want the full tier caps", left)
	}
}

func TestRosterRefusesUnsafeTierBudgets(t *testing.T) {
	const head = "accounts:\n  - id: a\n    provider_type: openai_compatible\n    base_url: https://x.test/v1\n    api_key_env: A_KEY\n    daily_budget_usd: 1\n    total_budget_usd: 10\n    tiers:\n"
	prices := "prices: { input_per_mtok: 1, output_per_mtok: 2 }"
	cases := map[string]string{
		"above the account's daily budget": "      tier1_particle: { model: m, daily_budget_usd: 2, " + prices + " }\n",
		"negative":                         "      tier1_particle: { model: m, daily_budget_usd: -1, " + prices + " }\n",
	}
	for name, tier := range cases {
		if _, err := parseRoster([]byte(head + tier)); err == nil || !strings.Contains(err.Error(), "daily_budget_usd") {
			t.Errorf("%s: err = %v, want a complaint about daily_budget_usd", name, err)
		}
	}
	if _, err := parseRoster([]byte(head + "      tier1_particle: { model: m, " + prices + " }\n")); err != nil {
		t.Errorf("a tier without its own cap should be fine: %v", err)
	}
}
