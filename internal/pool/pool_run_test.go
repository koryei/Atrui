package pool

import (
	"errors"
	"math"
	"testing"
)

// runRoster is one AgentRun account. Today it may spend $0.50 in all, and at
// most $0.30 on the first tier.
const runRoster = `
accounts:
  - id: ar_1
    provider_type: agentrun
    base_url: https://api.example.test/v2
    api_key_env: AR1_KEY
    tiers:
      tier1_particle: { model: particle/particle-1, daily_budget_usd: 0.30, prices: { input_per_mtok: 0.25, output_per_mtok: 1 } }
      tier2_openai:   { model: openai/gpt-6.2-sol, prices: { input_per_mtok: 2, output_per_mtok: 10 } }
    priority: 1
    max_concurrent: 2
    daily_budget_usd: 0.50
    total_budget_usd: 5
`

func spentToday(p *registry) float64 { return p.ListAccounts()[0].SpentTodayUSD }

func TestARosterMayNameAnAgentRunAccount(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	accounts := p.ListAccounts()
	if len(accounts) != 1 || accounts[0].ProviderType != ProviderAgentRun {
		t.Fatalf("accounts = %+v, want one agentrun account", accounts)
	}
	if got := accounts[0].Tiers[TierVolume].Model; got != "particle/particle-1" {
		t.Errorf("model = %q: a vendor-prefixed model id must be accepted", got)
	}
}

func TestReserveRunSetsAsideItsCapThenSettlesTheRealCost(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())

	res, err := p.ReserveRun("ar_1", "T-1", TierVolume, 0.25, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	if res.MaxCostUSD() != 0.25 || spentToday(p) != 0.25 {
		t.Fatalf("reserved %v, spent today %v, want 0.25 set aside", res.MaxCostUSD(), spentToday(p))
	}

	cost, err := res.SettleUSD(0.0731, Usage{PromptTokens: 9000, CompletionTokens: 800, CachedTokens: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if cost != 0.0731 || spentToday(p) != 0.0731 {
		t.Errorf("cost %v, spent today %v, want the real 0.0731 to replace the cap", cost, spentToday(p))
	}
}

func TestReserveRunCancelGivesTheMoneyBack(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, err := p.ReserveRun("ar_1", "T-1", TierBrain, 0.40, 0.40)
	if err != nil {
		t.Fatal(err)
	}
	res.Cancel()
	if spentToday(p) != 0 {
		t.Errorf("spent today = %v after a cancel, want 0", spentToday(p))
	}
}

func TestReserveRunHonoursEveryCeiling(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	scope := func(err error) string {
		var budget *BudgetError
		if !errors.As(err, &budget) || !errors.Is(err, ErrBudgetExhausted) {
			t.Fatalf("err = %v, want a budget error", err)
		}
		return budget.Scope
	}

	_, err := p.ReserveRun("ar_1", "T", TierVolume, 0.31, 0.31) // tier 1 may spend $0.30
	if got := scope(err); got != "tier" {
		t.Errorf("scope = %q, want tier", got)
	}
	_, err = p.ReserveRun("ar_1", "T", TierBrain, 0.51, 0.51) // the account may spend $0.50
	if got := scope(err); got != "daily" {
		t.Errorf("scope = %q, want daily", got)
	}
	if spentToday(p) != 0 {
		t.Errorf("a refused reservation recorded $%v", spentToday(p))
	}

	// Two reservations that fit alone must not fit together.
	if _, err := p.ReserveRun("ar_1", "A", TierBrain, 0.30, 0.30); err != nil {
		t.Fatal(err)
	}
	_, err = p.ReserveRun("ar_1", "B", TierBrain, 0.30, 0.30)
	if got := scope(err); got != "daily" {
		t.Errorf("second reservation: scope = %q, want daily", got)
	}
}

func TestSettleUSDRecordsARealCostAboveTheCap(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, err := p.ReserveRun("ar_1", "T", TierBrain, 0.10, 0.10)
	if err != nil {
		t.Fatal(err)
	}
	// The provider says the run cost more than it was allowed. The ledger must
	// show what was really spent, not hide it.
	if _, err := res.SettleUSD(0.1234, Usage{}); err != nil {
		t.Fatal(err)
	}
	if got := spentToday(p); got != 0.1234 {
		t.Errorf("spent today = %v, want 0.1234", got)
	}
}

func TestSettleUSDRoundsUpAndWorksOnlyOnce(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, _ := p.ReserveRun("ar_1", "T", TierBrain, 0.10, 0.10)
	got, err := res.SettleUSD(0.0000001, Usage{}) // a tenth of a micro-dollar
	if err != nil || got != 0.000001 {
		t.Fatalf("cost = %v, %v; want it rounded up to one micro-dollar", got, err)
	}
	if _, err := res.SettleUSD(0.05, Usage{}); err == nil {
		t.Error("a second settle must be refused")
	}
	res.Cancel() // after a settle this must change nothing
	if spentToday(p) != 0.000001 {
		t.Errorf("spent today = %v after a late cancel", spentToday(p))
	}
}

func TestReserveRunAndSettleUSDRefuseNonsense(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	for _, cap := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, err := p.ReserveRun("ar_1", "T", TierBrain, cap, cap); err == nil {
			t.Errorf("a cap of %v was accepted", cap)
		}
	}
	if _, err := p.ReserveRun("nobody", "T", TierBrain, 0.1, 0.1); !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("unknown account: %v", err)
	}

	res, _ := p.ReserveRun("ar_1", "T", TierBrain, 0.10, 0.10)
	for _, bad := range []struct {
		cost float64
		u    Usage
	}{
		{-0.01, Usage{}},
		{math.NaN(), Usage{}},
		{math.Inf(1), Usage{}},
		{0.01, Usage{PromptTokens: 10, CachedTokens: 11}},
		{0.01, Usage{PromptTokens: -1}},
	} {
		if _, err := res.SettleUSD(bad.cost, bad.u); err == nil {
			t.Errorf("SettleUSD(%v, %+v) was accepted", bad.cost, bad.u)
		}
	}
	// None of those refusals used up the reservation.
	if _, err := res.SettleUSD(0.02, Usage{}); err != nil {
		t.Errorf("a valid settle after refusals failed: %v", err)
	}
}

