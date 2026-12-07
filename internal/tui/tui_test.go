package tui

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

type fakeSource struct {
	status    web.Status
	submitted []string
}

func (f *fakeSource) Snapshot(context.Context) (web.Status, error) { return f.status, nil }
func (f *fakeSource) Submit(_ context.Context, c string) (string, error) {
	f.submitted = append(f.submitted, c)
	if strings.HasSuffix(c, " boom") {
		return "", errors.New("it broke")
	}
	if strings.HasPrefix(c, "share") {
		return "http://localhost:3000/?token=abc", nil
	}
	return "ok", nil
}

// connectingSource is a Source that can also connect providers.
type connectingSource struct{ fakeSource }

func (connectingSource) ConnectCommand() *exec.Cmd { return exec.Command("true") }

func sample() web.Status {
	now := time.Now()
	return web.Status{
		Threads: []web.ThreadView{
			{ID: "g1", Title: "Add sign-in", Project: "shop", State: "working", Tasks: []web.TaskView{
				{ID: "T-1", Title: "Write the login form", State: "done"},
				{ID: "T-2", Title: "Check passwords", State: "working"},
				{ID: "T-3", Title: "Add a logout button", State: "waiting"},
			}},
			{ID: "g2", Title: "Speed up search", Project: "shop", State: "done"},
		},
		Activity: []web.ActivityView{
			{At: now, Kind: "work", Text: "Writing internal/auth"},
			{At: now.Add(-time.Minute), Kind: "done", Text: "Tests passed • Committed"},
			{At: now.Add(-90 * time.Second), Kind: "problem", Text: "Hit a snag on “Check passwords”, trying again", Detail: "exit status 1: login.go:42: undefined: Check"},
			{At: now.Add(-100 * time.Second), Kind: "work", Text: "$0.14 spent on “Check passwords”"},
			{At: now.Add(-2 * time.Minute), Kind: "plan", Text: "Planning 6 tasks"},
		},
		Providers: []web.ProviderView{
			{Name: "AgentRun Cloud", Detail: "3 keys", State: "busy", Active: 2, SpentTodayUSD: 1.5, DailyCapUSD: 6},
			{Name: "Claude Code", Detail: "1 seat", State: "ready"},
		},
		Budget:       web.BudgetView{SpentTodayUSD: 1.5, DailyBudgetUSD: 6},
		KPIs:         &web.KPIView{Commits: 7, FirstPassPct: 71, CostPerCommitUSD: 0.21},
		ActiveRoutes: []web.ActiveRouteView{{TicketID: "T-2", AccountID: "agentrun_1", Since: now.Add(-90 * time.Second)}},
		Projects: []web.ProjectView{
			{Name: "shop", Todo: 1, InProgress: 1, Done: 4},
			{Name: "blog", Done: 2, Blocked: 1},
		},
	}
}

// loaded builds a model that has already received a snapshot, without a terminal.
func loaded(t *testing.T, src Source) tea.Model {
	t.Helper()
	var m tea.Model = New(src)
	m, _ = m.Update(m.Init()().(tea.BatchMsg)[0]())
	return m
}

func key(m tea.Model, s string) (tea.Model, tea.Cmd) {
	switch s {
	case "enter":
		return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case "esc":
		return m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	case "tab":
		return m.Update(tea.KeyMsg{Type: tea.KeyTab})
	case "up":
		return m.Update(tea.KeyMsg{Type: tea.KeyUp})
	case "down":
		return m.Update(tea.KeyMsg{Type: tea.KeyDown})
	case "space":
		return m.Update(tea.KeyMsg{Type: tea.KeySpace})
	case "ctrl+c":
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	case "ctrl+d":
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	case "ctrl+b":
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	case "ctrl+k":
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	case "ctrl+u":
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	case "ctrl+p":
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	case "backspace":
		return m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	case "delete":
		return m.Update(tea.KeyMsg{Type: tea.KeyDelete})
	case "left":
		return m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	case "right":
		return m.Update(tea.KeyMsg{Type: tea.KeyRight})
	case "home":
		return m.Update(tea.KeyMsg{Type: tea.KeyHome})
	case "end":
		return m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	}
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

func typeText(m tea.Model, text string) tea.Model {
	for _, r := range text {
		if r == ' ' {
			m, _ = key(m, "space")
			continue
		}
		m, _ = key(m, string(r))
	}
	return m
}

// answer runs a command the model returned and feeds its result back in.
func answer(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command to run")
	}
	m, _ = m.Update(cmd())
	return m
}

