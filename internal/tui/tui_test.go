package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

type fakeSource struct {
	status    web.Status
	submitted []string
}

func (f *fakeSource) Snapshot(context.Context) (web.Status, error) { return f.status, nil }
func (f *fakeSource) Submit(_ context.Context, c string) (string, error) {
	f.submitted = append(f.submitted, c)
	if c == "boom" {
		return "", errors.New("it broke")
	}
	return "ok: " + c, nil
}

func sample() web.Status {
	return web.Status{
		ActiveRoutes: []web.ActiveRouteView{{TicketID: "T-1", AccountID: "agentrun_1", Model: "sol", Since: time.Now().Add(-90 * time.Second)}},
		Projects:     []web.ProjectView{{Name: "demo", Mode: "moonshot", Todo: 2, Done: 5, SpentTodayUSD: 1.5, DailyBudgetUSD: 20}},
		Accounts:     []web.AccountView{{ID: "agentrun_1", State: "ready", InFlight: 1, MaxConcurrent: 3, SpentTodayUSD: 3, DailyBudgetUSD: 6}},
		Budget:       web.BudgetView{SpentTodayUSD: 3, DailyBudgetUSD: 60, RemainingTodayUSD: 57},
		KPIs:         &web.KPIView{Commits: 7, CacheHitPct: 94.2, HasCacheData: true, FirstPassPct: 71},
	}
}

// loaded builds a model that has already received a snapshot, without a terminal.
func loaded(t *testing.T, src *fakeSource) tea.Model {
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
	case " ":
		return m.Update(tea.KeyMsg{Type: tea.KeySpace})
	}
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

func typeText(m tea.Model, text string) tea.Model {
	for _, r := range text {
		m, _ = key(m, string(r))
	}
	return m
}

func TestTabsShowTheirContent(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	checks := []struct{ key, want string }{
		{"1", "agentrun_1"}, {"2", "moonshot"}, {"3", "Prompt cache"},
	}
	for _, c := range checks {
		m, _ = key(m, c.key)
		if view := m.View(); !strings.Contains(view, c.want) {
			t.Errorf("tab %s: view lacks %q:\n%s", c.key, c.want, view)
		}
	}
	m, _ = key(m, "tab") // wraps around to the first tab
	if !strings.Contains(m.View(), "T-1") {
		t.Error("Tab from the last tab should return to Live Threads")
	}
}

func TestScorecardIsAlwaysShown(t *testing.T) {
	view := loaded(t, &fakeSource{status: sample()}).View()
	for _, want := range []string{"7 commits", "cache hit 94.2%", "first-pass 71%"} {
		if !strings.Contains(view, want) {
			t.Errorf("scorecard lacks %q", want)
		}
	}
}

func TestCommandBarSubmitsACommand(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := loaded(t, src)
	m, _ = key(m, ":")
	m = typeText(m, "goal add login")
	if !strings.Contains(m.View(), ":goal add login_") {
		t.Fatalf("command bar not shown:\n%s", m.View())
	}
	m, cmd := key(m, "enter")
	if cmd == nil {
		t.Fatal("enter should start the command")
	}
	m, _ = m.Update(cmd())
	if len(src.submitted) != 1 || src.submitted[0] != "goal add login" {
		t.Fatalf("submitted = %v", src.submitted)
	}
	if !strings.Contains(m.View(), "ok: goal add login") {
		t.Errorf("answer not shown:\n%s", m.View())
	}
}

func TestCommandErrorAndEscape(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := loaded(t, src)
	m, _ = key(m, ":")
	m = typeText(m, "boom")
	m, cmd := key(m, "enter")
	m, _ = m.Update(cmd())
	if !strings.Contains(m.View(), "error: it broke") {
		t.Errorf("error not shown:\n%s", m.View())
	}
	m, _ = key(m, ":")
	m = typeText(m, "never sent")
	m, _ = key(m, "esc")
	if len(src.submitted) != 1 {
		t.Errorf("Esc must not submit; submitted = %v", src.submitted)
	}
}

func TestQuitKeys(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	_, cmd := key(m, "q")
	if cmd == nil || cmd() != tea.Quit() {
		t.Error("q should quit")
	}
}

func TestEmptyStatesAreFriendly(t *testing.T) {
	m := loaded(t, &fakeSource{})
	for _, k := range []string{"1", "2", "3"} {
		m, _ = key(m, k)
		if v := m.View(); !strings.Contains(v, "No") && !strings.Contains(v, "Nothing") {
			t.Errorf("tab %s has no empty-state text:\n%s", k, v)
		}
	}
}
