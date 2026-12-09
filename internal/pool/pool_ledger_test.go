package pool

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// openAccounts opens a persistent pool with the accounts from accountsRoster.
func openAccounts(t *testing.T, dir string, clock *fakeClock) *registry {
	t.Helper()
	return openTest(t, dir, accountsRoster, true, clock)
}

func TestSettleChargesExactCostWithCachedDiscount(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())

	// vibe_1: $1/M input, $0.1/M cached, $2/M output.
	// 10,000 prompt tokens of which 4,000 cached: 6,000*1 + 4,000*0.1 = 6,400
	// micro-dollars in; 500 out: 500*2 = 1,000. Total 7,400 = $0.0074.
	res, err := p.Reserve("vibe_1", "T-1", TierVolume, 10000, 500)
	if err != nil {
		t.Fatal(err)
	}
	cost, err := res.Settle(Usage{PromptTokens: 10000, CachedTokens: 4000, CompletionTokens: 500})
	if err != nil {
		t.Fatal(err)
	}
	if cost != 0.0074 {
		t.Errorf("cost = %v, want 0.0074", cost)
	}

	vibe := p.ListAccounts()[0]
	if vibe.SpentTodayUSD != 0.0074 || vibe.SpentTotalUSD != 0.0074 || vibe.RequestsToday != 1 {
		t.Errorf("spend = %+v", vibe)
	}
	if vibe.RemainingTodayUSD != 0.0426 || vibe.RemainingTotalUSD != 0.9926 {
		t.Errorf("remaining = %v today, %v in total; want exactly 0.0426 and 0.9926", vibe.RemainingTodayUSD, vibe.RemainingTotalUSD)
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestReservationSetsAsideTheWorstCaseUntilSettled(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())

	// Worst case: 20,000 prompt tokens (20,000 micro) + 1,000 output (2,000) = $0.022.
	res, err := p.Reserve("vibe_1", "T-1", TierVolume, 20000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if res.MaxCostUSD() != 0.022 {
		t.Errorf("max cost = %v, want 0.022", res.MaxCostUSD())
	}
	if got := p.ListAccounts()[0].SpentTodayUSD; got != 0.022 {
		t.Errorf("while reserved, spent = %v, want the worst case 0.022", got)
	}

	res.Cancel()
	if got := p.ListAccounts()[0].SpentTodayUSD; got != 0 {
		t.Errorf("after cancel, spent = %v, want 0", got)
	}
	res.Cancel() // harmless to repeat
	if _, err := res.Settle(Usage{}); err == nil {
		t.Error("settling a cancelled reservation should fail")
	}
}

func TestSettleRejectsImpossibleOrRepeatedReports(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())
	res, _ := p.Reserve("vibe_1", "T-1", TierVolume, 100, 100)

	if _, err := res.Settle(Usage{PromptTokens: 10, CachedTokens: 11}); err == nil {
		t.Error("more cached than prompt tokens should be rejected")
	}
	if _, err := res.Settle(Usage{PromptTokens: -1}); err == nil {
		t.Error("negative tokens should be rejected")
	}
	if _, err := res.Settle(Usage{PromptTokens: 10, CompletionTokens: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := res.Settle(Usage{PromptTokens: 10}); err == nil {
		t.Error("a second Settle must not be charged again")
	}
}

func TestDailyCeilingStopsSpendingAndTheNextDayStartsFresh(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)

	// vibe_1 may spend $0.05 a day. Each of these costs $0.02.
	for i := 0; i < 2; i++ {
		res, err := p.Reserve("vibe_1", "T", TierVolume, 20000, 0)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if _, err := res.Settle(Usage{PromptTokens: 20000}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := p.Reserve("vibe_1", "T", TierVolume, 20000, 0)
	var budget *BudgetError
	if !errors.Is(err, ErrBudgetExhausted) || !errors.As(err, &budget) || budget.Scope != "daily" {
		t.Fatalf("third request: err = %v, want a daily budget error", err)
	}
	if spent := p.ListAccounts()[0].SpentTodayUSD; spent != 0.04 {
		t.Errorf("a refused request must not be recorded; spent = %v", spent)
	}

	clock.advance(24 * time.Hour) // next UTC day
	if _, err := p.Reserve("vibe_1", "T", TierVolume, 20000, 0); err != nil {
		t.Errorf("the daily budget should reset overnight: %v", err)
	}
	if total := p.ListAccounts()[0].SpentTotalUSD; total < 0.06 {
		t.Errorf("total spend must carry over days; got %v", total)
	}
}

func TestTotalCeilingNeverResets(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)

	// agentrun_1: $0.20 a day, $2.00 in total. Spend $0.20 a day for ten days.
	var err error
	for day := 0; day < 10 && err == nil; day++ {
		var res Reservation
		res, err = p.Reserve("agentrun_1", "T", TierVolume, 200000, 0) // exactly $0.20
		if err == nil {
			_, err = res.Settle(Usage{PromptTokens: 200000})
		}
		clock.advance(24 * time.Hour)
	}
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Reserve("agentrun_1", "T", TierVolume, 1000, 0)
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "total" {
		t.Fatalf("err = %v, want the total budget to be gone", err)
	}
	if acct := p.ListAccounts()[1]; acct.State != StateBudgetPaused || acct.RemainingTotalUSD != 0 {
		t.Errorf("account = state %s, remaining %v", acct.State, acct.RemainingTotalUSD)
	}
}

func TestSpendingSurvivesARestart(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openAccounts(t, dir, clock)
	res, _ := first.Reserve("vibe_1", "T", TierVolume, 20000, 0)
	res.Settle(Usage{PromptTokens: 20000})
	first.Close()

	again := openAccounts(t, dir, clock)
	if got := again.ListAccounts()[0].SpentTodayUSD; got != 0.02 {
		t.Errorf("spent after restart = %v, want 0.02 (a restart must not reset the budget)", got)
	}
}

func TestGlobalDailyCeilingCapsAllAccountsTogether(t *testing.T) {
	roster := "global_daily_budget_usd: 0.03\n" + accountsRoster[len("\nglobal_daily_budget_usd: 0\n"):]
	p := openTest(t, t.TempDir(), roster, true, newClock())

	if _, err := p.Reserve("vibe_1", "T", TierVolume, 20000, 0); err != nil { // $0.02
		t.Fatal(err)
	}
	_, err := p.Reserve("agentrun_1", "T", TierVolume, 20000, 0) // would make $0.04
	var budget *BudgetError
	if !errors.As(err, &budget) || budget.Scope != "global" {
		t.Fatalf("err = %v, want the global ceiling", err)
	}
}

// Many workers asking at the same moment must never get more than the ceiling
// allows: this is what makes "burn $500 in a day" impossible.
func TestConcurrentWorkersCannotOvershootTheCeiling(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())

	var granted atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each request is worth $0.01 in the worst case; the day allows $0.05.
			if _, err := p.Reserve("vibe_1", "T", TierVolume, 10000, 0); err == nil {
				granted.Add(1)
			}
		}()
	}
	wg.Wait()

	if granted.Load() != 5 {
		t.Errorf("%d requests were granted, want exactly 5 ($0.05 / $0.01)", granted.Load())
	}
	if spent := p.ListAccounts()[0].SpentTodayUSD; spent > 0.05 {
		t.Errorf("spent %v, above the $0.05 daily ceiling", spent)
	}
}

