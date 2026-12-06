package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// fileSource is a Source that can also list the project's files, which is
// what the @ picker needs.
type fileSource struct {
	fakeSource
	files []string
	err   error
}

func (f *fileSource) Files(context.Context) ([]string, error) { return f.files, f.err }

// projectFiles is a small tree with two files that share a word, so the
// picker's filtering has something to choose between.
func projectFiles() []string {
	return []string{
		"internal/tui/impl_view.go",
		"internal/tui/impl_home.go",
		"internal/web/interface.go",
		"cmd/atrui/main.go",
		"README.md",
		"go.mod",
	}
}

// state is the model behind a tea.Model, for tests that look at its fields.
func state(m tea.Model) model { return m.(model) }

// runCmd runs a command and feeds every message it produces back into the
// model, including the ones inside a batch.
func runCmd(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil:
		return m
	case tea.BatchMsg:
		for _, c := range msg {
			m = runCmd(t, m, c)
		}
		return m
	default:
		m, _ = m.Update(msg)
		return m
	}
}

// typeAndRun types text and runs whatever command each key returns, so a
// fetch the typing starts actually happens.
func typeAndRun(t *testing.T, m tea.Model, text string) tea.Model {
	t.Helper()
	for _, r := range text {
		var cmd tea.Cmd
		if r == ' ' {
			m, cmd = key(m, "space")
		} else {
			m, cmd = key(m, string(r))
		}
		m = runCmd(t, m, cmd)
	}
	return m
}

// The home canvas is the terminal's front door: the mark drawn as a picture,
// the name set as a banner, one composer, three ways to start, and what Atrui
// is spending.
func TestTheHomeCanvasShowsTheMarkTheComposerAndThreeWaysToStart(t *testing.T) {
	st := sample()
	st.Threads = nil
	m := loaded(t, &fakeSource{status: st})
	view := m.View()
	for _, want := range []string{
		"_______  _____   _    _  _____", // the first row of the name, in the wordmark font
		"⣿",                              // the mark, drawn in braille
		"What do you want to build?",
		"Add sign-in with email",
		"Speed up the slowest page",
		"Write tests for auth",
		"Claude Code ready",
		"$1.50 of $6.00 today",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("home canvas lacks %q:\n%s", want, view)
		}
	}
}

// The canvas is the empty state, so it goes away the moment there is a goal.
func TestTheHomeCanvasGoesAwayOnceAGoalExists(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	view := m.View()
	if strings.Contains(view, "Add sign-in with email") {
		t.Errorf("the home canvas is still showing with goals:\n%s", view)
	}
	if !strings.Contains(view, "Goals") || !strings.Contains(view, "What is happening") {
		t.Errorf("the workspace panes are missing:\n%s", view)
	}
}

// The chips are one key away: the arrows pick one and enter puts it in the
// prompt, where it can be changed before it is sent.
func TestArrowKeysPickAStarterAndEnterPutsItInThePrompt(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m, _ = key(m, "down")
	m, _ = key(m, "down")
	m, _ = key(m, "enter")
	if got := state(m).prompt; got != starterPrompts[1] {
		t.Fatalf("prompt = %q, want %q", got, starterPrompts[1])
	}
	if !strings.Contains(m.View(), starterPrompts[1]) {
		t.Errorf("the picked starter is not shown:\n%s", m.View())
	}
}

func TestThePickedStarterIsSentByTheNextEnter(t *testing.T) {
	src := &fakeSource{}
	m := loaded(t, src)
	m, _ = key(m, "down")
	m, _ = key(m, "enter")
	m, cmd := key(m, "enter")
	runCmd(t, m, cmd)
	if len(src.submitted) != 1 || src.submitted[0] != "goal "+starterPrompts[0] {
		t.Fatalf("submitted = %q", src.submitted)
	}
}

func TestTypingClearsThePickedStarter(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m, _ = key(m, "down")
	m = typeText(m, "x")
	if state(m).starter != -1 {
		t.Error("typing should clear the picked starter")
	}
}

// The picked starter carries a marker, so the state is never colour alone.
func TestThePickedStarterCarriesAMarker(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m, _ = key(m, "down")
	if !strings.Contains(m.View(), "▸ 1 "+starterPrompts[0]) {
		t.Errorf("the picked starter has no marker:\n%s", m.View())
	}
}

// The home canvas fits the terminal it is drawn in, at every size.
func TestTheHomeCanvasFitsTheTerminal(t *testing.T) {
	st := sample()
	st.Threads = nil
	for _, size := range []tea.WindowSizeMsg{
		{Width: 60, Height: 16}, {Width: 80, Height: 24}, {Width: 100, Height: 30}, {Width: 140, Height: 45},
	} {
		m := loaded(t, &fakeSource{status: st})
		m, _ = m.Update(size)
		view := m.View()
		if got := lipgloss.Height(view); got > size.Height {
			t.Errorf("%dx%d home canvas is %d lines tall", size.Width, size.Height, got)
		}
		for i, line := range strings.Split(view, "\n") {
			if w := lipgloss.Width(line); w > size.Width {
				t.Errorf("%dx%d line %d is %d wide: %q", size.Width, size.Height, i, w, line)
			}
		}
	}
}

// Typing @ opens the file picker above the composer.
func TestTypingAtOpensTheFilePicker(t *testing.T) {
	m := loaded(t, &fileSource{fakeSource: fakeSource{status: sample()}, files: projectFiles()})
	m = typeAndRun(t, m, "@")
	view := m.View()
	if !strings.Contains(view, "Files") || !strings.Contains(view, "@internal/tui/impl_view.go") {
		t.Fatalf("the file picker did not open:\n%s", view)
	}
}