func TestAHostedRunsSpendSurvivesARestart(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	p := openTest(t, dir, runRoster, true, clock)
	res, _ := p.ReserveRun("ar_1", "T", TierVolume, 0.20, 0.20)
	if _, err := res.SettleUSD(0.15, Usage{PromptTokens: 100}); err != nil {
		t.Fatal(err)
	}
	p.Close()

	again := openTest(t, dir, runRoster, true, clock)
	if got := spentToday(again); got != 0.15 {
		t.Errorf("after a restart spent today = %v, want 0.15", got)
	}
	// 0.15 is spent, so another 0.16 on tier 1 would pass its $0.30 cap.
	if _, err := again.ReserveRun("ar_1", "T2", TierVolume, 0.16, 0.16); err == nil {
		t.Error("the tier cap forgot earlier spending after a restart")
	}
}

func TestReserveRunTakesWhateverRoomIsLeft(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())

	// Tier 1 may spend $0.30 a day. Ask for $1.00 and be happy with $0.05.
	first, err := p.ReserveRun("ar_1", "A", TierVolume, 1.00, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if first.MaxCostUSD() != 0.30 {
		t.Errorf("granted %v, want the $0.30 the tier had left", first.MaxCostUSD())
	}

	// The tier is now fully set aside, so even the smallest run is refused.
	_, err = p.ReserveRun("ar_1", "B", TierVolume, 1.00, 0.05)
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "tier" {
		t.Fatalf("err = %v, want a tier budget error", err)
	}

	// Once the first run settles for less, its unused room is there again.
	if _, err := first.SettleUSD(0.10, Usage{}); err != nil {
		t.Fatal(err)
	}
	second, err := p.ReserveRun("ar_1", "B", TierVolume, 1.00, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if second.MaxCostUSD() != 0.20 {
		t.Errorf("granted %v, want the $0.20 left after $0.10 was really spent", second.MaxCostUSD())
	}
}

func TestReserveRunRefusesBelowItsLeastAndRecordsNothing(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	spend, err := p.ReserveRun("ar_1", "A", TierBrain, 0.46, 0.46)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spend.SettleUSD(0.46, Usage{}); err != nil {
		t.Fatal(err)
	}

	// $0.04 of the day is left. A run that needs at least $0.05 must not start.
	_, err = p.ReserveRun("ar_1", "B", TierBrain, 0.50, 0.05)
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "daily" {
		t.Fatalf("err = %v, want a daily budget error", err)
	}
	if got := spentToday(p); got != 0.46 {
		t.Errorf("spent today = %v, want 0.46: a refused run must set nothing aside", got)
	}
	// A run that can live on $0.04 still starts, with exactly that cap.
	small, err := p.ReserveRun("ar_1", "C", TierBrain, 0.50, 0.01)
	if err != nil || small.MaxCostUSD() != 0.04 {
		t.Fatalf("granted %v, %v; want $0.04", small, err)
	}
}

func TestSeveralRunsShareATierBudgetWhenEachAsksForLess(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	// Three workers at once, each capped at $0.10: all fit in the tier's $0.30.
	for i, id := range []string{"A", "B", "C"} {
		res, err := p.ReserveRun("ar_1", id, TierVolume, 0.10, 0.10)
		if err != nil || res.MaxCostUSD() != 0.10 {
			t.Fatalf("run %d: granted %v, %v; want $0.10 each", i, res, err)
		}
	}
	if got := spentToday(p); math.Abs(got-0.30) > 1e-9 {
		t.Errorf("set aside %v, want 0.30", got)
	}
}

func TestReserveRunNeedsAWantAndALeastThatMakeSense(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	for _, c := range [][2]float64{{0, 0}, {0.1, 0}, {0.1, 0.2}, {math.NaN(), 0.1}, {0.1, math.NaN()}} {
		if _, err := p.ReserveRun("ar_1", "T", TierBrain, c[0], c[1]); err == nil {
			t.Errorf("want %v, least %v was accepted", c[0], c[1])
		}
	}
}