func TestReserveRefusesUnknownAccountsAndUnservedTiers(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())
	if _, err := p.Reserve("ghost", "T", TierVolume, 1, 1); !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("unknown account: %v", err)
	}
	if _, err := p.Reserve("vibe_1", "T", TierBrain, 1, 1); err == nil {
		t.Error("vibe_1 does not serve the brain tier")
	}
}

func TestBurnRateAndDaysLeft(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)

	for day := 0; day < 2; day++ { // $0.04 on each of two days
		res, _ := p.Reserve("vibe_1", "T", TierVolume, 40000, 0)
		res.Settle(Usage{PromptTokens: 40000})
		if day == 0 {
			clock.advance(24 * time.Hour)
		}
	}
	vibe := p.ListAccounts()[0]
	if abs(vibe.BurnPerDayUSD-0.04) > 1e-9 {
		t.Errorf("burn = %v, want $0.04 a day", vibe.BurnPerDayUSD)
	}
	if want := (1.00 - 0.08) / 0.04; abs(vibe.DaysLeftAtBurn-want) > 1e-6 {
		t.Errorf("days left = %v, want %v", vibe.DaysLeftAtBurn, want)
	}
}

func TestConcurrentMultiHandleLedger(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	p1 := openAccounts(t, dir, clock)
	p2 := openAccounts(t, dir, clock)

	var granted atomic.Int64
	errs := make(chan error, 40)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		handle := p1
		if i%2 == 1 {
			handle = p2
		}
		wg.Add(1)
		go func(h *registry, idx int) {
			defer wg.Done()
			res, err := h.Reserve("vibe_1", fmt.Sprintf("T-%d", idx), TierVolume, 10000, 0)
			if err == nil {
				granted.Add(1)
				if _, sErr := res.Settle(Usage{PromptTokens: 10000}); sErr != nil {
					errs <- fmt.Errorf("settle: %w", sErr)
				}
				return
			}
			if !errors.Is(err, ErrBudgetExhausted) {
				errs <- fmt.Errorf("unexpected reserve error: %w", err)
			}
		}(handle, i)
		if i%4 == 0 {
			wg.Add(1)
			go func(h *registry) {
				defer wg.Done()
				_ = h.ListAccounts()
			}(handle)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := granted.Load(); got != 5 {
		t.Errorf("granted = %d across two handles, want 5", got)
	}
}

func TestSettleUSDAndParkRetryAfterDBFailure(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())
	r1, err := p.ReserveRun("agentrun_1", "T-1", TierVolume, 0.05, 0.01)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := p.ReserveRun("agentrun_1", "T-2", TierVolume, 0.05, 0.01)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate transient write failures at the SQLite layer.
	db := r1.(*reservation).l.db
	if _, err := db.Exec(`CREATE TRIGGER fail_ledger_update BEFORE UPDATE ON ledger BEGIN SELECT RAISE(ABORT, 'disk busy'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := r1.Park("run_1", Usage{PromptTokens: 10}); err == nil {
		t.Fatal("expected Park to fail while update trigger is active")
	}
	if _, err := r2.SettleUSD(0.02, Usage{PromptTokens: 10}); err == nil {
		t.Fatal("expected SettleUSD to fail while update trigger is active")
	}

	if _, err := db.Exec(`DROP TRIGGER fail_ledger_update;`); err != nil {
		t.Fatal(err)
	}
	// Neither reservation was marked done on failure, so retrying both succeeds.
	if err := r1.Park("run_1", Usage{PromptTokens: 10}); err != nil {
		t.Fatalf("Park retry failed: %v", err)
	}
	got, err := r2.SettleUSD(0.02, Usage{PromptTokens: 10})
	if err != nil {
		t.Fatalf("SettleUSD retry failed: %v", err)
	}
	if got != 0.02 {
		t.Errorf("settled = %v, want 0.02", got)
	}
	// Once succeeded, a repeat SettleUSD is still rejected.
	if _, err := r2.SettleUSD(0.02, Usage{}); err == nil {
		t.Error("expected second SettleUSD to be rejected after success")
	}
}
