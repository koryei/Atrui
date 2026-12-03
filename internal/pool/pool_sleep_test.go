package pool

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// sleepRoster: all accounts together may spend $0.10 a day, and everything
// goes to sleep at 95% of that, $0.095. 1,000 tokens cost $0.001.
const sleepRoster = `
global_daily_budget_usd: 0.10
global_sleep_fraction: 0.95
accounts:
  - id: a_1
    provider_type: openai_compatible
    base_url: https://api.example.test/v1
    api_key_env: A1_KEY
    tier: tier1_particle
    model: small
    prices: { input_per_mtok: 1, output_per_mtok: 2 }
    max_concurrent: 2
    daily_budget_usd: 0.10
    total_budget_usd: 10
  - id: a_2
    provider_type: openai_compatible
    base_url: https://api.example.test/v1
    api_key_env: A2_KEY
    tier: tier1_particle
    model: small
    prices: { input_per_mtok: 1, output_per_mtok: 2 }
    max_concurrent: 2
    daily_budget_usd: 0.10
    total_budget_usd: 10
`

func wantScope(t *testing.T, err error, scope string) {
	t.Helper()
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != scope || !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("err = %v, want a %q budget error", err, scope)
	}
}

func TestEverythingSleepsOnceTheDayReachesTheSleepLine(t *testing.T) {
	clock := newClock()
	p := openTest(t, t.TempDir(), sleepRoster, true, clock)

	spend(t, p, "a_1", TierVolume, 90000) // $0.090: still under the $0.095 line
	spend(t, p, "a_2", TierVolume, 1000)  // $0.091: both accounts still work
	if _, err := p.AcquireAccount(route("T-1", RoleDev, 0)); err != nil {
		t.Fatalf("below the sleep line the router should still hand out accounts: %v", err)
	}
	p.ReleaseAccount("a_1", "T-1")
	p.ReleaseAccount("a_2", "T-1")

	spend(t, p, "a_2", TierVolume, 4000) // $0.095: exactly on the line

	// Every account now refuses, even for a request far below the hard cap.
	_, err := p.Reserve("a_1", "T-2", TierVolume, 1, 0)
	wantScope(t, err, "sleep")
	_, err = p.Reserve("a_2", "T-2", TierVolume, 1, 0)
	wantScope(t, err, "sleep")
	if _, err := p.AcquireAccount(route("T-3", RoleDev, 0)); !errors.Is(err, ErrNoAccountAvailable) {
		t.Errorf("acquire while asleep: err = %v, want ErrNoAccountAvailable", err)
	}
	for _, a := range p.ListAccounts() {
		if a.State != StateBudgetPaused {
			t.Errorf("%s is %s while asleep, want budget_paused", a.ID, a.State)
		}
	}

	// Midnight UTC wakes everything up with a fresh day.
	clock.advance(24 * time.Hour)
	if _, err := p.AcquireAccount(route("T-4", RoleDev, 0)); err != nil {
		t.Errorf("after midnight the accounts should work again: %v", err)
	}
	if _, err := p.Reserve("a_1", "T-4", TierVolume, 1000, 0); err != nil {
		t.Errorf("after midnight a request should pass: %v", err)
	}
}

func TestHardGlobalCapStillHoldsBelowTheSleepLine(t *testing.T) {
	p := openTest(t, t.TempDir(), sleepRoster, true, newClock())
	spend(t, p, "a_1", TierVolume, 90000) // $0.09

	// $0.09 is below the $0.095 line, but a $0.02 request could end the day at
	// $0.11, over the $0.10 cap, so it must be refused.
	_, err := p.Reserve("a_2", "T", TierVolume, 20000, 0)
	wantScope(t, err, "global")
}

func TestOneRequestMayCrossTheSleepLineButNeverTheHardCap(t *testing.T) {
	p := openTest(t, t.TempDir(), sleepRoster, true, newClock())
	spend(t, p, "a_1", TierVolume, 90000) // $0.09

	// $0.009 more passes the sleep line ($0.099 > $0.095) but not the cap.
	spend(t, p, "a_2", TierVolume, 9000)
	var all float64
	for _, a := range p.ListAccounts() {
		all += a.SpentTodayUSD
	}
	if all > 0.10 {
		t.Errorf("the day cost $%.3f, over the $0.10 hard cap", all)
	}
}

func TestRosterChecksTheSleepFraction(t *testing.T) {
	const account = "accounts:\n  - id: a\n    provider_type: openai_compatible\n    base_url: https://x.test/v1\n    api_key_env: A_KEY\n    tier: tier1_particle\n    model: m\n    prices: {input_per_mtok: 1, output_per_mtok: 2}\n    daily_budget_usd: 1\n    total_budget_usd: 10\n"
	cases := map[string]string{
		"above 1":                 "global_daily_budget_usd: 1\nglobal_sleep_fraction: 1.5\n",
		"negative":                "global_daily_budget_usd: 1\nglobal_sleep_fraction: -0.1\n",
		"without a global budget": "global_sleep_fraction: 0.95\n",
	}
	for name, head := range cases {
		if _, err := parseRoster([]byte(head + account)); err == nil || !strings.Contains(err.Error(), "global_sleep_fraction") {
			t.Errorf("%s: err = %v, want a complaint about global_sleep_fraction", name, err)
		}
	}
	if file, err := parseRoster([]byte("global_daily_budget_usd: 1\nglobal_sleep_fraction: 0.95\n" + account)); err != nil || file.GlobalSleepFraction != 0.95 {
		t.Errorf("valid roster: %+v, %v", file, err)
	}
}
