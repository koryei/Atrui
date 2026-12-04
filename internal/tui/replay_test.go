package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// replaySample is one finished wave: a developer that edits a file, runs a
// failing test and fixes it, and a second agent that starts later.
func replaySample() (web.Status, time.Time) {
	t0 := time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	st := sample()
	st.Swarm = web.SwarmView{
		Orchestrator: web.SwarmOrchestrator{Name: "Orchestrator", Model: "Particle-1"},
		Projects:     []string{"Remy.plus"},
		Agents: []web.SwarmAgentView{
			{ID: "Remy.plus/T-2", Project: "Remy.plus", Name: "Worker T-2", Role: "design", Model: "Astra", State: "done",
				Step: "Committed", Started: at(30), Ended: at(70), CostUSD: 0.10, Added: 31, Removed: 4,
				Stream: []web.SwarmStreamView{{At: at(50), Kind: "file", Path: "web/login.css", Added: 31, Removed: 4}}},
		},
		History: []web.SwarmAgentView{
			{ID: "Remy.plus/T-1", Project: "Remy.plus", Name: "Worker T-1", Role: "dev", Model: "Sol", State: "done",
				Step: "Committed", Started: at(0), Ended: at(60), CostUSD: 0.20, Added: 42, Removed: 3,
				Stream: []web.SwarmStreamView{
					{At: at(10), Kind: "file", Path: "auth/session.go", Added: 30},
					{At: at(20), Kind: "check", Text: "Running the tests"},
					{At: at(25), Kind: "check", Text: "Tests failed", Done: true},
					{At: at(40), Kind: "file", Path: "auth/session.go", Added: 12, Removed: 3},
				}},
		},
		Collab: []web.SwarmCollabView{
			{At: at(65), Project: "Remy.plus", From: "QA", To: "Stage", Text: "Tests passed"},
			{At: at(55), Project: "Remy.plus", From: "Worker T-1", To: "QA", Text: "Ready for review"},
			{At: at(1), Project: "Remy.plus", From: "Orchestrator", To: "Worker T-1", Text: "Assigned “sign-in”"},
		},
	}
	return st, t0
}

func TestReplayViewShowsOnlyWhatHadHappenedByThen(t *testing.T) {
	st, t0 := replaySample()
	before := len(st.Swarm.History[0].Stream)

	early := replayView(st.Swarm, t0.Add(22*time.Second))
	if len(early.Agents) != 1 || early.Agents[0].Name != "Worker T-1" {
		t.Fatalf("at 22s only the first agent had started: %+v", early.Agents)
	}
	a := early.Agents[0]
	if a.State != "testing" || a.Step != "Running the tests" || !a.Ended.IsZero() {
		t.Errorf("at 22s the first agent was running its tests: %+v", a)
	}
	if a.Added != 30 || a.Removed != 0 || len(a.Stream) != 2 {
		t.Errorf("only the first edit had happened: +%d -%d, %d stream lines", a.Added, a.Removed, len(a.Stream))
	}
	if a.CostUSD <= 0 || a.CostUSD >= 0.20 {
		t.Errorf("cost should be part of the way to its final 0.20, got %v", a.CostUSD)
	}
	if len(early.Collab) != 1 || early.Collab[0].From != "Orchestrator" || !early.Orchestrator.Busy {
		t.Errorf("only the assignment had been sent so far, and the orchestrator was busy: %+v", early.Collab)
	}

	late := replayView(st.Swarm, t0.Add(2*time.Minute))
	if len(late.Agents) != 2 || late.Agents[0].Name != "Worker T-2" {
		t.Fatalf("by the end both agents are shown, newest first: %+v", late.Agents)
	}
	if late.Agents[1].CostUSD != 0.20 || late.Agents[1].State != "done" || len(late.Collab) != 3 || late.Orchestrator.Busy {
		t.Errorf("a finished agent keeps its final numbers: %+v", late.Agents[1])
	}
	if len(st.Swarm.History[0].Stream) != before {
		t.Error("replayView changed the data it was given")
	}
}

func TestRCyclesLiveThenOneFiveTwentyTimesAndBack(t *testing.T) {
	st, _ := replaySample()
	m := loaded(t, &fakeSource{status: st})
	m, _ = key(m, "4")
	if out := m.View(); !strings.Contains(out, "LIVE") || strings.Contains(out, "REPLAY") {
		t.Fatalf("the swarm starts live:\n%s", out)
	}
	for _, want := range []string{"REPLAY 1x", "REPLAY 5x", "REPLAY 20x", "LIVE"} {
		var cmd tea.Cmd
		m, cmd = key(m, "r")
		if out := m.View(); !strings.Contains(out, want) {
			t.Fatalf("expected %q after r:\n%s", want, out)
		}
		// Only switching replay on starts the clock; 5x and 20x reuse it.
		if started := want == "REPLAY 1x"; (cmd != nil) != started {
			t.Errorf("%s: clock command = %v, want started = %v", want, cmd != nil, started)
		}
	}
}

