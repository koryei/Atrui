package pool

import "testing"

func heldToday(p *registry) float64 { return p.ListAccounts()[0].HeldTodayUSD }

// Money set aside for a run is not money spent: it is held until the run ends
// and, for a provider that prices a run late, until the real charge arrives.
func TestAReservationIsHeldUntilItIsSettled(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, err := p.ReserveRun("ar_1", "T-1", TierVolume, 0.25, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	if heldToday(p) != 0.25 || spentToday(p) != 0.25 {
		t.Fatalf("held %v, booked %v, want 0.25 set aside and booked as the worst case", heldToday(p), spentToday(p))
	}

	if _, err := res.SettleUSD(0.07, Usage{}); err != nil {
		t.Fatal(err)
	}
	if heldToday(p) != 0 || spentToday(p) != 0.07 {
		t.Errorf("after settling: held %v, spent %v, want nothing held and 0.07 spent", heldToday(p), spentToday(p))
	}
}

func TestAParkedRunStaysHeldUntilItsChargeIsKnown(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, err := p.ReserveRun("ar_1", "T-1", TierVolume, 0.25, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Park("run-1", Usage{}); err != nil {
		t.Fatal(err)
	}
	if heldToday(p) != 0.25 {
		t.Fatalf("a parked run holds %v, want its 0.25 cap", heldToday(p))
	}

	parked, err := p.Parked()
	if err != nil || len(parked) != 1 {
		t.Fatalf("parked = %+v, %v", parked, err)
	}
	if err := p.SettleParked(parked[0].ID, 0.05); err != nil {
		t.Fatal(err)
	}
	if heldToday(p) != 0 || spentToday(p) != 0.05 {
		t.Errorf("after the charge: held %v, spent %v, want 0 held and 0.05 spent", heldToday(p), spentToday(p))
	}
}

func TestACancelledReservationHoldsNothing(t *testing.T) {
	p := openTest(t, t.TempDir(), runRoster, true, newClock())
	res, err := p.ReserveRun("ar_1", "T-1", TierVolume, 0.25, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	res.Cancel()
	if heldToday(p) != 0 {
		t.Errorf("held %v after a cancel, want 0", heldToday(p))
	}
}
