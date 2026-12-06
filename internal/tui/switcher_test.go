package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

// twoProjects is a status with two registered projects, each with a folder, a
// goal and a daily budget, which is what the switcher shows.
func twoProjects() web.Status {
	st := sample()
	st.Projects = []web.ProjectView{
		{Name: "shop", Path: "/code/shop", SpentTodayUSD: 1.5, DailyBudgetUSD: 6},
		{Name: "blog", Path: "/code/blog", SpentTodayUSD: 0.25, DailyBudgetUSD: 2},
	}
	return st
}

// sized gives the model a terminal size, since the header and the popover both
// lay themselves out against the width.
func sized(m tea.Model, width, height int) tea.Model {
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

// ctrl+p opens the switcher from any view, because changing which project you
// are looking at should not mean leaving the goal you were watching.
func TestCtrlPOpensTheSwitcherFromAnyView(t *testing.T) {
	for _, view := range []string{"1", "2", "3", "4"} {
		m := loaded(t, &fakeSource{status: twoProjects()})
		m, _ = key(m, view)
		m, _ = key(m, "ctrl+p")
		got := m.(model)
		if got.pop.kind != popoverProjects {
			t.Errorf("from view %s, ctrl+p opened %v, want the switcher", view, got.pop.kind)
		}
		if got.view != viewWorkspace {
			t.Errorf("from view %s, the switcher opened on view %v", view, got.view)
		}
	}
}

// Every project is listed with its folder, what it is doing and what it has
// cost today, plus the unified swarm and the add action.
func TestTheSwitcherListsEveryProjectWithItsFolderAndSpend(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	m, _ = key(m, "ctrl+p")
	got := m.(model).popoverView(100)

	for _, want := range []string{
		"All Projects", "every project at once",
		"shop", "/code/shop", "$1.50 of $6.00 today",
		"blog", "/code/blog", "$0.25 of $2.00 today",
		"+ Add Project",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the switcher does not show %q:\n%s", want, got)
		}
	}
}

// Choosing a project switches the workspace, the feed, the swarm theater and
// the diffs to it, and sends the next goal there.
func TestChoosingAProjectSwitchesTheWholeScreen(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	m, _ = key(m, "ctrl+p")
	// The rows are All Projects, then the projects in order, then Add.
	m, _ = key(m, "down")
	m, _ = key(m, "down")
	m, _ = key(m, "enter")
	got := m.(model)

	if got.active != "blog" {
		t.Errorf("active = %q, want blog", got.active)
	}
	if got.swarmProject != "blog" {
		t.Errorf("the swarm theater still shows %q", got.swarmProject)
	}
	if got.unified {
		t.Error("the screen is still unified after choosing one project")
	}
	if got.pop.kind != popoverNone {
		t.Error("the switcher stayed open after a choice")
	}
	for _, thread := range got.threads() {
		if thread.Project != "blog" {
			t.Errorf("the workspace still shows %q from another project", thread.Title)
		}
	}
}

// "All Projects" puts the screen back to the unified swarm.
func TestAllProjectsShowsEveryProjectAtOnce(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	m, _ = key(m, "ctrl+p")
	m, _ = key(m, "enter") // the first row is All Projects
	got := m.(model)

	if !got.unified {
		t.Error("All Projects did not unify the screen")
	}
	if got.swarmProject != "" {
		t.Errorf("the swarm theater is still limited to %q", got.swarmProject)
	}
	if len(got.threads()) != len(got.status.Threads) {
		t.Errorf("the workspace shows %d of %d goals", len(got.threads()), len(got.status.Threads))
	}
}

// Typing filters the list, and the two special rows stay so "show me
// everything" and "add one" are always reachable.
func TestTypingFiltersTheSwitcher(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	m, _ = key(m, "ctrl+p")
	m = typeText(m, "blo")
	got := m.(model)

	labels := make([]string, 0, 4)
	for _, item := range got.projectItems() {
		labels = append(labels, item.label)
	}
	joined := strings.Join(labels, "|")
	if !strings.Contains(joined, "blog") {
		t.Errorf("the filter dropped the project that matches: %v", labels)
	}
	if strings.Contains(joined, "shop") {
		t.Errorf("the filter kept a project that does not match: %v", labels)
	}
	for _, always := range []string{"All Projects", "+ Add Project"} {
		if !strings.Contains(joined, always) {
			t.Errorf("%q went away when the list was filtered: %v", always, labels)
		}
	}
}