func TestWorkspaceShowsGoalsTasksAndTheFeedInPlainWords(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	view := m.View()
	for _, want := range []string{
		composerHint, "Add sign-in", "Write the login form",
		"Planning 6 tasks", "Tests passed • Committed", "$1.50 of $6.00 today",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("workspace lacks %q:\n%s", want, view)
		}
	}
}

func TestRawDetailsStayHiddenUntilAsked(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	view := m.View()
	if strings.Contains(view, "undefined: Check") {
		t.Fatalf("raw text shown by default:\n%s", view)
	}
	if !strings.Contains(view, "$0.14 spent") {
		t.Errorf("the spending line is missing:\n%s", view)
	}
	m, _ = key(m, "ctrl+d")
	if !strings.Contains(m.View(), "undefined: Check") {
		t.Errorf("ctrl+d did not show the details:\n%s", m.View())
	}
	m, _ = key(m, "ctrl+d")
	if strings.Contains(m.View(), "undefined: Check") {
		t.Error("ctrl+d did not hide them again")
	}
}

func TestTypingAGoalAndPressingEnterSendsIt(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := loaded(t, src)
	m = typeText(m, "add dark mode")
	if !strings.Contains(m.View(), "add dark mode") {
		t.Fatal("typed text is not shown")
	}
	m, cmd := key(m, "enter")
	m = answer(t, m, cmd)
	// Two projects exist, so the goal names the one it belongs to.
	if len(src.submitted) != 1 || src.submitted[0] != "say @shop add dark mode" {
		t.Fatalf("submitted = %q", src.submitted)
	}
	if strings.Contains(m.View(), "add dark mode") {
		t.Error("the prompt was not cleared after sending")
	}
}

// The orchestrator reads the line and the workspace before it answers, so the
// wait is a second or so. The screen says it is thinking, because a screen that
// says nothing looks stuck.
func TestThePromptBarSaysItIsThinking(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := loaded(t, src)
	m = typeText(m, "what's happening?")
	m, _ = key(m, "enter")
	if !strings.Contains(m.View(), "Thinking") {
		t.Errorf("the screen does not say it is thinking:\n%s", m.View())
	}
}

// The empty prompt names both things the bar does, because a placeholder that
// only offers to build hides the fact that you can talk to it.
func TestTheEmptyPromptOffersBothThings(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	if !strings.Contains(m.View(), composerHint) {
		t.Fatalf("the prompt does not show its hint:\n%s", m.View())
	}
	for _, want := range []string{"Ask", "build"} {
		if !strings.Contains(composerHint, want) {
			t.Errorf("the hint does not mention %q: %q", want, composerHint)
		}
	}
}

func TestASingleProjectGetsNoProjectPrefix(t *testing.T) {
	st := sample()
	st.Projects = st.Projects[:1]
	src := &fakeSource{status: st}
	m := typeText(loaded(t, src), "fix the footer")
	_, cmd := key(m, "enter")
	cmd()
	if src.submitted[0] != "say fix the footer" {
		t.Fatalf("submitted = %q", src.submitted)
	}
}

func TestAnEmptyPromptSendsNothing(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := typeText(loaded(t, src), "   ")
	if _, cmd := key(m, "enter"); cmd != nil {
		t.Error("an empty goal was sent")
	}
}

func TestAProblemIsShownAsOneSentenceWithAMark(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := typeText(loaded(t, src), "boom")
	m, cmd := key(m, "enter")
	m = answer(t, m, cmd)
	if view := m.View(); !strings.Contains(view, "✗ it broke") {
		t.Errorf("the problem is not shown:\n%s", view)
	}
}

