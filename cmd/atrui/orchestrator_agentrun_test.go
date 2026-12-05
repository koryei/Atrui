package main

import (
	"fmt"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

func setAgentRunEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AGENTRUN_BASE_URL", "https://api.agentrun.test/v2")
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}
}

func TestCredentialsForAnAgentRunAccountUseVendorModelsAndItsOwnKey(t *testing.T) {
	setAgentRunEnv(t)
	roster, err := pool.Load("../../swarm/seats.yaml")
	must(t, err)
	defer roster.Close()

	byID := map[string]pool.Account{}
	for _, a := range roster.ListAccounts() {
		byID[a.ID] = a
	}
	cases := []struct {
		account string
		tier    pool.Tier
		model   string
	}{
		{"agentrun_1", pool.TierVolume, "particle/particle-1"},
		{"agentrun_1", pool.TierBrain, "openai/gpt-6.2-sol"},
		{"agentrun_6", pool.TierBrain, "openai/gpt-6.2-sol"},
		{"agentrun_6", pool.TierAstra, "openai/gpt-6.2-astra"},
	}
	for _, c := range cases {
		creds, err := credentialsFor(byID[c.account], c.tier)
		if err != nil {
			t.Fatal(err)
		}
		wantKey := "key-" + c.account[len("agentrun_"):]
		if creds.Endpoint != "https://api.agentrun.test/v2" || creds.Model != c.model || creds.APIKey != wantKey {
			t.Errorf("%s/%s = %+v, want model %s and key %s", c.account, c.tier, creds, c.model, wantKey)
		}
	}
}

// An agentrun account is run through the AgentRun adapter, with one spending cap
// for the whole run and no per-request meter; the cap is the tier's run_cap_usd.
func TestAgentRunAccountsGetARunMeterAndTheTiersRunCap(t *testing.T) {
	setAgentRunEnv(t)
	retried := scopedTicket("T-2")
	retried.Attempts = 1 // a ticket that failed once goes to the brain tier
	f := newSwarmWith(t, agentRunRoster(), scopedTicket("T-1"), retried)
	f.agent.act = writesItsScope
	f.o.cfg.Workers = 1

	f.run()

	for _, id := range []string{"T-1", "T-2"} {
		if got := f.ticket(id); got.Status != blackboard.StatusDone {
			t.Fatalf("ticket %s is %s (%s), want done", id, got.Status, got.Note)
		}
	}
	wantCap := map[string]float64{"T-1": 0.10, "T-2": 1.00}
	wantModel := map[string]string{"T-1": "particle/particle-1", "T-2": "openai/gpt-6.2-sol"}
	for _, req := range f.agent.calls {
		if req.Agent != harness.AgentAgentRun || req.RunMeter == nil || req.Meter != nil {
			t.Errorf("%s: agent = %q, run meter set = %v, request meter set = %v; want an AgentRun run paid as a whole",
				req.TicketID, req.Agent, req.RunMeter != nil, req.Meter != nil)
		}
		if req.Limits.MaxCostUSD != wantCap[req.TicketID] {
			t.Errorf("%s: cost cap = %v, want %v", req.TicketID, req.Limits.MaxCostUSD, wantCap[req.TicketID])
		}
		if req.Model != wantModel[req.TicketID] {
			t.Errorf("%s: model = %q, want %q", req.TicketID, req.Model, wantModel[req.TicketID])
		}
	}
}

// The run meter pays through the real ledger: the cap is set aside, the exact
// cost replaces it, and a cancelled run leaves nothing behind.
func TestRunMeterPaysThroughTheLedger(t *testing.T) {
	setAgentRunEnv(t)
	roster, err := pool.Load("../../swarm/seats.yaml")
	must(t, err)
	defer roster.Close()
	meter := ledgerRunMeter{ledger: roster, accountID: "agentrun_1", ticketID: "T-1", tier: pool.TierVolume}
	spent := func() float64 { return accountByID(t, roster, "agentrun_1").SpentTodayUSD }

	cancelled, err := meter.ReserveRun(0.10, 0.02)
	must(t, err)
	if cancelled.MaxCostUSD() != 0.10 {
		t.Errorf("granted %v, want 0.10", cancelled.MaxCostUSD())
	}
	cancelled.Cancel()
	if spent() != 0 {
		t.Errorf("a cancelled run left $%v booked", spent())
	}

	run, err := meter.ReserveRun(0.10, 0.02)
	must(t, err)
	cost, err := run.SettleRun(0.0123, harness.Usage{PromptTokens: 100, CompletionTokens: 10})
	must(t, err)
	if cost != 0.0123 || spent() != 0.0123 {
		t.Errorf("cost = %v, spent today = %v, want both 0.0123", cost, spent())
	}

	// The tier's own $1.00 day is nearly used up by now; ask for more than is left.
	for {
		r, err := meter.ReserveRun(0.10, 0.02)
		if err != nil {
			if err != harness.ErrBudgetExhausted {
				t.Fatalf("err = %v, want harness.ErrBudgetExhausted", err)
			}
			break
		}
		if _, err := r.SettleRun(r.MaxCostUSD(), harness.Usage{}); err != nil {
			t.Fatal(err)
		}
	}
	if got := spent(); got > 1.00+1e-9 {
		t.Errorf("spent $%v on a tier whose day is $1.00", got)
	}
}

func accountByID(t *testing.T, p pool.Pool, id string) pool.Account {
	t.Helper()
	for _, a := range p.ListAccounts() {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no account %s", id)
	return pool.Account{}
}