func TestTheReplayClockMovesBySpeedTimesRealTimeAndLoops(t *testing.T) {
	st, t0 := replaySample()
	m := loaded(t, &fakeSource{status: st})
	m, _ = key(m, "4")
	m, _ = key(m, "r")
	gen := m.(model).replayGen
	if got := m.(model).replayAt; !got.Equal(t0) {
		t.Fatalf("replay starts at the first agent's start, got %v", got)
	}

	real0 := time.Now()
	tick := func(offset time.Duration, gen int) {
		var cmd tea.Cmd
		m, cmd = m.Update(replayTickMsg{at: real0.Add(offset), gen: gen})
		_ = cmd
	}
	tick(0, gen)
	tick(2*time.Second, gen)
	if got := m.(model).replayAt.Sub(t0); got != 2*time.Second {
		t.Errorf("1x: two real seconds should move the replay two seconds, got %v", got)
	}

	m, _ = key(m, "r") // 5x
	tick(4*time.Second, gen)
	if got := m.(model).replayAt.Sub(t0); got != 12*time.Second {
		t.Errorf("5x: two more real seconds should move it ten, got %v", got)
	}

	tick(60*time.Second, gen) // far past the end of the 70 s recorded
	if got := m.(model).replayAt; !got.Equal(t0) {
		t.Errorf("a replay that runs out starts again from the beginning, got %v", got.Sub(t0))
	}

	m, _ = key(m, "r") // 20x
	m, _ = key(m, "r") // live
	before := m.(model).replayAt
	tick(70*time.Second, gen)
	if !m.(model).replayAt.Equal(before) {
		t.Error("a tick from a replay that was switched off moved the clock")
	}
}

func TestReplayWithNothingRecordedSaysSo(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "4")
	m, _ = key(m, "r")
	if out := m.View(); !strings.Contains(out, "Nothing to replay yet") {
		t.Errorf("an empty replay should explain itself:\n%s", out)
	}
}

func TestPanesShowTheActiveFileAndTheHandoffs(t *testing.T) {
	st, t0 := replaySample()
	m := loaded(t, &fakeSource{status: st})
	m, _ = key(m, "4")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = key(m, "r")
	// Jump the replay to 58 s: T-1 has handed off to QA, T-2 is mid-edit.
	mm := m.(model)
	mm.replayAt = t0.Add(58 * time.Second)
	out := mm.View()
	for _, want := range []string{"Orchestrator (Particle-1)", "REPLAY 1x", "Worker T-1", "Worker T-2",
		"▸ auth/session.go", "+12", "→ QA", "← Orchestrator", "▸ web/login.css"} {
		if !strings.Contains(out, want) {
			t.Errorf("the control room is missing %q:\n%s", want, out)
		}
	}
	// The two panes sit side by side, so their names share a line.
	sameLine := false
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Worker T-1") && strings.Contains(line, "Worker T-2") {
			sameLine = true
		}
	}
	if !sameLine {
		t.Errorf("panes should sit side by side:\n%s", out)
	}
}

func TestTheControlRoomStaysInsideTheTerminalAtEveryWidth(t *testing.T) {
	st, t0 := replaySample()
	for _, replay := range []bool{false, true} {
		for _, height := range []int{24, 50} {
			for _, width := range []int{60, 80, 120, 160} {
				m := loaded(t, &fakeSource{status: st})
				m, _ = key(m, "4")
				m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
				mm := m.(model)
				if replay {
					mm.replaySpeed, mm.replayAt = 20, t0.Add(58*time.Second)
				}
				for i, line := range strings.Split(mm.View(), "\n") {
					if w := lipgloss.Width(line); w > width {
						t.Fatalf("replay=%v %dx%d: line %d is %d wide: %q", replay, width, height, i, w, line)
					}
				}
			}
		}
	}
}

func TestAReplayedEditWithoutWordsStillSaysWhatTheAgentDid(t *testing.T) {
	st, t0 := replaySample()
	view := replayView(st.Swarm, t0.Add(55*time.Second))
	for _, a := range view.Agents {
		if a.Name == "Worker T-2" && a.Step != "Wrote web/login.css" {
			t.Errorf("an edit with no text should read as the file written, got %q", a.Step)
		}
	}
}
