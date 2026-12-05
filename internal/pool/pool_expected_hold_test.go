package pool

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A tier with a $3 day and $1 holds fits three runs at once if every hold counts
// in full. With holds counted at their expected cost, many more fit.
const holdRoster = `
accounts:
  - id: ar_1
    provider_type: agentrun
    base_url: https://api.example.test/v2
    api_key_env: AR1_KEY
    tiers:
      tier1_particle: { model: particle/particle-1, daily_budget_usd: 3, prices: { input_per_mtok: 0.25, output_per_mtok: 1 } }
    priority: 1
    max_concurrent: 20
    daily_budget_usd: 10
    total_budget_usd: 50
`

func openHeld(t *testing.T, expected float64) *registry {
	t.Helper()
	dir := t.TempDir()
	rosterPath := filepath.Join(dir, "seats.yaml")
	if err := os.WriteFile(rosterPath, []byte(holdRoster), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := openWithClock(rosterPath, OpenOptions{DBPath: filepath.Join(dir, "pool.db"), HeldRunCostUSD: expected}, newClock().now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// reserveMany books runs of a $1 hold until the pool refuses, and says how many fit.
func reserveMany(t *testing.T, p *registry, most int) int {
	t.Helper()
	for i := 0; i < most; i++ {
		if _, err := p.ReserveRun("ar_1", "T-"+string(rune('a'+i)), TierVolume, 1, 1); err != nil {
			var budget *BudgetError
			if !errors.As(err, &budget) {
				t.Fatalf("unexpected error: %v", err)
			}
			return i
		}
	}
	return most
}

func TestHoldsCountInFullByDefault(t *testing.T) {
	if got := reserveMany(t, openHeld(t, 0), 20); got != 3 {
		t.Errorf("%d runs fit under a $3 tier budget, want 3", got)
	}
}

func TestHoldsCountedAtExpectedCostLetManyMoreRunsStart(t *testing.T) {
	if got := reserveMany(t, openHeld(t, 0.15), 20); got != 20 {
		t.Errorf("%d runs fit with holds at $0.15, want all 20", got)
	}
}

// What has really been spent is never discounted: once it reaches the budget
// nothing more starts, however small the expected cost.
func TestSettledSpendingStillStopsTheDay(t *testing.T) {
	p := openHeld(t, 0.15)
	for i := 0; i < 3; i++ {
		res, err := p.ReserveRun("ar_1", "T-"+string(rune('a'+i)), TierVolume, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := res.SettleUSD(1, Usage{}); err != nil {
			t.Fatal(err)
		}
	}

	_, err := p.ReserveRun("ar_1", "T-next", TierVolume, 1, 1)

	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "tier" {
		t.Errorf("err = %v, want the tier budget to refuse once $3 has really been spent", err)
	}
}

// The account's total balance is checked against the full hold, so no number of
// cheap-looking holds can promise more than the account really has.
func TestTheTotalBalanceIsStillCheckedAgainstTheFullHold(t *testing.T) {
	dir := t.TempDir()
	rosterPath := filepath.Join(dir, "seats.yaml")
	small := `
accounts:
  - id: ar_1
    provider_type: agentrun
    base_url: https://api.example.test/v2
    api_key_env: AR1_KEY
    tiers:
      tier1_particle: { model: particle/particle-1, prices: { input_per_mtok: 0.25, output_per_mtok: 1 } }
    priority: 1
    max_concurrent: 20
    daily_budget_usd: 3
    total_budget_usd: 3
`
	if err := os.WriteFile(rosterPath, []byte(small), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := openWithClock(rosterPath, OpenOptions{DBPath: filepath.Join(dir, "pool.db"), HeldRunCostUSD: 0.15}, newClock().now)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if got := reserveMany(t, p, 20); got != 3 {
		t.Errorf("%d $1 holds fit on a $3 balance, want 3", got)
	}
}

func TestAHoldSmallerThanTheExpectedCostCountsAsItself(t *testing.T) {
	p := openHeld(t, 0.15)
	if _, err := p.ReserveRun("ar_1", "T-1", TierVolume, 0.05, 0.05); err != nil {
		t.Fatal(err)
	}
	if got := p.ListAccounts()[0].SpentTodayUSD; got != 0.05 {
		t.Errorf("booked %v, want 0.05", got)
	}
}
