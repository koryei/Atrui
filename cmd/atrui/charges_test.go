package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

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
