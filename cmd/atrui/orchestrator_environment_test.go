package main

import (
	"path/filepath"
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

// An ordinary failing test is the agent's problem and still gets its retries,
// as long as each try fails in a new way.
func TestAFailingTestIsStillRetried(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "count")
	tk := devTicket("T-1", "out.txt")
	// Each run prints a different test name: the digits of a counter, as letters.
	tk.AcceptanceCmd = "echo x >> '" + counter + "'; echo \"FAIL: Test$(wc -c < '" + counter + "' | tr -d ' ' | tr 0-9 a-j)\" >&2; exit 1"
	f := newSwarm(t, tk)
	f.run()

	if got := f.ticket("T-1"); got.Attempts != blackboard.MaxAttempts {
		t.Errorf("ticket was tried %d times, want %d", got.Attempts, blackboard.MaxAttempts)
	}
}

// The same test failing twice means a third try would fail the same way: the
// ticket is blocked at once and a person is told.
func TestTheSameFailingTestTwiceStopsTheRetries(t *testing.T) {
	tk := devTicket("T-1", "out.txt")
	tk.AcceptanceCmd = "echo 'FAIL: TestSomething' >&2; exit 1"
	f := newSwarm(t, tk)
	f.run()

	got := f.ticket("T-1")
	if got.Attempts != 2 || got.Status != blackboard.StatusBlocked {
		t.Fatalf("ticket tried %d times and is %s, want blocked after 2", got.Attempts, got.Status)
	}
	if !strings.Contains(got.Note, "same check failed in two tries") {
		t.Errorf("note = %q", got.Note)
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
