package tui

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/web"
)

// waiting is a status with one goal that stopped and is waiting for a person,
// which is the state the screen used to show as a bare red mark.
func waiting() web.Status {
	st := sample()
	st.Threads = []web.ThreadView{
		{
			ID: "g7", Title: "Fix the existing failing unit tests", Project: "shop",
			State: "needs you", Wave: 3,
			Progress: "Wave 3 · 3 tasks merged · Stopped: wave 3 built nothing",
			NeedsYou: "wave 3 built nothing; every task of it got stuck",
			Checks:   []string{"pay with a real card"},
			Tasks: []web.TaskView{
				{ID: "T-1", Title: "Repair the length assertion", State: "stuck", Note: "the same check failed twice in a row"},
			},
		},
	}
	return st
}

// The complaint this card answers: a goal said it needed a person and never
// said what for. The card names the goal, says why it stopped, and offers the
// three things that can be done about it.
func TestTheCardSaysWhatAWaitingGoalNeeds(t *testing.T) {
	m := loaded(t, &fakeSource{status: waiting()}).(model)
	view := m.needsView(100, 20)
	for _, want := range []string{
		"Needs you",
		"Fix the existing failing unit tests",
		"wave 3 built nothing; every task of it got stuck",
		"Only you can check: pay with a real card",
		"retry the stuck task",
		"skip it and carry on",
		"cancel the goal",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("the card does not show %q:\n%s", want, view)
		}
	}
}

// A goal that is merely working is not asking anything, so no card is drawn.
func TestNoCardWhenNothingIsWaiting(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	if view := m.needsView(100, 20); view != "" {
		t.Fatalf("a card was drawn with nothing waiting:\n%s", view)
	}
}

// A goal marked "needs you" with no reason is the bug this change exists to
// remove, so the card refuses to draw an empty question rather than showing a
// heading with nothing under it.
func TestNoCardWhenTheReasonIsMissing(t *testing.T) {
	st := waiting()
	st.Threads[0].NeedsYou = ""
	m := loaded(t, &fakeSource{status: st}).(model)
	if view := m.needsView(100, 20); view != "" {
		t.Fatalf("a card was drawn with no reason:\n%s", view)
	}
}

// Pressing a number answers the goal the card is about, by id, so the daemon
// never has to guess which goal was meant.
func TestPressingOneRetriesTheGoalTheCardNames(t *testing.T) {
	src := &fakeSource{status: waiting()}
	m := loaded(t, src).(model)
	next, cmd := key(m, "1")
	if cmd == nil {
		t.Fatal("pressing 1 did not send anything")
	}
	cmd()
	got := next.(model)
	if len(src.submitted) != 1 || src.submitted[0] != "answer g7 retry" {
		t.Fatalf("submitted %v, want the retry for g7", src.submitted)
	}
	if got.needsView(100, 20) != "" {
		t.Errorf("the card stayed up after it was answered:\n%s", got.needsView(100, 20))
	}
}

// The three keys map to the three choices, and nothing else is taken.
func TestTheThreeKeysAreTheThreeChoices(t *testing.T) {
	for _, c := range []struct{ key, want string }{
		{"1", "answer g7 retry"},
		{"2", "answer g7 skip"},
		{"3", "answer g7 cancel"},
	} {
		src := &fakeSource{status: waiting()}
		m := loaded(t, src).(model)
		_, cmd := key(m, c.key)
		if cmd == nil {
			t.Fatalf("key %s did not send anything", c.key)
		}
		cmd()
		if len(src.submitted) != 1 || src.submitted[0] != c.want {
			t.Errorf("key %s submitted %v, want %q", c.key, src.submitted, c.want)
		}
	}
}

// With nothing waiting, the number keys still switch view, which is what they
// did before the card existed.
func TestTheNumberKeysStillSwitchViewWhenNothingIsWaiting(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	next, _ := key(m, "2")
	if got := next.(model); got.view != viewProviders {
		t.Fatalf("key 2 went to view %v, want the providers view", got.view)
	}
}

// The card follows the selection, so moving down the goals list moves the
// question with it.
func TestTheCardFollowsTheSelectedGoal(t *testing.T) {
	st := waiting()
	st.Threads = append(st.Threads, web.ThreadView{ID: "g8", Title: "Speed up search", Project: "shop", State: "done"})
	m := loaded(t, &fakeSource{status: st}).(model)
	if m.needsView(100, 20) == "" {
		t.Fatal("the first goal is waiting but no card was drawn")
	}
	next, _ := key(m, "down")
	if got := next.(model); got.needsView(100, 20) != "" {
		t.Fatalf("the card stayed up on a finished goal:\n%s", got.needsView(100, 20))
	}
}

// A long reason is wrapped rather than cut, because the sentence is the whole
// point of the card.
func TestALongReasonIsWrappedNotCut(t *testing.T) {
	st := waiting()
	st.Threads[0].NeedsYou = "The same check failed in two tries in a row (exit status 1: login.go:42: undefined: Check), so a third try without a new idea would fail the same way."
	m := loaded(t, &fakeSource{status: st}).(model)
	view := m.needsView(80, 20)
	if !strings.Contains(view, "The same check failed") {
		t.Fatalf("the reason is missing:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("a line is wider than the card: %q", line)
		}
	}
}
