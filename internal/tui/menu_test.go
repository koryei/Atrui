package tui

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// rollingSource is a Source that can also undo a goal's commits.
type rollingSource struct {
	fakeSource
	rolledBack []string
}

func (r *rollingSource) RollbackGoal(_ context.Context, goalID, _ string) (string, error) {
	r.rolledBack = append(r.rolledBack, goalID)
	return "Undid 2 commits.", nil
}

// updatingSource is a Source that can also install a newer Atrui.
type updatingSource struct{ fakeSource }

func (updatingSource) UpdateCommand() *exec.Cmd { return exec.Command("true") }

// asModel reaches into the screen's state, which the tests need to check what
// a key actually did.
func asModel(t *testing.T, m tea.Model) model {
	t.Helper()
	mm, ok := m.(model)
	if !ok {
		t.Fatalf("the screen is a %T, not a model", m)
	}
	return mm
}

func TestTheMenuOffersEveryAction(t *testing.T) {
	want := []string{"/new", "/connect", "/projects", "/swarm", "/share", "/budget", "/rollback", "/update"}
	if len(menuItems) != len(want) {
		t.Fatalf("the menu has %d actions, want %d", len(menuItems), len(want))
	}
	for i, name := range want {
		if menuItems[i].name != name {
			t.Errorf("action %d is %q, want %q", i, menuItems[i].name, name)
		}
		if menuItems[i].title == "" || menuItems[i].hint == "" {
			t.Errorf("%s has no title or hint", name)
		}
	}
}

func TestSlashOpensTheCommandMenu(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	if !asModel(t, m).menu.open {
		t.Fatal("/ did not open the command menu")
	}
	view := m.View()
	for _, want := range []string{"Commands", "/new", "Start a new goal", "/update", "esc close"} {
		if !strings.Contains(view, want) {
			t.Errorf("the menu lacks %q:\n%s", want, view)
		}
	}
}

func TestCtrlKOpensTheMenuFromEveryView(t *testing.T) {
	for _, digit := range []string{"1", "2", "3", "4"} {
		m, _ := key(loaded(t, &fakeSource{status: sample()}), digit)
		m, _ = key(m, "ctrl+k")
		if !asModel(t, m).menu.open {
			t.Errorf("ctrl+k did not open the menu on view %s", digit)
		}
	}
}

func TestTypingFiltersTheMenu(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	m = typeText(m, "sh")
	got := asModel(t, m).menu.matches()
	if len(got) != 1 || got[0].name != "/share" {
		t.Fatalf("filtering by \"sh\" left %v, want only /share", got)
	}
	if view := m.View(); strings.Contains(view, "/rollback") {
		t.Errorf("a filtered-out action is still shown:\n%s", view)
	}
}

func TestBackspaceWidensTheFilterAgain(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	m = typeText(m, "sh")
	m, _ = key(m, "backspace")
	if got := asModel(t, m).menu.matches(); len(got) != len(menuItems) {
		t.Errorf("after backspace the menu shows %d actions, want all %d", len(got), len(menuItems))
	}
}

func TestArrowKeysChooseAndEnterRuns(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	m = typeText(m, "swarm")
	m, _ = key(m, "down") // only one match, so the cursor stays put
	m, _ = key(m, "up")
	m, cmd := key(m, "enter")
	if cmd != nil {
		t.Fatal("opening the swarm view should not run a command")
	}
	mm := asModel(t, m)
	if mm.menu.open {
		t.Error("the menu stayed open after a choice")
	}
	if mm.view != viewSwarm {
		t.Errorf("view = %v, want the swarm theater", mm.view)
	}
}

func TestEscClosesTheMenuAndForgetsTheFilter(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	m = typeText(m, "sh")
	m, _ = key(m, "esc")
	mm := asModel(t, m)
	if mm.menu.open || mm.menu.filter != "" {
		t.Errorf("menu = %+v, want it closed and empty", mm.menu)
	}
}

func TestChoosingNewFocusesThePrompt(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	m = typeText(m, "new")
	m, _ = key(m, "enter")
	mm := asModel(t, m)
	if mm.view != viewWorkspace || mm.promptPrefix != "" {
		t.Errorf("view = %v, prefix = %q", mm.view, mm.promptPrefix)
	}
	if !strings.Contains(m.View(), "Type what you want built") {
		t.Errorf("the prompt was not focused:\n%s", m.View())
	}
}

