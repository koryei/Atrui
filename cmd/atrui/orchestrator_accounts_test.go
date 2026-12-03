package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/pool"
)

// accountSwarmRoster: one cheap account that serves only the volume tier, and
// two accounts that serve both tiers. Every account takes one ticket at a time,
// which makes "who got the ticket" easy to read. The model names tell the
// accounts and tiers apart in the requests the fake agent sees.
const accountSwarmRoster = `
accounts:
  - id: vibe_1
    provider_type: openai_compatible
    base_url: https://vibe.example.test/v1
    api_key_env: VIBE_API_KEY
    tier: tier1_particle
    model: cheap-model
    prices: { input_per_mtok: 1, output_per_mtok: 2 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 1
    total_budget_usd: 10
  - id: agentrun_1
    provider_type: openai_compatible
    base_url: https://agentrun.example.test/v1
    api_key_env: AGENTRUN_API_KEY_1
    tiers:
      tier1_particle: { model: volume-1, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:  { model: brain-1,  prices: { input_per_mtok: 5, output_per_mtok: 10 } }
    priority: 2
    max_concurrent: 1
    daily_budget_usd: 1
    total_budget_usd: 10
  - id: agentrun_2
    provider_type: openai_compatible
    base_url: https://agentrun.example.test/v1
    api_key_env: AGENTRUN_API_KEY_2
    tiers:
      tier1_particle: { model: volume-2, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:  { model: brain-2,  prices: { input_per_mtok: 5, output_per_mtok: 10 } }
    priority: 2
    max_concurrent: 1
    daily_budget_usd: 1
    total_budget_usd: 10
`

func newAccountSwarm(t *testing.T, tickets ...blackboard.Ticket) *swarmFixture {
	t.Helper()
	t.Setenv("VIBE_API_KEY", "key-vibe")
	t.Setenv("AGENTRUN_API_KEY_1", "key-agentrun-1")
	t.Setenv("AGENTRUN_API_KEY_2", "key-agentrun-2")
	f := newSwarmWith(t, accountSwarmRoster, tickets...)
	f.agent.act = writesItsScope
	return f
}

// scopedTicket is a dev ticket that owns one file named after itself.
func scopedTicket(id string) blackboard.Ticket {
	tk := devTicket(id, id+".txt")
	tk.AcceptanceCmd = "test -f " + id + ".txt"
	return tk
}

// writesItsScope is an agent that does its job: it creates the file its ticket owns.
func writesItsScope(_ int, req harness.Request) (harness.Result, error) {
	err := os.WriteFile(filepath.Join(req.WorkDir, req.FileScope[0]), []byte("done\n"), 0o644)
	return harness.Result{Success: err == nil, Summary: "finished"}, err
}

// modelsUsed lists the model of every request, in call order.
func (f *fakeAgent) modelsUsed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var models []string
	for _, c := range f.calls {
		models = append(models, c.Model)
	}
	return models
}

func (f *swarmFixture) account(id string) pool.Account {
	f.t.Helper()
	for _, a := range f.pool.ListAccounts() {
		if a.ID == id {
			return a
		}
	}
	f.t.Fatalf("no account %s", id)
	return pool.Account{}
}

func TestRoutineTicketRunsOnTheCheapAccountThroughTheGateway(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	if models := f.agent.modelsUsed(); !slices.Equal(models, []string{"cheap-model"}) {
		t.Fatalf("models used = %v, want only the cheap account's model", models)
	}

	req := f.agent.calls[0]
	if req.Agent != harness.AgentGateway || req.Endpoint != "https://vibe.example.test/v1" || req.APIKey != "key-vibe" {
		t.Errorf("request = %+v, want a gateway run against the cheap account", req)
	}
	if req.Meter == nil {
		t.Error("every run must be metered, or spending would go uncounted")
	}
	if !slices.Equal(req.FileScope, []string{"T-1.txt"}) || req.Check != "test -f T-1.txt" {
		t.Errorf("scope %v, check %q; the agent must see only its ticket's files and acceptance command", req.FileScope, req.Check)
	}
	if len(f.pool.ActiveRoutes()) != 0 || f.account("vibe_1").InFlight != 0 {
		t.Error("the account must be handed back when the ticket is over")
	}
}