func TestTheFilePickerFiltersAsYouType(t *testing.T) {
	m := loaded(t, &fileSource{fakeSource: fakeSource{status: sample()}, files: projectFiles()})
	m = typeAndRun(t, m, "@impl_home")
	view := m.View()
	if !strings.Contains(view, "@internal/tui/impl_home.go") {
		t.Fatalf("the match is missing:\n%s", view)
	}
	if strings.Contains(view, "@README.md") {
		t.Errorf("a file that does not match is still listed:\n%s", view)
	}
}

func TestTabInsertsThePickedFile(t *testing.T) {
	m := loaded(t, &fileSource{fakeSource: fakeSource{status: sample()}, files: projectFiles()})
	m = typeAndRun(t, m, "read @impl_home")
	m, _ = key(m, "tab")
	if got, want := state(m).prompt, "read @internal/tui/impl_home.go "; got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
	if state(m).pop.kind != popoverNone {
		t.Error("the picker stayed open after inserting")
	}
}

// Typing / opens the command menu, with the key that does the same thing
// right-aligned on every row.
func TestTypingSlashOpensTheCommandMenuWithShortcuts(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeAndRun(t, m, "/")
	view := m.View()
	for _, want := range []string{"Commands", "/new", "/connect", "/projects", "/swarm", "/share", "/budget", "/rollback", "/update", "ctrl+d", "ctrl+c"} {
		if !strings.Contains(view, want) {
			t.Errorf("the command menu lacks %q:\n%s", want, view)
		}
	}
}

func TestTheCommandMenuFiltersAndRuns(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeAndRun(t, m, "/con")
	view := m.View()
	if !strings.Contains(view, "/connect") || strings.Contains(view, "/quit") {
		t.Fatalf("the menu did not filter:\n%s", view)
	}
	// Enter runs the row rather than typing it out. A command that needs
	// nothing after it should not make the person press enter twice.
	m, _ = key(m, "enter")
	if got := state(m).prompt; got != "" {
		t.Fatalf("prompt = %q, want it left empty", got)
	}
	if state(m).pop.kind != popoverNone {
		t.Error("the menu stayed open after a choice")
	}
	if !strings.Contains(m.View(), "atrui connect") {
		t.Errorf("the source cannot connect, so the screen should say how:\n%s", m.View())
	}
}

// A command that is not finished without an argument is typed out instead, so
// the person can carry on writing it.
func TestACommandThatNeedsAnArgumentIsTypedOut(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeAndRun(t, m, "/sh")
	m, _ = key(m, "enter")
	if got := state(m).prompt; got != "/share " {
		t.Fatalf("prompt = %q, want %q", got, "/share ")
	}
}

func TestEscClosesThePopover(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeAndRun(t, m, "/go")
	m, _ = key(m, "esc")
	if state(m).pop.kind != popoverNone {
		t.Error("esc did not close the menu")
	}
}

func TestTheFilePickerSaysWhenTheSourceCannotListFiles(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeAndRun(t, m, "@")
	if !strings.Contains(m.View(), "cannot list files") {
		t.Errorf("no explanation:\n%s", m.View())
	}
}

func TestFuzzyScorePrefersWordStartsAndRuns(t *testing.T) {
	// A match at the start of a word beats one scattered through the path.
	wordStart, ok := fuzzyScore("view", "internal/tui/impl_view.go")
	if !ok {
		t.Fatal("view should match impl_view.go")
	}
	scattered, ok := fuzzyScore("view", "very/involved/elsewhere.go")
	if !ok {
		t.Fatal("view should match very/involved/elsewhere.go")
	}
	if wordStart <= scattered {
		t.Errorf("a word start should score higher: %d vs %d", wordStart, scattered)
	}
	// A run of consecutive characters beats the same letters spread out.
	run, _ := fuzzyScore("impl", "impl_view.go")
	spread, _ := fuzzyScore("impl", "internal/tui/impl_view.go")
	if run <= spread {
		t.Errorf("a run should score higher: %d vs %d", run, spread)
	}
	if _, ok := fuzzyScore("zzz", "internal/tui/impl_view.go"); ok {
		t.Error("zzz should not match")
	}
	if _, ok := fuzzyScore("", "anything"); !ok {
		t.Error("an empty pattern should match everything")
	}
}

// Opening the command menu on the home canvas draws it once, above the
// composer, and the whole screen still fits the terminal. It used to be drawn
// twice, which pushed a small terminal one line past its height.
func TestTheMenuOnTheHomeCanvasIsDrawnOnceAndFitsTheTerminal(t *testing.T) {
	for _, size := range [][2]int{{120, 36}, {100, 30}, {70, 24}, {50, 18}} {
		st := sample()
		st.Threads = nil
		var m tea.Model = loaded(t, &fileSource{fakeSource: fakeSource{status: st}, files: projectFiles()})
		m, _ = m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m, _ = key(m, "/")

		view := m.View()
		if got := strings.Count(view, "Commands"); got != 1 {
			t.Errorf("%dx%d: the menu is drawn %d times, want once", size[0], size[1], got)
		}
		if got := lipgloss.Height(view); got > size[1] {
			t.Errorf("%dx%d: the screen is %d lines tall, past the terminal's %d", size[0], size[1], got, size[1])
		}
		if !strings.Contains(view, "/new") {
			t.Errorf("%dx%d: the menu shows no command", size[0], size[1])
		}
	}
}
