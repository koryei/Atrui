package pool

import (
	"errors"
	"testing"
	"time"
)

// fakeClock lets a test move time forward without sleeping.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func testRegistry(t *testing.T) (*registry, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}
	roster := []Seat{
		{ID: "dev-01", Role: RoleDev, Provider: ProviderCodex, Home: "/h/dev-01"},
		{ID: "dev-02", Role: RoleDev, Provider: ProviderCodex, Home: "/h/dev-02"},
		{ID: "reserve-01", Role: RoleReserve, Provider: ProviderCodex, Home: "/h/reserve-01"},
	}
	return newRegistry(roster, clock.now), clock
}

func TestAcquireSpreadsLoadAcrossSeats(t *testing.T) {
	r, _ := testRegistry(t)

	first, err := r.AcquireSeat(RoleDev)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.AcquireSeat(RoleDev)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID {
		t.Fatalf("both acquires returned %s; want two different seats", first.ID)
	}
	if first.State != StateBusy {
		t.Errorf("state = %s, want busy", first.State)
	}
}

func TestAcquireFailsOverToReserve(t *testing.T) {
	r, _ := testRegistry(t)
	r.AcquireSeat(RoleDev)
	r.AcquireSeat(RoleDev)

	spare, err := r.AcquireSeat(RoleDev)
	if err != nil {
		t.Fatal(err)
	}
	if spare.ID != "reserve-01" {
		t.Errorf("got %s, want reserve-01", spare.ID)
	}

	_, err = r.AcquireSeat(RoleDev)
	if !errors.Is(err, ErrNoSeatAvailable) {
		t.Errorf("err = %v, want ErrNoSeatAvailable", err)
	}
}

func TestReleaseMakesSeatAvailableAgain(t *testing.T) {
	r, _ := testRegistry(t)
	seat, _ := r.AcquireSeat(RoleReserve)

	if err := r.ReleaseSeat(seat.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.ReleaseSeat(seat.ID); err != nil {
		t.Errorf("second release should be harmless, got %v", err)
	}
	if _, err := r.AcquireSeat(RoleReserve); err != nil {
		t.Errorf("seat should be free again: %v", err)
	}
}

func TestCooldownBlocksSeatUntilItExpires(t *testing.T) {
	r, clock := testRegistry(t)
	seat, _ := r.AcquireSeat(RoleDev)
	r.ReleaseSeat(seat.ID)

	until := clock.now().Add(10 * time.Minute)
	if err := r.MarkCooldown(seat.ID, until, "429"); err != nil {
		t.Fatal(err)
	}
	if got := findSeat(t, r, seat.ID); got.State != StateCooldown || got.CooldownReason != "429" {
		t.Errorf("seat = %+v, want cooldown with reason 429", got)
	}

	clock.advance(11 * time.Minute)
	if got := findSeat(t, r, seat.ID); got.State != StateReady {
		t.Errorf("state after expiry = %s, want ready", got.State)
	}
}

func TestCooldownValidation(t *testing.T) {
	r, clock := testRegistry(t)

	if err := r.MarkCooldown("nope", clock.now().Add(time.Hour), ""); !errors.Is(err, ErrUnknownSeat) {
		t.Errorf("unknown seat: err = %v", err)
	}
	if err := r.MarkCooldown("dev-01", clock.now(), ""); !errors.Is(err, ErrInvalidCooldown) {
		t.Errorf("past cooldown: err = %v", err)
	}
	if err := r.ReleaseSeat("nope"); !errors.Is(err, ErrUnknownSeat) {
		t.Errorf("release unknown: err = %v", err)
	}
}

func TestUsageWindowRolls(t *testing.T) {
	r, clock := testRegistry(t)
	seat, _ := r.AcquireSeat(RoleReserve)
	r.ReleaseSeat(seat.ID)

	if got := findSeat(t, r, seat.ID).UsageInWindow; got != 1 {
		t.Fatalf("usage = %d, want 1", got)
	}
	clock.advance(UsageWindow + time.Minute)
	if got := findSeat(t, r, seat.ID).UsageInWindow; got != 0 {
		t.Errorf("usage after window = %d, want 0", got)
	}
}

func TestLoadShippedRoster(t *testing.T) {
	p, err := Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[Role]int{}
	for _, s := range p.ListSeats() {
		counts[s.Role]++
	}
	want := map[Role]int{RoleOrchestrator: 2, RoleDev: 8, RoleDesign: 3, RoleQA: 3, RoleReserve: 4}
	for role, n := range want {
		if counts[role] != n {
			t.Errorf("%s seats = %d, want %d", role, counts[role], n)
		}
	}
}

func TestParseRosterRejectsBadInput(t *testing.T) {
	cases := map[string]string{
		"empty":              "",
		"unknown role":       "seats:\n  - {id: a, role: boss, provider: codex, home: /h}\n",
		"unknown provider":   "seats:\n  - {id: a, role: dev, provider: gpt, home: /h}\n",
		"duplicate id":       "seats:\n  - {id: a, role: dev, provider: codex, home: /h}\n  - {id: a, role: qa, provider: codex, home: /h}\n",
		"missing home":       "seats:\n  - {id: a, role: dev, provider: codex}\n",
		"typo in field name": "seats:\n  - {id: a, rolle: dev, provider: codex, home: /h}\n",
	}
	for name, yaml := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseRoster([]byte(yaml)); err == nil {
				t.Error("expected an error, got nil")
			}
		})
	}
}

func findSeat(t *testing.T, p Pool, id string) Seat {
	t.Helper()
	for _, s := range p.ListSeats() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("seat %s not found", id)
	return Seat{}
}