func TestCheapAccountsAreFilledFirstThenTheWorkSpillsOver(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"), scopedTicket("T-2"), scopedTicket("T-3"))
	f.o.cfg.Workers = 3

	// Hold every run until all three have started, so all three accounts are
	// busy at once and each ticket must land on a different one.
	var started sync.WaitGroup
	started.Add(3)
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		started.Done()
		started.Wait()
		return writesItsScope(n, req)
	}
	f.run()

	models := f.agent.modelsUsed()
	slices.Sort(models)
	if want := []string{"cheap-model", "volume-1", "volume-2"}; !slices.Equal(models, want) {
		t.Errorf("models used = %v, want %v: the cheap account first, then both agentrun accounts", models, want)
	}
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		if got := f.ticket(id); got.Status != blackboard.StatusDone {
			t.Errorf("%s is %s (%s), want done", id, got.Status, got.Note)
		}
	}
}

func TestRetriedTicketMovesUpToTheBrainTier(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			return harness.Result{Summary: "could not do it"}, nil // an ordinary failure
		}
		return writesItsScope(n, req)
	}
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	models := f.agent.modelsUsed()
	if len(models) != 2 || models[0] != "cheap-model" || (models[1] != "brain-1" && models[1] != "brain-2") {
		t.Errorf("models used = %v, want the cheap model first and a brain model on the retry", models)
	}
}

func TestOrchestratorTicketsUseTheBrainTierFromTheStart(t *testing.T) {
	plan := scopedTicket("T-1")
	plan.Role = "orchestrator"
	f := newAccountSwarm(t, plan)
	f.run()

	if models := f.agent.modelsUsed(); len(models) != 1 || (models[0] != "brain-1" && models[0] != "brain-2") {
		t.Errorf("models used = %v, want one brain model", models)
	}
}

func TestRateLimitedAccountRestsAndTheTicketContinuesOnTheNextOne(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			return harness.Result{RateLimited: true, RetryAfter: 2 * time.Hour, Summary: "429"}, nil
		}
		return writesItsScope(n, req)
	}
	start := time.Now()
	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusDone || got.Attempts != 1 {
		t.Fatalf("ticket is %s after %d attempts (%s), want done on the first (a 429 is not its fault)", got.Status, got.Attempts, got.Note)
	}
	if models := f.agent.modelsUsed(); len(models) != 2 || models[0] != "cheap-model" || models[1] != "volume-1" && models[1] != "volume-2" {
		t.Errorf("models used = %v, want the cheap account, then an agentrun account on the volume tier", models)
	}
	vibe := f.account("vibe_1")
	if vibe.State != pool.StateCooldown || vibe.CooldownUntil.Before(start.Add(time.Hour)) {
		t.Errorf("vibe_1 is %s until %s, want cooldown for about the 2 hours the provider asked", vibe.State, vibe.CooldownUntil)
	}
	if len(f.notifier.alertsOf(notify.KindTicketFailed)) != 0 {
		t.Error("a rate limit must never page a human")
	}
}

func TestAccountOutOfDailyBudgetIsPausedAndTheTicketMovesOn(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			return harness.Result{BudgetExhausted: true, Summary: "no budget left"}, nil
		}
		return writesItsScope(n, req)
	}
	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusDone || got.Attempts != 1 {
		t.Fatalf("ticket is %s after %d attempts (%s), want done on the first", got.Status, got.Attempts, got.Note)
	}
	// The pause lasts until the next UTC day; the pool tests cover when it ends.
	if vibe := f.account("vibe_1"); vibe.State != pool.StateBudgetPaused {
		t.Errorf("vibe_1 is %s, want budget_paused", vibe.State)
	}
}

func TestSafetyLimitsAreSharedAcrossAccountSwitches(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			// 5 requests and 30 cents on the first account, then a 429.
			return harness.Result{RateLimited: true, Turns: 5, CostUSD: 0.30}, nil
		}
		return writesItsScope(n, req)
	}
	f.run()

	second := f.agent.calls[1].Limits
	if second.MaxTurns != harness.DefaultLimits.MaxTurns-5 {
		t.Errorf("turn allowance after the switch = %d, want %d", second.MaxTurns, harness.DefaultLimits.MaxTurns-5)
	}
	if want := harness.DefaultLimits.MaxCostUSD - 0.30; second.MaxCostUSD < want-1e-9 || second.MaxCostUSD > want+1e-9 {
		t.Errorf("money allowance after the switch = %v, want %v: switching accounts must not refill it", second.MaxCostUSD, want)
	}
}