func TestChoosingBudgetAsksForAProjectAndAmount(t *testing.T) {
	src := &fakeSource{status: sample()}
	m, _ := key(loaded(t, src), "/")
	m = typeText(m, "budget")
	m, _ = key(m, "enter")
	if got := asModel(t, m).promptPrefix; got != "budget " {
		t.Fatalf("prompt prefix = %q, want \"budget \"", got)
	}
	m = typeText(m, "shop 20")
	m, cmd := key(m, "enter")
	m = answer(t, m, cmd)
	if len(src.submitted) != 1 || src.submitted[0] != "budget shop 20" {
		t.Fatalf("submitted = %q, want \"budget shop 20\"", src.submitted)
	}
	if got := asModel(t, m).promptPrefix; got != "" {
		t.Errorf("the prefix survived sending: %q", got)
	}
}

func TestChoosingShareMakesACollaboratorLink(t *testing.T) {
	src := &fakeSource{status: sample()}
	m, _ := key(loaded(t, src), "/")
	m = typeText(m, "share")
	m, cmd := key(m, "enter")
	m = answer(t, m, cmd)
	if len(src.submitted) != 1 || src.submitted[0] != "share collaborator" {
		t.Fatalf("submitted = %q, want \"share collaborator\"", src.submitted)
	}
	if !strings.Contains(m.View(), "http://localhost:3000/?token=abc") {
		t.Errorf("the invite link is not shown:\n%s", m.View())
	}
}

func TestChoosingRollbackUndoesTheSelectedGoal(t *testing.T) {
	st := sample()
	st.Threads[0].CanRollback = true
	src := &rollingSource{fakeSource: fakeSource{status: st}}
	m, _ := key(loaded(t, src), "/")
	m = typeText(m, "rollback")
	m, cmd := key(m, "enter")
	if cmd == nil {
		t.Fatal("rollback did not start")
	}
	m = answer(t, m, cmd)
	if len(src.rolledBack) != 1 || src.rolledBack[0] != "g1" {
		t.Fatalf("rolled back %v, want the selected goal g1", src.rolledBack)
	}
	if !strings.Contains(m.View(), "Undid 2 commits") {
		t.Errorf("the result is not shown:\n%s", m.View())
	}
}

func TestRollbackSaysWhenAGoalCannotBeUndone(t *testing.T) {
	src := &rollingSource{fakeSource: fakeSource{status: sample()}}
	m, _ := key(loaded(t, src), "/")
	m = typeText(m, "rollback")
	m, cmd := key(m, "enter")
	if cmd != nil {
		t.Fatal("a goal that cannot be undone should not start a rollback")
	}
	if len(src.rolledBack) != 0 {
		t.Errorf("rolled back %v, want nothing", src.rolledBack)
	}
	if !strings.Contains(m.View(), "cannot be undone") {
		t.Errorf("the reason is not shown:\n%s", m.View())
	}
}

func TestChoosingUpdateRunsTheUpdater(t *testing.T) {
	m, _ := key(loaded(t, &updatingSource{fakeSource{status: sample()}}), "/")
	m = typeText(m, "update")
	m, cmd := key(m, "enter")
	if cmd == nil {
		t.Fatal("/update did not start the updater")
	}
	if asModel(t, m).menu.open {
		t.Error("the menu stayed open while updating")
	}
}

func TestUpdateSaysHowToUpdateWhenTheProgramCannot(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
	m = typeText(m, "update")
	m, cmd := key(m, "enter")
	if cmd != nil {
		t.Fatal("a Source with no updater should not start one")
	}
	if !strings.Contains(m.View(), "atrui update") {
		t.Errorf("the way to update is not shown:\n%s", m.View())
	}
}

// A path such as src/main.go must still be typeable: once something is in the
// prompt, "/" is a slash and not the menu.
func TestSlashStillTypesAPathOnceYouAreTyping(t *testing.T) {
	m := typeText(loaded(t, &fakeSource{status: sample()}), "src")
	m, _ = key(m, "/")
	mm := asModel(t, m)
	if mm.menu.open {
		t.Fatal("/ opened the menu in the middle of a path")
	}
	if mm.prompt != "src/" {
		t.Errorf("prompt = %q, want \"src/\"", mm.prompt)
	}
}

func TestTheMenuFitsTheTerminalHeight(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 16}, {Width: 100, Height: 30}, {Width: 140, Height: 45}} {
		m, _ := key(loaded(t, &fakeSource{status: sample()}), "/")
		m, _ = m.Update(size)
		if got := lipgloss.Height(m.View()); got > size.Height {
			t.Errorf("%dx%d menu is %d lines tall", size.Width, size.Height, got)
		}
	}
}
