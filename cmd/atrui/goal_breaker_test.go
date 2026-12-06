package main

import (
	"context"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
)

func TestTwoOfTheFirstThreeFailingAlikeTrips(t *testing.T) {
	var b goalBreaker
	if trip, _ := b.record("g", "T-1", "impossible_task"); trip {
		t.Fatal("one failure must not trip it")
	}
	if trip, _ := b.record("g", "T-2", ""); trip {
		t.Fatal("a merge must not trip it")
	}
	if trip, way := b.record("g", "T-3", "impossible_task"); !trip || way != "impossible_task" {
		t.Fatalf("trip=%v way=%q, want the second like failure to trip it", trip, way)
	}
	if trip, _ := b.record("g", "T-4", "impossible_task"); trip {
		t.Error("it trips once")
	}
}

func TestDifferentFailuresAndGlitchesDoNotTrip(t *testing.T) {
	var b goalBreaker
	for i, way := range []string{"impossible_task", "test_repeat", ""} {
		if trip, _ := b.record("g", string(rune('a'+i)), way); trip {
			t.Fatalf("%q tripped it", way)
		}
	}
	var c goalBreaker
	for _, id := range []string{"a", "b", "c"} {
		if trip, _ := c.record("g", id, ""); trip { // transient failures have no way
			t.Fatal("glitches must never match each other")
		}
	}
}

func TestOnlyTheFirstThreeTasksAreWatchedAndEachCountsOnce(t *testing.T) {
	var b goalBreaker
	b.record("g", "T-1", "")
	b.record("g", "T-1", "env_error") // the same task again does not count
	b.record("g", "T-2", "")
	b.record("g", "T-3", "")
	if trip, _ := b.record("g", "T-4", "env_error"); trip {
		t.Fatal("a fourth task is outside the window")
	}
	if trip, _ := b.record("g", "T-5", "env_error"); trip {
		t.Fatal("a fifth task is outside the window")
	}
}

func TestGoalsAreWatchedSeparately(t *testing.T) {
	var b goalBreaker
	b.record("g1", "T-1", "env_error")
	if trip, _ := b.record("g2", "T-2", "env_error"); trip {
		t.Fatal("another goal's failure counted")
	}
}

// The Remy case again: the first two tasks hit the same wall, so the third
// waits for a person instead of running into it.
func TestTheRestOfAGoalWaitsWhenTheFirstTasksFailAlike(t *testing.T) {
	var tickets []blackboard.Ticket
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		tk := scopedTicket(id)
		tk.Thread = "g1"
		tickets = append(tickets, tk)
	}
	f := newAccountSwarm(t, tickets...)
	f.o.repo = f.repo
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "Goal", State: goalPlanned}))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: true, Summary: refusal}, nil
	}
	f.run()

	if calls := len(f.agent.calls); calls != 2 {
		t.Errorf("the agent ran %d times, want 2: the third task should have been held back", calls)
	}
	third := f.ticket("T-3")
	if third.Status != blackboard.StatusBlocked || !strings.HasPrefix(third.Note, pausedNote) || third.Attempts != 0 {
		t.Fatalf("T-3 is %s (%q) after %d tries, want paused and untouched", third.Status, third.Note, third.Attempts)
	}
	paused := false
	for _, a := range f.notifier.alerts {
		paused = paused || strings.Contains(a.Message, "paused")
	}
	if !paused {
		t.Errorf("a person should be told: %+v", f.notifier.alerts)
	}

	f.o.applyReply(context.Background(), "T-2", notify.Reply{Text: "ok, resume"})

	if got := f.ticket("T-3"); got.Status != blackboard.StatusTodo {
		t.Errorf("after \"resume\" T-3 is %s, want todo", got.Status)
	}
	if got := f.ticket("T-1"); got.Status != blackboard.StatusBlocked {
		t.Errorf("resume must not touch tasks that failed: T-1 is %s", got.Status)
	}
}
