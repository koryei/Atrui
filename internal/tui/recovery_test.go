package tui

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/web"
)

// failingTests is a status with a goal that could not start because the
// project's own tests already fail.
func failingTests(build string) web.Status {
	st := sample()
	st.Recovery = &web.RecoveryView{
		Goal:     "g9",
		Project:  "shop",
		Message:  "The project's own tests already fail before any change, so nothing was started.",
		Detail:   "--- FAIL: TestLogin",
		BuildCmd: build,
	}
	return st
}

// The card appears on its own when a goal could not start, because a person who
// has just been told nothing was started needs the way out in front of them.
func TestTheRecoveryCardAppearsOnItsOwn(t *testing.T) {
	m := loaded(t, &fakeSource{status: failingTests("go build ./...")})
	got := m.(model)
	if got.pop.kind != popoverRecovery {
		t.Fatalf("the card did not open: %v", got.pop.kind)
	}
	view := got.popoverView(100)
	for _, want := range []string{
		"The project's tests already fail",
		"Fix the failing tests first",
		"Use the build check for this goal",
		"go build ./...",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("the card does not show %q:\n%s", want, view)
		}
	}
}

// The second choice is left out when Atrui could not work out a build check,
// because offering a choice that cannot work is worse than offering one.
func TestTheBuildChoiceIsLeftOutWhenThereIsNoBuildCheck(t *testing.T) {
	m := loaded(t, &fakeSource{status: failingTests("")})
	view := m.(model).popoverView(100)
	if !strings.Contains(view, "Fix the failing tests first") {
		t.Errorf("the repair choice is missing:\n%s", view)
	}
	if strings.Contains(view, "Use the build check") {
		t.Errorf("a build choice was offered with no build command:\n%s", view)
	}
}

// Choosing the repair sends the choice to the daemon, naming the goal.
func TestChoosingTheRepairSendsItToTheDaemon(t *testing.T) {
	src := &fakeSource{status: failingTests("go build ./...")}
	m := loaded(t, src)
	m, cmd := key(m, "enter") // the first row is the repair
	if cmd == nil {
		t.Fatal("enter did not send anything")
	}
	cmd()
	if len(src.submitted) != 1 || src.submitted[0] != "recover g9 fix" {
		t.Errorf("submitted = %q", src.submitted)
	}
	if got := m.(model).pop.kind; got != popoverNone {
		t.Errorf("the card stayed open: %v", got)
	}
}

// Choosing the build check sends the other choice.
func TestChoosingTheBuildCheckSendsItToTheDaemon(t *testing.T) {
	src := &fakeSource{status: failingTests("go build ./...")}
	m := loaded(t, src)
	m, _ = key(m, "down")
	m, cmd := key(m, "enter")
	if cmd == nil {
		t.Fatal("enter did not send anything")
	}
	cmd()
	if len(src.submitted) != 1 || src.submitted[0] != "recover g9 gate" {
		t.Errorf("submitted = %q", src.submitted)
	}
}

// Dismissing the card is a decision, so it does not come back on the next
// refresh. A card that reappears every two seconds is nagging.
func TestDismissingTheCardKeepsItClosed(t *testing.T) {
	src := &fakeSource{status: failingTests("go build ./...")}
	m := loaded(t, src)
	m, _ = key(m, "esc")
	if got := m.(model).pop.kind; got != popoverNone {
		t.Fatalf("esc did not close the card: %v", got)
	}
	// The next snapshot carries the same offer, and it must stay closed.
	m, _ = m.Update(m.(model).fetch()())
	if got := m.(model).pop.kind; got != popoverNone {
		t.Errorf("the card came back after being dismissed: %v", got)
	}
}

// A card never takes over a menu the person is already using.
func TestTheCardWaitsWhileAMenuIsOpen(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "ctrl+p")
	m, _ = m.Update(snapshotMsg{status: failingTests("go build ./...")})
	if got := m.(model).pop.kind; got != popoverProjects {
		t.Errorf("the card took over the open menu: %v", got)
	}
}
