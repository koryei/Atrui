package main

import (
	"context"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/notify"
)

func TestTwoEnvironmentFailuresInARowHoldTheProject(t *testing.T) {
	var h projectHold
	if h.failedHere("npm test (exit code 127)") {
		t.Fatal("one failure must not hold the project")
	}
	if !h.failedHere("npm test (exit code 127)") || h.holding() == "" {
		t.Fatal("the second identical failure should hold it")
	}
	if !h.release() || h.holding() != "" {
		t.Error("a person's reply should release it")
	}
}

func TestADifferentCauseOrASuccessStartsTheCountAgain(t *testing.T) {
	var h projectHold
	h.failedHere("npm test (exit code 127)")
	if h.failedHere("pnpm install (exit code 127)") {
		t.Fatal("a different cause counted as a repeat")
	}
	h.worked()
	if h.failedHere("pnpm install (exit code 127)") {
		t.Fatal("a success in between must reset the count")
	}
}

// Three tasks on a computer with no Node: the first two prove it, so the third
// never starts and no money is spent on it.
func TestAProjectWhoseComputerCannotTestStopsStartingTasks(t *testing.T) {
	var tickets []blackboard.Ticket
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		tk := scopedTicket(id)
		tk.AcceptanceCmd = "echo 'sh: npm: not found' >&2; exit 127"
		tickets = append(tickets, tk)
	}
	f := newAccountSwarm(t, tickets...)
	f.run()

	third := f.ticket("T-3")
	if third.Status != blackboard.StatusTodo || third.Attempts != 0 {
		t.Fatalf("T-3 is %s after %d tries, want untouched", third.Status, third.Attempts)
	}
	held := false
	for _, a := range f.notifier.alerts {
		held = held || strings.Contains(a.Message, "No new tasks will start")
	}
	if !held {
		t.Errorf("a person should be told: %+v", f.notifier.alerts)
	}

	f.o.applyReply(context.Background(), "T-2", notify.Reply{Text: "installed node, resume"})
	if f.o.hold.holding() != "" {
		t.Error("the reply should have released the workers")
	}
}
