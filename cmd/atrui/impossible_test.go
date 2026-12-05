package main

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
)

// The Remy overnight run: the agent wrote nothing and said it could not verify
// a live delivery. Atrui used to send it back twice more at $1.00 held each.
func TestAnAgentThatSaysItCannotDoTheTaskIsNotAskedAgain(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: true, Summary: "AgentRun finished the ticket: 0 file(s) written. I couldn't verify a live delivery from a real outside service in this environment."}, nil
	}
	f.run()

	got := f.ticket("T-1")
	if got.Attempts != 1 || got.Status != blackboard.StatusBlocked {
		t.Fatalf("ticket was tried %d times and is %s, want one try and blocked", got.Attempts, got.Status)
	}
	if !strings.Contains(got.Note, "cannot do this task here") || !strings.Contains(got.Note, "live delivery") {
		t.Errorf("note = %q, want the agent's own words and the reason", got.Note)
	}
	if len(f.notifier.alerts) == 0 {
		t.Error("a person should be told")
	}
}

// An empty result with no refusal may just be a bad run, so it keeps its retries.
func TestAnEmptyResultWithoutARefusalIsStillRetried(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: true, Summary: "AgentRun finished the ticket: 0 file(s) written. All done."}, nil
	}
	f.run()

	if got := f.ticket("T-1"); got.Attempts != blackboard.MaxAttempts {
		t.Errorf("ticket was tried %d times, want %d", got.Attempts, blackboard.MaxAttempts)
	}
}