func TestDigitsSwitchViewsOnlyWhenNothingIsTyped(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeText(m, "make 3 pages")
	if !strings.Contains(m.View(), "make 3 pages") {
		t.Fatal("a digit inside a goal must stay in the goal")
	}
	m, _ = key(m, "esc")
	m, _ = key(m, "2")
	if !strings.Contains(m.View(), "Connect provider") {
		t.Errorf("2 did not open the providers view:\n%s", m.View())
	}
	m, _ = key(m, "3")
	if !strings.Contains(m.View(), "Share") {
		t.Errorf("3 did not open the projects view:\n%s", m.View())
	}
	m, _ = key(m, "1")
	if !strings.Contains(m.View(), "Goals") {
		t.Errorf("1 did not return to the workspace:\n%s", m.View())
	}
}

func TestTabCyclesThroughTheViews(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	for _, want := range []string{"Connect provider", "Share", "Agents talking", "Goals"} {
		m, _ = key(m, "tab")
		if !strings.Contains(m.View(), want) {
			t.Errorf("tab did not reach the view with %q", want)
		}
	}
}

func TestArrowKeysPickWhichGoalShowsItsTasks(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "down")
	view := m.View()
	if strings.Contains(view, "Write the login form") {
		t.Error("the first goal's tasks should be hidden once the second is picked")
	}
	if !strings.Contains(view, "Speed up search") {
		t.Error("the second goal is missing")
	}
}

func TestProvidersViewShowsTheBudgetBarAndEachService(t *testing.T) {
	m, _ := key(loaded(t, &fakeSource{status: sample()}), "2")
	view := m.View()
	for _, want := range []string{"$1.50 / $6.00", "AgentRun Cloud", "3 keys", "Claude Code", "Check passwords", "agentrun_1", "7 committed", "71% right the first time"} {
		if !strings.Contains(view, want) {
			t.Errorf("providers view lacks %q:\n%s", want, view)
		}
	}
}

func TestPlusConnectsAProviderWhenTheSourceCan(t *testing.T) {
	m := loaded(t, &connectingSource{fakeSource{status: sample()}})
	m, _ = key(m, "2")
	_, cmd := key(m, "+")
	if cmd == nil {
		t.Fatal("+ should hand the terminal to the connect program")
	}
}

func TestPlusExplainsWhatToDoWhenTheSourceCannotConnect(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "2")
	m, cmd := key(m, "+")
	if cmd != nil {
		t.Error("nothing should run")
	}
	if !strings.Contains(m.View(), "atrui connect") {
		t.Errorf("no hint shown:\n%s", m.View())
	}
}

func TestProjectsViewChoosesWhereGoalsGo(t *testing.T) {
	src := &fakeSource{status: sample()}
	m, _ := key(loaded(t, src), "3")
	m, _ = key(m, "down")
	m, _ = key(m, "enter")
	if !strings.Contains(m.View(), "blog") || !strings.Contains(m.View(), "new goals go here") {
		t.Fatalf("the choice is not shown:\n%s", m.View())
	}
	m, _ = key(m, "1")
	m = typeText(m, "write about go")
	_, cmd := key(m, "enter")
	cmd()
	if src.submitted[0] != "say @blog write about go" {
		t.Fatalf("submitted = %q", src.submitted)
	}
}

func TestSharingShowsTheLink(t *testing.T) {
	src := &fakeSource{status: sample()}
	m, _ := key(loaded(t, src), "3")
	m, cmd := key(m, "a")
	m = answer(t, m, cmd)
	if src.submitted[0] != "share collaborator" {
		t.Fatalf("submitted = %q", src.submitted)
	}
	if !strings.Contains(m.View(), "http://localhost:3000/?token=abc") {
		t.Errorf("the link is not shown:\n%s", m.View())
	}
	_, cmd = key(m, "s")
	cmd()
	if src.submitted[1] != "share viewer" {
		t.Fatalf("submitted = %q", src.submitted)
	}
}

