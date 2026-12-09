package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// waitingLedger is a ledger holding runs that wait for their real cost.
type waitingLedger struct {
	pool.Ledger // never called; only Parked and SettleParked are used
	waiting     []pool.ParkedCharge
	settled     map[int64]float64
}

func (l *waitingLedger) Parked() ([]pool.ParkedCharge, error) { return l.waiting, nil }

func (l *waitingLedger) SettleParked(id int64, usd float64) error {
	if l.settled == nil {
		l.settled = map[int64]float64{}
	}
	l.settled[id] = usd
	return nil
}

func chargeFixture(t *testing.T, check chargeChecker) (*chargeReconciler, *waitingLedger, *bytes.Buffer) {
	t.Helper()
	t.Setenv("CHARGE_KEY", "key-1")
	t.Setenv("CHARGE_URL", "https://api.example.test/v2")
	account := pool.Account{
		ID: "agentrun_1", APIKeyEnv: "CHARGE_KEY", BaseURL: "${CHARGE_URL}",
		Tiers: map[pool.Tier]pool.TierModel{pool.TierBrain: {Model: "gpt"}},
	}
	ledger := &waitingLedger{waiting: []pool.ParkedCharge{
		{ID: 7, AccountID: "agentrun_1", TicketID: "T-1", Tier: pool.TierBrain, Ref: "run_a", CapUSD: 1},
	}}
	var out bytes.Buffer
	r := newChargeReconciler(ledger, func() []pool.Account { return []pool.Account{account} }, &out)
	r.check = check
	return r, ledger, &out
}

func TestAWaitingRunIsSettledOnceAgentRunReportsItsCost(t *testing.T) {
	var asked []string
	r, ledger, out := chargeFixture(t, func(_ context.Context, endpoint, key, runID string) (harness.Charge, error) {
		asked = append(asked, endpoint+" "+key+" "+runID)
		return harness.Charge{Final: true, USD: 0.059058}, nil
	})

	n := r.settleAll(t.Context())

	if n != 1 || ledger.settled[7] != 0.059058 {
		t.Errorf("settled %d, ledger = %v, want run 7 settled at 0.059058", n, ledger.settled)
	}
	if len(asked) != 1 || asked[0] != "https://api.example.test/v2 key-1 run_a" {
		t.Errorf("asked = %v, want the account's own address and key used for run_a", asked)
	}
	if !strings.Contains(out.String(), "$0.0591") {
		t.Errorf("log = %q, want the settled cost shown", out.String())
	}
}

func TestARunStillHeldStaysBookedAtItsCap(t *testing.T) {
	r, ledger, _ := chargeFixture(t, func(context.Context, string, string, string) (harness.Charge, error) {
		return harness.Charge{Final: false, Seen: "held"}, nil
	})

	if n := r.settleAll(t.Context()); n != 0 || len(ledger.settled) != 0 {
		t.Errorf("settled %d, ledger = %v, want nothing settled while AgentRun still holds the charge", n, ledger.settled)
	}
}

// An unreachable AgentRun must not lose the run or flood the log: it stays
// booked and the problem is reported once.
func TestAnUnreachableAgentRunIsReportedOnce(t *testing.T) {
	r, ledger, out := chargeFixture(t, func(context.Context, string, string, string) (harness.Charge, error) {
		return harness.Charge{}, errors.New("503 unavailable")
	})

	r.settleAll(t.Context())
	r.settleAll(t.Context())

	if len(ledger.settled) != 0 {
		t.Errorf("ledger = %v, want nothing settled", ledger.settled)
	}
	if got := strings.Count(out.String(), "cannot check the cost of run run_a"); got != 1 {
		t.Errorf("the problem was logged %d times, want once: %q", got, out.String())
	}
}

func TestChargeReconcilerRunStopsBeforeSettleAll(t *testing.T) {
	var inFlight atomic.Int32
	var overlaps atomic.Int32
	started := make(chan struct{})
	var once sync.Once
	r, ledger, _ := chargeFixture(t, func(context.Context, string, string, string) (harness.Charge, error) {
		if inFlight.Add(1) > 1 {
			overlaps.Add(1)
		}
		defer inFlight.Add(-1)
		once.Do(func() { close(started) })
		time.Sleep(30 * time.Millisecond)
		return harness.Charge{Final: true, USD: 0.04}, nil
	})
	r.every = time.Hour

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.run(runCtx)
	}()
	<-started
	cancel()
	<-done

	r.settleAll(context.Background())
	if overlaps.Load() > 0 {
		t.Errorf("settleAll overlapped with charges.run (%d times)", overlaps.Load())
	}
	if ledger.settled[7] != 0.04 {
		t.Errorf("settled = %v, want 0.04", ledger.settled)
	}
}

func TestServeFleetJoinsBackgroundLoopsOnUIShutdown(t *testing.T) {
	f := newSwarm(t)
	git(t, f.repo, "branch", "stage", "main")
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	t.Setenv("ATRUI_BUS_DB", filepath.Join(home, "bus.db"))
	sock := shortSocketPath(t)
	t.Setenv("ATRUI_SOCK", sock)

	a := &app{
		dir: f.repo, pool: f.pool, board: f.board,
		env: f.env, harness: f.agent, notifier: f.notifier,
	}
	opts := fleetOptions{
		addr:  "127.0.0.1:0",
		stage: true,
		ui: func(uiCtx context.Context, fl *fleet, _ io.Writer) error {
			// Wait until the socket server is up so all background loops are running.
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := bus.Call(uiCtx, sock, bus.Request{Op: bus.OpProbe}); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			// Exercise timelineRecorder and swarmTracker while shutting down immediately.
			_, _ = fl.bus.Publish(bus.Event{
				Type:    bus.EventGoalPlanning,
				Project: filepath.Base(f.repo),
				Message: "Test goal",
				Data:    map[string]any{"thread": "g1"},
			})
			time.Sleep(25 * time.Millisecond)
			return nil
		},
	}
	cfg := orchestratorConfig{
		Workers: 1, PollInterval: 10 * time.Millisecond,
		GoalLoopInterval: 10 * time.Millisecond, Logf: t.Logf,
	}
	// Parent ctx stays alive after ui returns, verifying runCtx stops all loops before DBs close.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := serveFleet(ctx, a, f.repo, opts, cfg, io.Discard); err != nil {
		t.Fatalf("serveFleet: %v", err)
	}
}

func TestChargeReconcilerEvictsSettledFromWarned(t *testing.T) {
	fail := true
	r, ledger, _ := chargeFixture(t, func(context.Context, string, string, string) (harness.Charge, error) {
		if fail {
			return harness.Charge{}, errors.New("503 unavailable")
		}
		return harness.Charge{Final: true, USD: 0.03}, nil
	})

	r.settleAll(t.Context())
	if !r.warned["run_a"] {
		t.Fatal("expected run_a in warned after failed check")
	}
	fail = false
	if n := r.settleAll(t.Context()); n != 1 {
		t.Fatalf("settled %d, want 1", n)
	}
	if len(r.warned) != 0 {
		t.Errorf("warned = %v, want empty after settlement", r.warned)
	}

	// Entries no longer in ledger.Parked() are also pruned on the next pass.
	r.warnOnce(ledger.waiting[0], "stale warning")
	ledger.waiting = nil
	r.settleAll(t.Context())
	if len(r.warned) != 0 {
		t.Errorf("warned = %v, want empty once parked charge disappears", r.warned)
	}
}
