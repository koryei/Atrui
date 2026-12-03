package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

func TestOutageRestGrowsAndIsCapped(t *testing.T) {
	o := &orchestrator{cfg: orchestratorConfig{}.withDefaults()}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for i, w := range want {
		if got := o.outageCooldown(i+1, 0); got != w {
			t.Errorf("rest after outage %d in a row = %v, want %v", i+1, got, w)
		}
	}
	if got := o.outageCooldown(1, 5*time.Minute); got != 5*time.Minute {
		t.Errorf("rest = %v, want the 5 minutes AgentRun asked for", got)
	}
	if got := o.outageCooldown(100, 0); got != maxOutageCooldown {
		t.Errorf("rest after a very long outage = %v, want the cap %v", got, maxOutageCooldown)
	}
}

func TestOutageCountsPerAccountAndStartsOverAfterASuccess(t *testing.T) {
	var tr outageTracker
	if a, b := tr.another("x"), tr.another("x"); a != 1 || b != 2 {
		t.Errorf("outages in a row = %d then %d, want 1 then 2", a, b)
	}
	if got := tr.another("y"); got != 1 {
		t.Errorf("another account's count = %d, want it to start at 1", got)
	}
	tr.recovered("x")
	if got := tr.another("x"); got != 1 {
		t.Errorf("count after a recovery = %d, want it to start over at 1", got)
	}
}

func setUpAgentRunSwarm(t *testing.T, downKey string) (*fakeAgentRunService, *swarmFixture) {
	t.Helper()
	service := newFakeAgentRunService(t, "", map[string]string{"T-1.txt": "done\n"})
	service.downKey = downKey
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}
	f := newSwarmWith(t, agentRunRoster(), scopedTicket("T-1"))
	f.o.agents = harness.New()
	return service, f
}

// A 503 that outlasts the adapter's repeats is the service's trouble, not the
// ticket's: the next account takes the ticket and the first one rests.
func TestAnOutageOnTheFirstAccountHandsTheTicketToTheNext(t *testing.T) {
	_, f := setUpAgentRunSwarm(t, "key-1")

	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done on another account", got.Status, got.Note)
	}
	if first := f.account("agentrun_1"); first.State != pool.StateCooldown {
		t.Errorf("agentrun_1 is %s, want it resting after the outage", first.State)
	}
}

// When every account is unavailable the ticket waits on the queue; it is not
// failed, and it is not blocked for a human.
func TestAnOutageEverywhereLeavesTheTicketWaitingNotFailed(t *testing.T) {
	_, f := setUpAgentRunSwarm(t, "*")

	// The orchestrator keeps waiting for a resting account to wake up, so let
	// it try for a few seconds and then stop it, as Ctrl-C would.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	must(t, f.o.Run(ctx))

	got := f.ticket("T-1")
	if got.Status == blackboard.StatusDone || got.Status == blackboard.StatusBlocked {
		t.Fatalf("ticket is %s (%s), want it waiting for AgentRun to come back", got.Status, got.Note)
	}
	if got.Attempts != 0 {
		t.Errorf("the ticket lost %d attempt(s) to the outage, want none", got.Attempts)
	}
}
