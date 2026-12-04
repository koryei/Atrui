package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// swarmSample is two projects: one with two agents, one with a finished agent.
func swarmSample() web.Status {
	now := time.Now()
	st := sample()
	st.Projects = []web.ProjectView{{Name: "Remy.plus"}, {Name: "Atrui"}}
	st.Swarm = web.SwarmView{
		Projects: []string{"Atrui", "Remy.plus"},
		Agents: []web.SwarmAgentView{
			{ID: "Remy.plus/T-1", Project: "Remy.plus", Ticket: "T-1", Name: "Worker T-1", Role: "dev", Model: "Sol",
				State: "working", Step: "Wrote auth/session.go", Started: now.Add(-95 * time.Second), CostUSD: 0.14, Added: 42, Removed: 3,
				Stream: []web.SwarmStreamView{{Kind: "file", Path: "auth/session.go", Added: 42, Removed: 3}}},
			{ID: "Remy.plus/T-2", Project: "Remy.plus", Ticket: "T-2", Name: "Worker T-2", Role: "qa", Model: "Particle-1",
				State: "testing", Step: "Running the tests", Started: now.Add(-20 * time.Second)},
			{ID: "Atrui/T-9", Project: "Atrui", Ticket: "T-9", Name: "Worker T-9", Role: "dev", Model: "Astra",
				State: "done", Step: "Committed", Started: now.Add(-time.Minute), Ended: now.Add(-5 * time.Second)},
		},
		Collab: []web.SwarmCollabView{
			{At: now, Project: "Remy.plus", From: "Worker T-1", To: "QA", Text: "Handed off “add sign-in” for checking"},
			{At: now.Add(-time.Minute), Project: "Atrui", From: "Orchestrator", To: "Worker T-9", Text: "Assigned “status line”"},
		},
	}
	return st
}

func TestTheSwarmViewShowsAgentsSideBySideWithTheirMessages(t *testing.T) {
	m := loaded(t, &fakeSource{status: swarmSample()})
	m, _ = key(m, "4")
	out := m.View()
	for _, want := range []string{"4 Swarm", "All projects", "2 working", "Worker T-1", "Worker T-2", "Worker T-9",
		"Sol", "Wrote auth/session.go", "$0.14", "+42", "Agents talking", "Worker T-1 → QA", "Orchestrator → Worker T-9"} {
		if !strings.Contains(out, want) {
			t.Errorf("the swarm view is missing %q:\n%s", want, out)
		}
	}
}

func TestPStepsThroughAllProjectsAndEachProject(t *testing.T) {
	m := loaded(t, &fakeSource{status: swarmSample()})
	m, _ = key(m, "4")

	m, _ = key(m, "p") // first project, alphabetical
	out := m.View()
	if !strings.Contains(out, "Atrui") || strings.Contains(out, "Worker T-1") || !strings.Contains(out, "Worker T-9") {
		t.Errorf("filter on Atrui should show only its agents:\n%s", out)
	}
	if strings.Contains(out, "Handed off") {
		t.Errorf("another project's messages leaked in:\n%s", out)
	}

	m, _ = key(m, "p")
	if out = m.View(); !strings.Contains(out, "Worker T-1") || strings.Contains(out, "Worker T-9") {
		t.Errorf("filter on Remy.plus:\n%s", out)
	}

	m, _ = key(m, "p") // back to every project
	if out = m.View(); !strings.Contains(out, "All projects") || !strings.Contains(out, "Worker T-9") {
		t.Errorf("p should wrap around to all projects:\n%s", out)
	}
}

func TestAnEmptySwarmSaysSoKindly(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "4")
	out := m.View()
	if !strings.Contains(out, "No agents are running") || !strings.Contains(out, "Quiet for now") {
		t.Errorf("empty swarm:\n%s", out)
	}
}

func TestTabAndNumbersReachTheSwarmFromAnywhere(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = key(m, "4")
	if !strings.Contains(m.View(), "Agents talking") {
		t.Fatal("4 did not open the swarm")
	}
	m, _ = key(m, "1")
	if !strings.Contains(m.View(), "Goals") {
		t.Error("1 did not leave the swarm")
	}
}

func TestSwarmCardsStayInsideANarrowTerminal(t *testing.T) {
	m := loaded(t, &fakeSource{status: swarmSample()})
	m, _ = key(m, "4")
	for _, width := range []int{60, 80, 120} {
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		for i, line := range strings.Split(m.View(), "\n") {
			if w := lipgloss.Width(line); w > width {
				t.Fatalf("width %d: line %d is %d wide: %q", width, i, w, line)
			}
		}
	}
}
