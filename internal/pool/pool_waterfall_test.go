package pool

import (
	"errors"
	"os"
	"testing"
	"time"
)

func route(ticket string, role Role, retries int) Route {
	return Route{TicketID: ticket, Role: role, Retries: retries}
}

func mustAcquire(t *testing.T, p Router, r Route) Lease {
	t.Helper()
	lease, err := p.AcquireAccount(r)
	if err != nil {
		t.Fatalf("acquire %+v: %v", r, err)
	}
	return lease
}

// The routing rule in one table: normal first tries are cheap, hard or retried
// work goes to Sol, and Astra is kept for moonshot work and third tries.
func TestRouteTierRule(t *testing.T) {
	cases := []struct {
		name  string
		route Route
		want  Tier
	}{
		{"dev first try", Route{Role: RoleDev}, TierVolume},
		{"design first try", Route{Role: RoleDesign}, TierVolume},
		{"qa first try", Route{Role: RoleQA}, TierVolume},
		{"reserve first try", Route{Role: RoleReserve}, TierVolume},
		{"moonshot project, normal ticket", Route{Role: RoleDev, Moonshot: true}, TierVolume},
		{"orchestrator", Route{Role: RoleOrchestrator}, TierBrain},
		{"complex ticket", Route{Role: RoleDev, Complex: true}, TierBrain},
		{"second try", Route{Role: RoleDev, Retries: 1}, TierBrain},
		{"third try", Route{Role: RoleQA, Retries: 2}, TierAstra},
		{"fourth try", Route{Role: RoleDev, Retries: 5}, TierAstra},
		{"complex ticket in a moonshot project", Route{Role: RoleDev, Complex: true, Moonshot: true}, TierAstra},
		{"force beats the rule", Route{Role: RoleDev, Retries: 3, Force: TierVolume}, TierVolume},
		{"a pin to the strongest tier on a first try", Route{Role: RoleDev, Pin: TierAstra}, TierAstra},
		{"a pin to the middle tier on a first try", Route{Role: RoleDev, Pin: TierBrain}, TierBrain},
		{"a pin to the cheap tier does not hold a retry back", Route{Role: RoleDev, Retries: 2, Pin: TierVolume}, TierAstra},
		{"a pin never lowers a complex ticket", Route{Role: RoleDev, Complex: true, Pin: TierVolume}, TierBrain},
		{"an unknown pin is ignored", Route{Role: RoleDev, Pin: "tier9"}, TierVolume},
		{"force still beats a pin", Route{Role: RoleDev, Pin: TierAstra, Force: TierVolume}, TierVolume},
	}
	for _, c := range cases {
		if got := c.route.Tier(); got != c.want {
			t.Errorf("%s: tier %s, want %s", c.name, got, c.want)
		}
	}
}

func TestVolumeWorkBurnsTheCheapAccountFirstThenSpillsToTheRest(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())

	// vibe_1 (priority 1) has two slots: it takes the first two tickets.
	first, second := mustAcquire(t, p, route("T-1", RoleDev, 0)), mustAcquire(t, p, route("T-2", RoleDesign, 0))
	if first.Account.ID != "vibe_1" || second.Account.ID != "vibe_1" {
		t.Fatalf("first two went to %s and %s, want vibe_1 for both", first.Account.ID, second.Account.ID)
	}
	if first.Model != "cheap-model" || first.Tier != TierVolume {
		t.Errorf("lease = %+v", first)
	}

	// vibe_1 is now full, so work spills to the agentrun accounts, which take
	// turns (round-robin) and use their cheap volume model.
	third, fourth := mustAcquire(t, p, route("T-3", RoleQA, 0)), mustAcquire(t, p, route("T-4", RoleDev, 0))
	if third.Account.ID == fourth.Account.ID {
		t.Errorf("both spilled tickets went to %s; want them to alternate", third.Account.ID)
	}
	if third.Model != "volume-model" {
		t.Errorf("spilled ticket uses model %q, want the volume model", third.Model)
	}

	if _, err := p.AcquireAccount(route("T-5", RoleDev, 0)); !errors.Is(err, ErrNoAccountAvailable) {
		t.Errorf("everything is busy: err = %v, want ErrNoAccountAvailable", err)
	}

	// Freeing a vibe_1 slot sends the next ticket back to the cheap account.
	p.ReleaseAccount("vibe_1", "T-1")
	if again := mustAcquire(t, p, route("T-5", RoleDev, 0)); again.Account.ID != "vibe_1" {
		t.Errorf("after a slot freed, ticket went to %s, want vibe_1", again.Account.ID)
	}
}

