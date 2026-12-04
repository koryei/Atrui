package pool

import (
	"math"
	"testing"
)

// A run whose cost is not known yet keeps its cap on the books, is listed as
// parked, and is replaced by the real cost once that is known.
func TestAParkedRunKeepsItsCapUntilItIsSettled(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, err := p.ReserveRun("ar_1", "T-1", TierBrain, 0.40, 0.40)
	if err != nil {
		t.Fatal(err)
	}

	if err := res.Park("run_abc", Usage{PromptTokens: 100, CompletionTokens: 10}); err != nil {
		t.Fatal(err)
	}

	if got := spentToday(p); math.Abs(got-0.40) > 1e-9 {
		t.Errorf("spent today = %v, want the 0.40 cap while the cost is unknown", got)
	}
	parked, err := p.Parked()
	if err != nil || len(parked) != 1 || parked[0].Ref != "run_abc" || parked[0].AccountID != "ar_1" || parked[0].CapUSD != 0.40 {
		t.Fatalf("parked = %+v, err %v, want the one run with its cap", parked, err)
	}

	if err := p.SettleParked(parked[0].ID, 0.059058); err != nil {
		t.Fatal(err)
	}

	if got := spentToday(p); math.Abs(got-0.059058) > 1e-9 {
		t.Errorf("spent today = %v, want the real 0.059058", got)
	}
	if left, _ := p.Parked(); len(left) != 0 {
		t.Errorf("parked after settling = %+v, want none", left)
	}
	if err := p.SettleParked(parked[0].ID, 0.01); err == nil {
		t.Error("settling the same run twice was accepted")
	}
}

// A restart must not forget what is still waiting to be settled.
func TestParkedRunsSurviveARestart(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openTest(t, dir, runRoster, true, clock)
	res, err := first.ReserveRun("ar_1", "T-1", TierBrain, 0.40, 0.40)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Park("run_abc", Usage{}); err != nil {
		t.Fatal(err)
	}
	first.Close()

	second := openTest(t, dir, runRoster, true, clock)

	if parked, _ := second.Parked(); len(parked) != 1 || parked[0].Ref != "run_abc" {
		t.Errorf("parked after restart = %+v, want run_abc", parked)
	}
	if got := spentToday(second); math.Abs(got-0.40) > 1e-9 {
		t.Errorf("spent after restart = %v, want the cap still booked", got)
	}
}

func TestParkNeedsARunNameAndOnlyWorksOnce(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, _ := p.ReserveRun("ar_1", "T-1", TierBrain, 0.10, 0.10)

	if err := res.Park("", Usage{}); err == nil {
		t.Error("parking without a run name was accepted")
	}
	// The failed attempt must not have used up the reservation.
	if err := res.Park("run_1", Usage{}); err != nil {
		t.Fatalf("park after a refused attempt: %v", err)
	}
	if err := res.Park("run_1", Usage{}); err == nil {
		t.Error("parking twice was accepted")
	}
}
