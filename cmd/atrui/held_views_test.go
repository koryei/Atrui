package main

import (
	"testing"

	"github.com/koryei/atrui/internal/pool"
)

func TestViewsShowPaidMoneyApartFromMoneySetAside(t *testing.T) {
	accounts := []pool.Account{
		// $1.05 booked today: $0.05 really paid, $1.00 only set aside.
		{ID: "a", SpentTodayUSD: 1.05, HeldTodayUSD: 1.00, DailyBudgetUSD: 6, RemainingTodayUSD: 4.95},
		{ID: "b", SpentTodayUSD: 0.30, HeldTodayUSD: 0, DailyBudgetUSD: 6, RemainingTodayUSD: 5.70},
	}

	budget := budgetView(accounts)
	if budget.SpentTodayUSD != 0.35 || budget.HeldTodayUSD != 1 {
		t.Errorf("budget spent %v held %v, want 0.35 spent and 1 held", budget.SpentTodayUSD, budget.HeldTodayUSD)
	}
	if budget.RemainingTodayUSD != 10.65 {
		t.Errorf("remaining %v: the worst case must still be what is subtracted", budget.RemainingTodayUSD)
	}
	views := accountViews(accounts)
	if views[0].SpentTodayUSD != 0.05 || views[0].HeldTodayUSD != 1 {
		t.Errorf("account view = %+v", views[0])
	}
}

func TestPaidTodayNeverGoesNegative(t *testing.T) {
	if got := paidToday(pool.Account{SpentTodayUSD: 0.5, HeldTodayUSD: 0.6}); got != 0 {
		t.Errorf("got %v", got)
	}
}