func TestOrchestratorAndRetriesUseOnlyTheBrainTier(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())

	orchestrator := mustAcquire(t, p, route("T-1", RoleOrchestrator, 0))
	retry := mustAcquire(t, p, route("T-2", RoleDev, 1))
	for _, lease := range []Lease{orchestrator, retry} {
		if lease.Account.ID == "vibe_1" || lease.Tier != TierBrain || lease.Model != "brain-model" {
			t.Errorf("brain lease = %s / %s / %s", lease.Account.ID, lease.Tier, lease.Model)
		}
	}
	if orchestrator.Account.ID == retry.Account.ID {
		t.Error("the two brain tickets should rotate between the two brain accounts")
	}
}

func TestBrainWorkNeverFallsBackToTheCheapTier(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())
	mustAcquire(t, p, route("T-1", RoleOrchestrator, 0))
	mustAcquire(t, p, route("T-2", RoleOrchestrator, 0)) // both brain accounts are now busy

	// vibe_1 is idle, but it must not be used for brain work.
	if _, err := p.AcquireAccount(route("T-3", RoleDev, 1)); !errors.Is(err, ErrNoAccountAvailable) {
		t.Errorf("err = %v, want ErrNoAccountAvailable rather than a downgrade", err)
	}
}

func TestRateLimitFailsOverToTheNextAccountImmediately(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)
	lease := mustAcquire(t, p, route("T-1", RoleDev, 0))
	if lease.Account.ID != "vibe_1" {
		t.Fatal(lease.Account.ID)
	}

	started := time.Now()
	until := clock.now().Add(2 * time.Hour)
	next, err := p.FailoverAccount("vibe_1", route("T-1", RoleDev, 0), until, "429 rate limit")
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("failover took %s, want under a second", took)
	}
	if next.Account.ID == "vibe_1" || next.Tier != TierVolume {
		t.Errorf("failed over to %s (%s)", next.Account.ID, next.Tier)
	}

	vibe := p.ListAccounts()[0]
	if vibe.State != StateCooldown || vibe.CooldownReason != "429 rate limit" || !vibe.CooldownUntil.Equal(until) || vibe.InFlight != 0 {
		t.Errorf("vibe_1 = %+v", vibe)
	}
	// While resting, vibe_1 is skipped even though it has free slots.
	if other := mustAcquire(t, p, route("T-2", RoleDev, 0)); other.Account.ID == "vibe_1" {
		t.Error("a resting account was handed out")
	}

	clock.advance(2*time.Hour + time.Second)
	p.ReleaseAccount(next.Account.ID, "T-1")
	if back := mustAcquire(t, p, route("T-3", RoleDev, 0)); back.Account.ID != "vibe_1" {
		t.Errorf("after the rest period ended, ticket went to %s, want vibe_1", back.Account.ID)
	}
}

func TestBudgetRefusalPausesTheAccountUntilTomorrow(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)
	mustAcquire(t, p, route("T-1", RoleDev, 0))

	// A zero "until" means: the account was refused for budget reasons.
	next, err := p.FailoverAccount("vibe_1", route("T-1", RoleDev, 0), time.Time{}, "budget")
	if err != nil || next.Account.ID == "vibe_1" {
		t.Fatalf("next = %+v, err = %v", next.Account.ID, err)
	}
	if got := p.ListAccounts()[0].State; got != StateBudgetPaused {
		t.Errorf("state = %s, want budget_paused", got)
	}

	clock.advance(24 * time.Hour)
	if got := p.ListAccounts()[0].State; got != StateReady {
		t.Errorf("next day state = %s, want ready", got)
	}
}

func TestAnAccountWithNoMoneyLeftIsPausedWithoutBeingTold(t *testing.T) {
	p := openAccounts(t, t.TempDir(), newClock())
	// Spend all but half a cent of vibe_1's $0.05.
	res, _ := p.Reserve("vibe_1", "T", TierVolume, 45000, 0)
	res.Settle(Usage{PromptTokens: 45000})

	if got := p.ListAccounts()[0].State; got != StateBudgetPaused {
		t.Fatalf("state = %s, want budget_paused", got)
	}
	if lease := mustAcquire(t, p, route("T-1", RoleDev, 0)); lease.Account.ID == "vibe_1" {
		t.Error("an account without money was handed out")
	}
}