// n turns the switcher into a two-field form, so a project can be added without
// leaving the screen for a terminal.
func TestNAddsAProjectWithoutLeavingTheScreen(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	m, _ = key(m, "ctrl+p")
	m, _ = key(m, "n")
	got := m.(model)
	if !got.pop.adding {
		t.Fatal("n did not open the add form")
	}

	m = typeText(m, "~/code/remy")
	m, _ = key(m, "tab")
	m = typeText(m, "20")
	got = m.(model)
	if got.pop.addPath != "~/code/remy" || got.pop.addBudget != "20" {
		t.Fatalf("the form holds %q and %q", got.pop.addPath, got.pop.addBudget)
	}

	m, cmd := key(m, "enter")
	got = m.(model)
	if got.pop.kind != popoverNone {
		t.Error("the form stayed open after enter")
	}
	if cmd == nil {
		t.Fatal("enter did not send the project to the daemon")
	}
	done, ok := cmd().(commandDoneMsg)
	if !ok {
		t.Fatal("enter did not produce a command result")
	}
	if done.err != nil {
		t.Fatalf("the command failed: %v", done.err)
	}
	src := got.src.(*fakeSource)
	if len(src.submitted) != 1 || src.submitted[0] != "project add ~/code/remy 20" {
		t.Errorf("submitted = %q", src.submitted)
	}
}

// The header carries the project pill, so "which project am I looking at?" is
// answered without opening anything.
func TestTheHeaderCarriesTheProjectPill(t *testing.T) {
	m := sized(loaded(t, &fakeSource{status: twoProjects()}), 140, 40)
	first := strings.SplitN(m.View(), "\n", 2)[0]
	if !strings.Contains(first, "shop") {
		t.Errorf("the header does not name the project: %q", first)
	}
	if !strings.Contains(first, "ctrl+p") {
		t.Errorf("the header does not say how to change it: %q", first)
	}
}

// A narrow header keeps the pill and gives up the key hint, because knowing
// where you are matters more than the shortcut, and the help line still names
// the shortcut.
func TestANarrowHeaderKeepsThePillAndDropsTheHint(t *testing.T) {
	m := sized(loaded(t, &fakeSource{status: twoProjects()}), 100, 30)
	first := strings.SplitN(m.View(), "\n", 2)[0]
	if !strings.Contains(first, "shop") {
		t.Errorf("the header lost the project at width 100: %q", first)
	}
	if !strings.Contains(m.View(), "ctrl+p") {
		t.Error("nothing on the screen says how to change project")
	}
}

// [ and ] move between projects when nothing is being typed, and do nothing to
// a goal that contains a bracket.
func TestBracketsCycleBetweenProjects(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	// The first project is picked as soon as a snapshot arrives, so ] moves on
	// to the second and wraps back round.
	steps := []struct {
		key  string
		want string
	}{
		{"]", "blog"},
		{"]", "shop"},
		{"]", "blog"},
		{"[", "shop"},
		{"[", "blog"},
	}
	for _, step := range steps {
		m, _ = key(m, step.key)
		if got := m.(model).active; got != step.want {
			t.Fatalf("%s went to %q, want %q", step.key, got, step.want)
		}
	}
}

// From the unified swarm, ] goes to the first project and [ to the last, so the
// keys always move in the direction pressed.
func TestBracketsFromTheUnifiedSwarmGoToTheEnds(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	m, _ = key(m, "ctrl+p")
	m, _ = key(m, "enter") // All Projects
	if !m.(model).unified {
		t.Fatal("the screen is not unified")
	}

	m, _ = key(m, "]")
	if got := m.(model).active; got != "shop" {
		t.Errorf("] went to %q, want the first project", got)
	}

	m, _ = key(m, "ctrl+p")
	m, _ = key(m, "enter") // All Projects again
	m, _ = key(m, "[")
	if got := m.(model).active; got != "blog" {
		t.Errorf("[ went to %q, want the last project", got)
	}
}

// A bracket typed into a goal is a bracket, not a project change.
func TestABracketInAGoalIsJustABracket(t *testing.T) {
	m := loaded(t, &fakeSource{status: twoProjects()})
	before := m.(model).active
	m = typeText(m, "add a [draft] badge")
	got := m.(model)
	if got.active != before {
		t.Errorf("typing a bracket changed the project to %q", got.active)
	}
	if !strings.Contains(got.prompt, "[draft]") {
		t.Errorf("the bracket did not reach the prompt: %q", got.prompt)
	}
}
