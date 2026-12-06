package tui

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// actingSource is a Source that can also undo a goal and start an update, so
// the two optional extras can be tested without a fleet.
type actingSource struct {
	fakeSource
	rolledBack []string
	updated    bool
}

func (a *actingSource) RollbackGoal(_ context.Context, goalID, by string) (string, error) {
	a.rolledBack = append(a.rolledBack, goalID+" by "+by)
	return "Undid " + goalID, nil
}

func (a *actingSource) UpdateCommand() *exec.Cmd {
	a.updated = true
	return exec.Command("true")
}

// runLine types a whole command line and presses enter, returning the model
// and the source so the test can see what was asked for.
func runLine(t *testing.T, src Source, line string) (tea.Model, Source) {
	t.Helper()
	m := typeAndRun(t, loaded(t, src), line)
	m, cmd := key(m, "enter")
	return runCmd(t, m, cmd), src
}

// ctrl+k is the menu that works from anywhere. The point of it is that a
// person who cannot remember which view holds an action does not have to visit
// all four to find it.
func TestCtrlKOpensTheCommandMenuFromAnyView(t *testing.T) {
	for _, digit := range []string{"1", "2", "3", "4"} {
		m := loaded(t, &fakeSource{status: sample()})
		m, _ = key(m, digit)
		m, _ = key(m, "ctrl+k")

		got := state(m)
		if got.pop.kind != popoverCommands || !got.pop.standalone {
			t.Fatalf("view %s: ctrl+k did not open the menu (kind %v, standalone %v)",
				digit, got.pop.kind, got.pop.standalone)
		}
		if got.view != viewWorkspace {
			t.Errorf("view %s: the menu opened on %v, want the workspace", digit, got.view)
		}
		view := m.View()
		for _, want := range []string{"/new", "/connect", "/projects", "/swarm", "/share", "/budget", "/rollback", "/update"} {
			if !strings.Contains(view, want) {
				t.Errorf("view %s: the menu lacks %q:\n%s", digit, want, view)
			}
		}
	}
}

// A menu opened with ctrl+k is not derived from the prompt, so typing narrows
// it instead of closing it.
func TestTheStandaloneMenuFiltersAsYouType(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "ctrl+k")
	m = typeAndRun(t, m, "swa")

	got := state(m)
	if got.pop.kind != popoverCommands {
		t.Fatalf("typing closed the menu (kind %v)", got.pop.kind)
	}
	if got.pop.query != "swa" {
		t.Errorf("query = %q, want %q", got.pop.query, "swa")
	}
	if got.prompt != "" {
		t.Errorf("typing in the menu wrote to the prompt: %q", got.prompt)
	}
	view := m.View()
	if !strings.Contains(view, "/swarm") || strings.Contains(view, "/budget") {
		t.Errorf("the menu did not filter:\n%s", view)
	}
}

func TestEscClosesTheStandaloneMenu(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "ctrl+k")
	m, _ = key(m, "esc")
	if state(m).pop.kind != popoverNone {
		t.Error("esc did not close the menu")
	}
}

// The menu is the product's whole surface, so the list is pinned: a row that
// quietly disappears is a feature nobody can find.
func TestTheMenuOffersExactlyTheEightActions(t *testing.T) {
	want := []string{"new", "connect", "projects", "swarm", "share", "budget", "rollback", "update"}
	have := map[string]bool{}
	for _, c := range commands {
		have[c.name] = true
	}
	for _, name := range want {
		if !have[name] {
			t.Errorf("the menu lacks /%s", name)
		}
	}
}

// /projects opens the switcher rather than the Projects view, because
// switching is a thing you do in the middle of something else.
func TestChoosingProjectsOpensTheSwitcher(t *testing.T) {
	m, _ := runLine(t, &fakeSource{status: sample()}, "/projects")
	if got := state(m).pop.kind; got != popoverProjects {
		t.Errorf("popover = %v, want the project switcher", got)
	}
}

func TestChoosingSwarmOpensTheSwarmView(t *testing.T) {
	m, _ := runLine(t, &fakeSource{status: sample()}, "/swarm")
	if got := state(m).view; got != viewSwarm {
		t.Errorf("view = %v, want the swarm view", got)
	}
}

func TestNewSendsAGoal(t *testing.T) {
	_, src := runLine(t, &fakeSource{status: sample()}, "/new add a logout button")
	got := src.(*fakeSource).submitted
	// Two projects are registered, so the goal names the one being looked at
	// rather than landing wherever the daemon happens to be.
	if len(got) != 1 || got[0] != "say @shop add a logout button" {
		t.Fatalf("submitted = %q", got)
	}
}

// An empty /new is not a goal. Saying what to do next is more useful than
// sending nothing and leaving the screen unchanged.
func TestNewWithNothingTypedSaysWhatToDo(t *testing.T) {
	m, cmd := state(loaded(t, &fakeSource{status: sample()})).runCommandLine("/new")
	runCmd(t, m, cmd)
	if !strings.Contains(state(m).flash, "Type what you want built") {
		t.Errorf("flash = %q", state(m).flash)
	}
}

// A link with no role named is the useful default: someone who can watch and
// add goals, not just watch.
func TestShareDefaultsToACollaboratorLink(t *testing.T) {
	src := &fakeSource{status: sample()}
	m, cmd := state(loaded(t, src)).runCommandLine("/share")
	runCmd(t, m, cmd)
	if got := src.submitted; len(got) != 1 || got[0] != "share collaborator" {
		t.Fatalf("submitted = %q", got)
	}
}