func TestEmptyStatesSayWhatToDo(t *testing.T) {
	m := loaded(t, &fakeSource{})
	for _, want := range []string{composerHint, "Add sign-in with email", "Type a goal"} {
		if !strings.Contains(m.View(), want) {
			t.Errorf("empty workspace lacks %q:\n%s", want, m.View())
		}
	}
	m, _ = key(m, "2")
	if !strings.Contains(m.View(), "Nothing connected yet") {
		t.Errorf("empty providers view gives no hint:\n%s", m.View())
	}
}

func TestCtrlCQuits(t *testing.T) {
	_, cmd := key(loaded(t, &fakeSource{}), "ctrl+c")
	if cmd == nil || cmd() != tea.Quit() {
		t.Error("ctrl+c should quit")
	}
}

func TestNothingOverflowsAtNarrowAndWideWidths(t *testing.T) {
	for _, width := range []int{60, 120} {
		var m tea.Model = loaded(t, &fakeSource{status: sample()})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		m = typeText(m, strings.Repeat("a very long goal ", 12))
		for _, v := range []string{"1", "2", "3"} {
			if v != "1" {
				m, _ = key(m, "esc")
				m, _ = key(m, v)
			}
			for i, line := range strings.Split(m.View(), "\n") {
				if w := lipgloss.Width(line); w > width {
					t.Errorf("width %d, view %s, line %d is %d wide: %q", width, v, i, w, line)
				}
			}
		}
	}
}

// The terminal header is the brand's mark: a diamond and the name, the
// same wordmark the dashboard and atrui.tech show.
func TestHeaderCarriesTheBrandMark(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	if first := strings.SplitN(m.View(), "\n", 2)[0]; !strings.Contains(first, "◈ Atrui") {
		t.Errorf("header lacks the brand mark: %q", first)
	}
}

// While anything is running the header carries a spinner and a count, so a
// glance says whether Atrui is busy without reading a pane. When nothing is
// running the note goes away rather than sitting there at zero.
func TestTheHeaderSaysWhenWorkIsInFlight(t *testing.T) {
	busy := loaded(t, &fakeSource{status: sample()}).(model)
	if !busy.busy() {
		t.Fatal("the sample status is not busy, so this test proves nothing")
	}
	first := strings.SplitN(busy.View(), "\n", 2)[0]
	if !strings.Contains(first, "working") {
		t.Errorf("a busy header says nothing about it: %q", first)
	}

	idle := loaded(t, &fakeSource{status: web.Status{}}).(model)
	if idle.busy() {
		t.Fatal("an empty status is busy")
	}
	if note := idle.liveNote(); note != "" {
		t.Errorf("an idle header still shows %q", note)
	}

	// A goal being planned has no agent yet, so the note says "working"
	// without a number rather than claiming one.
	planning := model{loaded: true, status: web.Status{Threads: []web.ThreadView{{State: "planning"}}}}
	if note := planning.liveNote(); !strings.Contains(note, "working") || strings.Contains(note, "0 working") {
		t.Errorf("a planning header says %q", note)
	}
}

// Every screen ends with the star request and the credit, and a narrow
// terminal drops the web addresses before it drops the star request.
func TestEveryViewEndsWithTheStarAndCreditLine(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	for _, digit := range []string{"1", "2", "3", "4"} {
		m, _ = key(m, digit)
		last := m.View()
		last = last[strings.LastIndex(last, "\n")+1:]
		for _, want := range []string{"Star this on GitHub", "Made by Aarav Banshiwala / Koryei", "koryei.tech", "aarav.wtf"} {
			if !strings.Contains(last, want) {
				t.Errorf("view %s: last line %q lacks %q", digit, last, want)
			}
		}
	}
	for _, w := range []int{80, 50, 30, 24} {
		line := creditLine(w)
		if !strings.Contains(line, "Star this on GitHub") || lipgloss.Width(line) > w {
			t.Errorf("width %d: credit line %q", w, line)
		}
	}
}

