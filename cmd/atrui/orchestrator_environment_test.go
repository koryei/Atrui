package main

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/notify"
)

// A test command that is not installed on this computer fails the same way for
// every attempt, so the ticket must stop after one try instead of spending
// three paid runs on it.
func TestAMissingTestProgramBlocksTheTicketAfterOneTry(t *testing.T) {
	tk := devTicket("T-1", "out.txt")
	tk.AcceptanceCmd = "atrui-no-such-program-installed"
	f := newSwarm(t, tk)
	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusBlocked || got.Attempts != 1 {
		t.Fatalf("ticket is %s after %d attempts, want blocked after 1", got.Status, got.Attempts)
	}
	if len(f.agent.calls) != 1 {
		t.Errorf("the agent ran %d times, want 1", len(f.agent.calls))
	}
	alerts := f.notifier.alertsOf(notify.KindTicketFailed)
	if len(alerts) != 1 || !strings.Contains(alerts[0].Message, "could not run the tests") {
		t.Errorf("alerts = %+v, want one that says this computer could not run the tests", alerts)
	}
	if !strings.Contains(alerts[0].Message, `reply "retry"`) {
		t.Errorf("the alert should say how to continue: %q", alerts[0].Message)
	}
}

// An ordinary failing test is the agent's problem and still gets its retries.
func TestAFailingTestIsStillRetried(t *testing.T) {
	tk := devTicket("T-1", "out.txt")
	tk.AcceptanceCmd = "echo 'FAIL: TestSomething' >&2; exit 1"
	f := newSwarm(t, tk)
	f.run()

	if got := f.ticket("T-1"); got.Attempts != blackboard.MaxAttempts {
		t.Errorf("ticket was tried %d times, want %d", got.Attempts, blackboard.MaxAttempts)
	}
}

func TestTheFailureLineNamesWhatTheCommandPrinted(t *testing.T) {
	err := describeMergeError(&blackboard.AcceptanceError{
		Cmd: "npm test --silent", ExitCode: 1, Output: "starting\n  FAIL  src/a.test.ts > adds\n",
	})
	first, _, _ := strings.Cut(err.Error(), "\n")
	if !strings.Contains(first, "FAIL  src/a.test.ts > adds") {
		t.Errorf("first line %q should carry the last line of output, since the feed shows only that", first)
	}
}