func TestFailoverWithNothingLeftStillParksTheFailedAccount(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)
	mustAcquire(t, p, route("T-1", RoleOrchestrator, 0))
	mustAcquire(t, p, route("T-2", RoleOrchestrator, 0))

	_, err := p.FailoverAccount("agentrun_1", route("T-1", RoleOrchestrator, 0), clock.now().Add(time.Hour), "429")
	if !errors.Is(err, ErrNoAccountAvailable) {
		t.Fatalf("err = %v, want ErrNoAccountAvailable", err)
	}
	accounts := p.ListAccounts()
	if accounts[1].State != StateCooldown || accounts[1].InFlight != 0 {
		t.Errorf("agentrun_1 = state %s, in flight %d; want cooldown and freed", accounts[1].State, accounts[1].InFlight)
	}
	if _, err := p.FailoverAccount("agentrun_1", route("T-1", RoleDev, 0), clock.now().Add(-time.Second), "x"); !errors.Is(err, ErrInvalidCooldown) {
		t.Errorf("a cooldown in the past: err = %v", err)
	}
}

func TestLeasesAreTrackedAndReleasedSafely(t *testing.T) {
	clock := newClock()
	p := openAccounts(t, t.TempDir(), clock)

	lease := mustAcquire(t, p, route("T-1", RoleDev, 0))
	if _, err := p.AcquireAccount(route("T-1", RoleDev, 0)); err == nil {
		t.Error("a ticket must not hold two accounts")
	}
	if _, err := p.AcquireAccount(Route{Role: RoleDev}); err == nil {
		t.Error("a route without a ticket id should be refused")
	}

	clock.advance(time.Minute)
	mustAcquire(t, p, route("T-2", RoleOrchestrator, 0))
	routes := p.ActiveRoutes()
	if len(routes) != 2 || routes[0].TicketID != "T-1" || routes[0].Tier != TierVolume || routes[1].Tier != TierBrain {
		t.Errorf("active routes = %+v", routes)
	}

	for i := 0; i < 2; i++ { // releasing twice is harmless
		if err := p.ReleaseAccount(lease.Account.ID, "T-1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := p.ListAccounts()[0].InFlight; got != 0 {
		t.Errorf("in flight = %d, want 0", got)
	}
	if err := p.ReleaseAccount("ghost", "T-1"); !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("err = %v", err)
	}
}

func TestCooldownSurvivesARestart(t *testing.T) {
	dir, clock := t.TempDir(), newClock()
	first := openAccounts(t, dir, clock)
	mustAcquire(t, first, route("T-1", RoleDev, 0))
	if _, err := first.FailoverAccount("vibe_1", route("T-1", RoleDev, 0), clock.now().Add(time.Hour), "429"); err != nil {
		t.Fatal(err)
	}
	first.Close()

	again := openAccounts(t, dir, clock)
	if got := again.ListAccounts()[0]; got.State != StateCooldown || got.CooldownReason != "429" {
		t.Errorf("after restart vibe_1 = %s (%s), want it still resting", got.State, got.CooldownReason)
	}
}

func TestPoolWithoutAccountsStillWorks(t *testing.T) {
	r, _ := testRegistry(t)
	if got := r.ListAccounts(); got != nil {
		t.Errorf("accounts = %v, want none", got)
	}
	if _, err := r.AcquireAccount(route("T-1", RoleDev, 0)); !errors.Is(err, ErrNoAccountAvailable) {
		t.Errorf("err = %v, want ErrNoAccountAvailable", err)
	}
}

func TestInMemoryPoolKeepsAnInMemoryLedger(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/seats.yaml"
	if err := writeFile(path, accountsRoster); err != nil {
		t.Fatal(err)
	}
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	res, err := p.Reserve("vibe_1", "T", TierVolume, 20000, 0)
	if err != nil {
		t.Fatal(err)
	}
	res.Settle(Usage{PromptTokens: 20000})
	if got := p.ListAccounts()[0].SpentTodayUSD; got != 0.02 {
		t.Errorf("spent = %v, want 0.02", got)
	}
}

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o644) }