// Principle 4 (progressive disclosure): technical error text is never in a
// primary view. It appears under the plain sentence only after ctrl+d.
func TestRawErrorTextWaitsBehindDetails(t *testing.T) {
	const raw = "dial unix /tmp/atrui-1234.sock: connection refused"

	m := loaded(t, &fakeSource{status: sample()})
	m, _ = m.Update(snapshotMsg{err: errors.New(raw)})
	if view := m.View(); strings.Contains(view, "/tmp/") || !strings.Contains(view, "ctrl+d") {
		t.Errorf("a status error must read as a plain sentence:\n%s", view)
	}
	m, _ = key(m, "ctrl+d")
	if !strings.Contains(m.View(), "connection refused") {
		t.Errorf("ctrl+d must show the raw error:\n%s", m.View())
	}

	m = loaded(t, &fakeSource{status: sample()})
	m, _ = m.Update(connectDoneMsg{err: errors.New("exit status 1: " + raw)})
	if view := m.View(); strings.Contains(view, "exit status") || !strings.Contains(view, "could not be connected") {
		t.Errorf("a connect error must read as a plain sentence:\n%s", view)
	}
	m, _ = key(m, "ctrl+d")
	if !strings.Contains(m.View(), "exit status 1") {
		t.Errorf("ctrl+d must show the raw connect error:\n%s", m.View())
	}
}

// Principle 5 (single viewport): whatever the terminal size, every view fits
// its height, so the prompt is never pushed off the screen.
func TestEveryViewFitsTheTerminalHeight(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 16}, {Width: 100, Height: 30}, {Width: 140, Height: 45}} {
		m := loaded(t, &fakeSource{status: sample()})
		m, _ = m.Update(size)
		for _, digit := range []string{"1", "2", "3", "4"} {
			m, _ = key(m, digit)
			if got := lipgloss.Height(m.View()); got > size.Height {
				t.Errorf("%dx%d view %s is %d lines tall", size.Width, size.Height, digit, got)
			}
		}
	}
}

// A newer Atrui is worth one quiet line, not a banner. It sits above the
// credit line so the last line of every screen stays the same, and it says
// what to type rather than doing anything on its own.
func TestANewerAtruiShowsAQuietNoteAboveTheCreditLine(t *testing.T) {
	status := sample()
	status.UpdateAvailable = "v0.4.0"

	m := loaded(t, &fakeSource{status: status})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})

	view := m.View()
	if !strings.Contains(view, "Update available") || !strings.Contains(view, "run /update") {
		t.Fatalf("the note is missing from the screen:\n%s", view)
	}
	if !strings.Contains(view, "v0.4.0") {
		t.Errorf("the note does not say which version is waiting:\n%s", view)
	}

	note := strings.Index(view, "Update available")
	credit := strings.Index(view, "Star this on GitHub")
	if note > credit {
		t.Errorf("the note belongs above the credit line, got note at %d and credit at %d", note, credit)
	}
}

// Nothing is said when there is nothing to say. An empty field is the normal
// state, so the screen must look exactly as it did before the note existed.
func TestNoNoteWhenAtruiIsUpToDate(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if view := m.View(); strings.Contains(view, "Update available") {
		t.Errorf("an up-to-date Atrui should say nothing about updates:\n%s", view)
	}
}

// The note must not push the screen past the terminal it is drawn in. The
// narrowest width the screen supports is 60, which is where a long version
// string would first overflow.
func TestTheUpdateNoteFitsANarrowTerminal(t *testing.T) {
	status := sample()
	status.UpdateAvailable = "v0.4.0"

	for _, width := range []int{60, 120} {
		m := loaded(t, &fakeSource{status: status})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		for _, line := range strings.Split(m.View(), "\n") {
			if lipgloss.Width(line) > width {
				t.Errorf("width %d: line is %d wide: %q", width, lipgloss.Width(line), line)
			}
		}
	}
}