func TestRunawayRunIsStoppedAlertedAndEventuallyBlocked(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Tripped: "turns", Turns: 13, CostUSD: 0.05, Summary: "stopped"}, nil
	}
	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusBlocked || got.Attempts != blackboard.MaxAttempts {
		t.Errorf("ticket is %s after %d attempts, want blocked after %d: a runaway counts as a failed attempt", got.Status, got.Attempts, blackboard.MaxAttempts)
	}
	runaways := f.notifier.alertsOf(notify.KindRunaway)
	if len(runaways) != blackboard.MaxAttempts || runaways[0].TicketID != "T-1" {
		t.Errorf("runaway alerts = %+v, want one per stopped run", runaways)
	}
	if len(f.notifier.alertsOf(notify.KindTicketFailed)) != 1 {
		t.Error("a human should also be asked once the ticket is blocked")
	}
}

func TestRunWithNothingLeftOfItsAllowanceIsStoppedBeforeAnotherRequest(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			// The whole allowance is spent, and then the account hits a 429.
			return harness.Result{RateLimited: true, Turns: 3, CostUSD: harness.DefaultLimits.MaxCostUSD}, nil
		}
		return writesItsScope(n, req)
	}
	f.run()

	// Had the run been allowed to carry on after switching accounts, it would
	// have finished on its first attempt. Instead the safety limit failed that
	// attempt, and the ticket succeeded on its retry (which uses the brain tier).
	got := f.ticket("T-1")
	if got.Status != blackboard.StatusDone || got.Attempts != 2 {
		t.Fatalf("ticket is %s after %d attempts (%s), want done on the second", got.Status, got.Attempts, got.Note)
	}
	models := f.agent.modelsUsed()
	if len(models) != 2 || models[1] != "brain-1" && models[1] != "brain-2" {
		t.Errorf("models used = %v, want a brain model for the retry only", models)
	}
	if runaways := f.notifier.alertsOf(notify.KindRunaway); len(runaways) != 1 {
		t.Errorf("runaway alerts = %d, want 1", len(runaways))
	}
}

func TestStalledBrainTicketDoesNotBlockCheapTicketsBehindIt(t *testing.T) {
	planning := scopedTicket("T-1")
	planning.Role = "orchestrator" // may only use the brain tier
	f := newAccountSwarm(t, planning, scopedTicket("T-2"))

	// Put both brain-capable accounts out of reach: one resting, one busy.
	route := pool.Route{TicketID: "held", Role: pool.RoleOrchestrator}
	lease, err := f.pool.AcquireAccount(route)
	must(t, err)
	held, err := f.pool.FailoverAccount(lease.Account.ID, route, time.Now().Add(time.Hour), "test")
	must(t, err)
	t.Cleanup(func() { f.pool.ReleaseAccount(held.Account.ID, "held") })

	f.o.cfg.Drain = false
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()

	waitFor(t, "T-2 to finish", func() bool { return f.ticket("T-2").Status == blackboard.StatusDone })
	cancel()
	must(t, <-done)

	if got := f.ticket("T-1"); got.Status != blackboard.StatusTodo || got.Attempts != 0 {
		t.Errorf("T-1 is %s after %d attempts, want it left alone in todo", got.Status, got.Attempts)
	}
	if models := f.agent.modelsUsed(); !slices.Equal(models, []string{"cheap-model"}) {
		t.Errorf("models used = %v, want only T-2's cheap run", models)
	}
}

func TestAllWorkersShareOneTestGate(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"), scopedTicket("T-2"), scopedTicket("T-3"))
	f.o.cfg.Workers = 3
	gate, err := newTestGate(1) // only one test may run at a time
	must(t, err)
	f.o.testGate = gate

	// Each fake agent "runs its check" through the gate it was handed, the way
	// the real run_check tool does, and notes how many checks overlapped.
	var running, peak atomic.Int32
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if req.TestGate == nil {
			t.Error("the request carries no test gate")
			return writesItsScope(n, req)
		}
		release, err := req.TestGate.Acquire(context.Background())
		if err != nil {
			return harness.Result{}, err
		}
		now := running.Add(1)
		if now > peak.Load() {
			peak.Store(now)
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		release()
		return writesItsScope(n, req)
	}
	f.run()

	if got := peak.Load(); got != 1 {
		t.Errorf("%d checks overlapped, want 1: the workers must share one gate", got)
	}
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		if got := f.ticket(id); got.Status != blackboard.StatusDone {
			t.Errorf("%s is %s (%s), want done", id, got.Status, got.Note)
		}
	}
}
