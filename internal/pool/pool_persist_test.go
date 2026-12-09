package pool

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const smallRoster = `seats:
  - {id: dev-01, role: dev, provider: codex, home: /h/dev-01}
  - {id: dev-02, role: dev, provider: codex, home: /h/dev-02}
  - {id: reserve-01, role: reserve, provider: codex, home: /h/reserve-01}
`

// openTest opens a persistent pool in a temp folder with a controllable clock.
func openTest(t *testing.T, dir string, roster string, resetBusy bool, clock *fakeClock) *registry {
	t.Helper()
	rosterPath := filepath.Join(dir, "seats.yaml")
	if err := os.WriteFile(rosterPath, []byte(roster), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := openWithClock(rosterPath, OpenOptions{DBPath: filepath.Join(dir, "state", "pool.db"), ResetBusy: resetBusy}, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}
}

func TestStateSurvivesRestart(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openTest(t, dir, smallRoster, false, clock)

	busy, _ := first.AcquireSeat(RoleDev)
	other, _ := first.AcquireSeat(RoleDev)
	first.ReleaseSeat(other.ID)
	if err := first.MarkCooldown(other.ID, clock.now().Add(30*time.Minute), "429"); err != nil {
		t.Fatal(err)
	}
	first.Close()

	clock.advance(10 * time.Minute)
	second := openTest(t, dir, smallRoster, false, clock)
	if got := findSeat(t, second, busy.ID); got.State != StateBusy || got.UsageInWindow != 1 {
		t.Errorf("busy seat after restart = %+v, want busy with 1 use", got)
	}
	got := findSeat(t, second, other.ID)
	if got.State != StateCooldown || got.CooldownReason != "429" {
		t.Errorf("resting seat after restart = %+v, want cooldown (429)", got)
	}
	if left := got.CooldownUntil.Sub(clock.now()); left != 20*time.Minute {
		t.Errorf("cooldown left = %v, want 20m", left)
	}
}

func TestResetBusyClearsOnlyBusyFlags(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openTest(t, dir, smallRoster, false, clock)
	seat, _ := first.AcquireSeat(RoleDev)
	first.MarkCooldown("dev-02", clock.now().Add(time.Hour), "429")
	first.Close()

	second := openTest(t, dir, smallRoster, true, clock)
	if got := findSeat(t, second, seat.ID); got.State != StateReady || got.UsageInWindow != 1 {
		t.Errorf("seat = %+v, want ready with its usage kept", got)
	}
	if got := findSeat(t, second, "dev-02"); got.State != StateCooldown {
		t.Errorf("dev-02 = %+v, want cooldown kept", got)
	}
}

func TestUsageWindowRollsAcrossRestart(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openTest(t, dir, smallRoster, false, clock)
	seat, _ := first.AcquireSeat(RoleReserve)
	first.Close()

	clock.advance(UsageWindow + time.Minute)
	second := openTest(t, dir, smallRoster, true, clock)
	if got := findSeat(t, second, seat.ID).UsageInWindow; got != 0 {
		t.Errorf("usage after the window passed = %d, want 0", got)
	}
}

func TestRosterChangesAreSynced(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openTest(t, dir, smallRoster, false, clock)
	first.AcquireSeat(RoleDev) // dev-01 gets a use
	first.MarkCooldown("dev-02", clock.now().Add(time.Hour), "429")
	first.Close()

	changed := `seats:
  - {id: dev-02, role: qa, provider: claude, home: /h/new}
  - {id: dev-03, role: dev, provider: codex, home: /h/dev-03}
`
	second := openTest(t, dir, changed, true, clock)
	seats := second.ListSeats()
	if len(seats) != 2 || seats[0].ID != "dev-02" || seats[1].ID != "dev-03" {
		t.Fatalf("roster after change = %+v", seats)
	}
	if seats[0].Role != RoleQA || seats[0].Home != "/h/new" || seats[0].State != StateCooldown {
		t.Errorf("dev-02 = %+v, want new role/home but cooldown kept", seats[0])
	}
	if seats[1].State != StateReady || seats[1].UsageInWindow != 0 {
		t.Errorf("dev-03 = %+v, want a fresh ready seat", seats[1])
	}
}

func TestFailedSaveLeavesMemoryUntouched(t *testing.T) {
	r := openTest(t, t.TempDir(), smallRoster, false, newClock())
	r.store.Close() // simulate the database becoming unavailable

	if _, err := r.AcquireSeat(RoleDev); err == nil {
		t.Fatal("expected an error when the database is unavailable")
	}
	if got := findSeat(t, r, "dev-01"); got.State != StateReady || got.UsageInWindow != 0 {
		t.Errorf("seat = %+v; a failed save must not change memory", got)
	}
}

func TestOpenRequiresDatabasePath(t *testing.T) {
	if _, err := Open("../../swarm/seats.yaml", OpenOptions{}); err == nil {
		t.Error("expected an error without a database path")
	}
}

func TestHotSwapPromotesReserveInUnderASecond(t *testing.T) {
	dir := t.TempDir()
	r, err := openWithClock("../../swarm/seats.yaml",
		OpenOptions{DBPath: filepath.Join(dir, "pool.db")}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// Fill every dev seat so the only way out is a reserve.
	var last Seat
	for i := 0; i < 8; i++ {
		if last, err = r.AcquireSeat(RoleDev); err != nil {
			t.Fatal(err)
		}
	}

	started := time.Now()
	spare, err := r.HotSwap(last.ID, RoleDev, time.Now().Add(15*time.Minute), "429")
	took := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	if spare.Role != RoleReserve || spare.State != StateBusy {
		t.Errorf("replacement = %+v, want a busy reserve seat", spare)
	}
	if took > time.Second {
		t.Errorf("hot swap took %v, want under 1s", took)
	}
	if failed := findSeat(t, r, last.ID); failed.State != StateCooldown || failed.CooldownReason != "429" {
		t.Errorf("failed seat = %+v, want cooldown", failed)
	}
}

func TestHotSwapWithNoSpareStillParksTheSeat(t *testing.T) {
	clock := newClock()
	r := openTest(t, t.TempDir(), smallRoster, false, clock)
	r.AcquireSeat(RoleReserve) // the only spare is taken
	a, _ := r.AcquireSeat(RoleDev)
	r.AcquireSeat(RoleDev)

	_, err := r.HotSwap(a.ID, RoleDev, clock.now().Add(time.Hour), "429")
	if !errors.Is(err, ErrNoSeatAvailable) {
		t.Fatalf("err = %v, want ErrNoSeatAvailable", err)
	}
	if got := findSeat(t, r, a.ID); got.State != StateCooldown {
		t.Errorf("failed seat = %+v, want it parked anyway", got)
	}
}

func TestHotSwapValidation(t *testing.T) {
	clock := newClock()
	r := openTest(t, t.TempDir(), smallRoster, false, clock)

	if _, err := r.HotSwap("nope", RoleDev, clock.now().Add(time.Hour), ""); !errors.Is(err, ErrUnknownSeat) {
		t.Errorf("unknown seat: err = %v", err)
	}
	if _, err := r.HotSwap("dev-01", RoleDev, clock.now(), ""); !errors.Is(err, ErrInvalidCooldown) {
		t.Errorf("past cooldown: err = %v", err)
	}
}

func TestConcurrentAcquireNeverDoubleBooksASeat(t *testing.T) {
	r := openTest(t, t.TempDir(), smallRoster, false, newClock())

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		got  = map[string]int{}
		fail int
	)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seat, err := r.AcquireSeat(RoleDev)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fail++
				return
			}
			got[seat.ID]++
		}()
	}
	wg.Wait()

	// Two dev seats plus one reserve exist, so exactly three callers win.
	if len(got) != 3 || fail != 37 {
		t.Errorf("winners %v, failures %d; want 3 distinct seats and 37 failures", got, fail)
	}
	for id, n := range got {
		if n != 1 {
			t.Errorf("seat %s was handed out %d times", id, n)
		}
	}
}

// The seat database records which accounts were used and when. On a shared
// machine only its owner may read it, and the .atrui folder holding it must be
// owner-only as well: a readable folder would let anyone list and copy it.
func TestTheSeatDatabaseAndItsFolderStayOwnerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".atrui")
	store, err := openStore(filepath.Join(dir, "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	assertMode(t, dir, 0o700)
	assertMode(t, filepath.Join(dir, "pool.db"), 0o600)
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %o, want %o", filepath.Base(path), got, want)
	}
}