func TestShareTakesARole(t *testing.T) {
	_, src := runLine(t, &fakeSource{status: sample()}, "/share viewer")
	got := src.(*fakeSource).submitted
	if len(got) != 1 || got[0] != "share viewer" {
		t.Fatalf("submitted = %q", got)
	}
}

// /budget with no amount is unfinished, so it puts the person where they can
// type the rest rather than sending a command that cannot work.
func TestBudgetWithNoAmountAsksForOne(t *testing.T) {
	m, cmd := state(loaded(t, &fakeSource{status: sample()})).runCommandLine("/budget")
	runCmd(t, m, cmd)
	if got := state(m).prompt; got != "/budget " {
		t.Errorf("prompt = %q, want %q", got, "/budget ")
	}
}

func TestBudgetSendsTheCap(t *testing.T) {
	_, src := runLine(t, &fakeSource{status: sample()}, "/budget shop 5")
	got := src.(*fakeSource).submitted
	if len(got) != 1 || got[0] != "budget shop 5" {
		t.Fatalf("submitted = %q", got)
	}
}

// Rollback undoes the goal the person is looking at, not the newest one.
func TestRollbackUndoesTheSelectedGoal(t *testing.T) {
	src := &actingSource{fakeSource: fakeSource{status: sample()}}
	m := loaded(t, src)
	m, _ = key(m, "down") // pick the second goal
	m = typeAndRun(t, m, "/rollback")
	m, cmd := key(m, "enter")
	runCmd(t, m, cmd)

	if len(src.rolledBack) != 1 || src.rolledBack[0] != "g2 by you" {
		t.Fatalf("rolled back %q, want the selected goal g2", src.rolledBack)
	}
}

func TestRollbackSaysWhenTheSourceCannot(t *testing.T) {
	m, _ := runLine(t, &fakeSource{status: sample()}, "/rollback")
	if !strings.Contains(state(m).flash, "cannot undo") {
		t.Errorf("flash = %q", state(m).flash)
	}
}

func TestUpdateRunsTheUpdater(t *testing.T) {
	src := &actingSource{fakeSource: fakeSource{status: sample()}}
	m := typeAndRun(t, loaded(t, src), "/update")
	m, cmd := key(m, "enter")
	if cmd == nil {
		t.Fatal("no command was started")
	}
	if !src.updated {
		t.Error("the updater was never asked for its command")
	}
	if !strings.Contains(state(m).flash, "Checking for a newer Atrui") {
		t.Errorf("flash = %q", state(m).flash)
	}
}

func TestUpdateSaysWhenTheSourceCannot(t *testing.T) {
	m, _ := runLine(t, &fakeSource{status: sample()}, "/update")
	if !strings.Contains(state(m).flash, "atrui update") {
		t.Errorf("flash = %q", state(m).flash)
	}
}

func TestAnUnknownCommandSaysSo(t *testing.T) {
	m, _ := runLine(t, &fakeSource{status: sample()}, "/nope")
	if !strings.Contains(state(m).flash, "There is no /nope command") {
		t.Errorf("flash = %q", state(m).flash)
	}
}

// The menu renamed two rows. Someone who learned the old names should not have
// to relearn them.
func TestTheOldNamesStillWork(t *testing.T) {
	_, src := runLine(t, &fakeSource{status: sample()}, "/goal add a logout button")
	if got := src.(*fakeSource).submitted; len(got) != 1 || got[0] != "say @shop add a logout button" {
		t.Fatalf("submitted = %q", got)
	}

	m, _ := runLine(t, &fakeSource{status: sample()}, "/project")
	if got := state(m).pop.kind; got != popoverProjects {
		t.Errorf("/project opened %v, want the project switcher", got)
	}
}

// The bug this replaced: a typed /connect was sent to the daemon as the goal
// "/connect", which is a strange thing to watch happen.
func TestACommandIsNeverSentAsAGoal(t *testing.T) {
	_, src := runLine(t, &fakeSource{status: sample()}, "/connect")
	for _, command := range src.(*fakeSource).submitted {
		if strings.HasPrefix(command, "goal ") || strings.HasPrefix(command, "say ") {
			t.Errorf("a command was sent as a goal: %q", command)
		}
	}
}

// The prompt is done with the line once it has been read. Leaving it there
// would mean the next enter ran the same command again.
func TestThePromptIsClearedAfterACommand(t *testing.T) {
	m, _ := runLine(t, &fakeSource{status: sample()}, "/projects")
	if got := state(m).prompt; got != "" {
		t.Errorf("prompt = %q, want it empty", got)
	}
}

// A menu nobody knows about is a menu nobody uses, so the key that opens it is
// named on every view and at every width the screen supports.
func TestEveryViewNamesTheKeyThatOpensTheMenu(t *testing.T) {
	for _, width := range []int{60, 80, 100, 140} {
		for _, digit := range []string{"1", "2", "3", "4"} {
			m := loaded(t, &fakeSource{status: sample()})
			m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			m, _ = key(m, digit)
			if help := state(m).help(); !strings.Contains(help, "ctrl+k") {
				t.Errorf("width %d, view %s: the footer does not name ctrl+k: %q", width, digit, help)
			}
		}
	}
}
