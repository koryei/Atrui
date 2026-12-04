package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// The Swarm view: every agent at work side by side, and under them the
// messages the agents, the orchestrator and QA pass to each other.

const (
	cardMinWidth = 30
	cardMaxCols  = 3
	// cardRows is how many rows of cards fit before the message feed.
	cardRows = 2
	// cardTail is how many of an agent's latest edits a card shows.
	cardTail = 2
)

// onSwarmKey handles keys on the Swarm view: p steps through "all projects"
// and each project in turn.
func (m model) onSwarmKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if next, ok := m.switchTo(k.String()); ok {
		return next, nil
	}
	switch k.String() {
	case "q":
		return m, tea.Quit
	case "p":
		m.swarmProject = m.nextSwarmProject()
	}
	return m, nil
}

// nextSwarmProject is the project after the current filter: all, then each
// project, then all again.
func (m model) nextSwarmProject() string {
	names := m.swarmProjects()
	if len(names) == 0 {
		return ""
	}
	if m.swarmProject == "" {
		return names[0]
	}
	if i := slices.Index(names, m.swarmProject); i >= 0 && i+1 < len(names) {
		return names[i+1]
	}
	return ""
}

// swarmProjects lists every project that has an agent or a message.
func (m model) swarmProjects() []string {
	set := map[string]bool{}
	for _, p := range m.status.Swarm.Projects {
		set[p] = true
	}
	for _, c := range m.status.Swarm.Collab {
		if c.Project != "" {
			set[c.Project] = true
		}
	}
	for _, p := range m.status.Projects {
		set[p.Name] = true
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// shown says whether something from project belongs under the current filter.
func (m model) shown(project string) bool {
	return m.swarmProject == "" || project == m.swarmProject
}

func (m model) swarmView() string {
	var agents []web.SwarmAgentView
	for _, a := range m.status.Swarm.Agents {
		if m.shown(a.Project) {
			agents = append(agents, a)
		}
	}
	var b strings.Builder
	b.WriteString(m.swarmTitle(agents) + "\n\n")
	if len(agents) == 0 {
		b.WriteString("No agents are running right now.\n")
		b.WriteString(mutedStyle.Render("Send a goal from the workspace and the workers appear here.") + "\n")
	} else {
		b.WriteString(m.agentCards(agents) + "\n")
	}
	b.WriteString("\n" + m.collabFeed())
	return b.String()
}

// swarmTitle is "Swarm · All projects · 3 working".
func (m model) swarmTitle(agents []web.SwarmAgentView) string {
	scope := "All projects"
	if m.swarmProject != "" {
		scope = m.swarmProject
	}
	working := 0
	for _, a := range agents {
		if a.State == "working" || a.State == "testing" {
			working++
		}
	}
	return mutedStyle.Render("Agents") + "  " + amberStyle.Render(scope) + mutedStyle.Render(fmt.Sprintf("  ·  %d working", working))
}

// agentCards lays the agents out side by side, in rows of up to three.
func (m model) agentCards(agents []web.SwarmAgentView) string {
	// One column is kept free: a line that fills the terminal edge to edge
	// can wrap in some terminals and tear the box.
	room := m.width - 1
	cols := min(max(room/cardMinWidth, 1), cardMaxCols)
	gap := 1
	width := (room - gap*(cols-1)) / cols

	limit := cols * cardRows
	extra := max(len(agents)-limit, 0)
	agents = agents[:min(len(agents), limit)]

	var rows []string
	for start := 0; start < len(agents); start += cols {
		var cells []string
		for _, a := range agents[start:min(start+cols, len(agents))] {
			cells = append(cells, m.agentCard(a, width))
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, interleave(cells, strings.Repeat(" ", gap))...))
	}
	out := strings.Join(rows, "\n")
	if extra > 0 {
		out += "\n" + mutedStyle.Render(fmt.Sprintf("… and %d more", extra))
	}
	return out
}

func interleave(cells []string, between string) []string {
	var out []string
	for i, c := range cells {
		if i > 0 {
			out = append(out, between)
		}
		out = append(out, c)
	}
	return out
}

// agentCard is one agent in a box: who it is, what it is doing, what it has
// changed, and its latest edits.
func (m model) agentCard(a web.SwarmAgentView, width int) string {
	inner := width - 4
	lines := []string{
		agentGlyph(a.State) + " " + boldStyle.Render(clip(a.Name, inner-2)),
		mutedStyle.Render(clip(fmt.Sprintf("%s · %s · %s", a.Role, a.Model, project(a)), inner)),
		clip(a.Step, inner),
		mutedStyle.Render(elapsed(a)) + "  " + mutedStyle.Render(fmt.Sprintf("$%.2f", a.CostUSD)) + "  " +
			greenStyle.Render(fmt.Sprintf("+%d", a.Added)) + " " + redStyle.Render(fmt.Sprintf("−%d", a.Removed)),
	}
	for _, line := range lastEdits(a, cardTail) {
		lines = append(lines, mutedStyle.Render(clip(line, inner)))
	}
	border := mutedStyle.GetForeground()
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Width(width - 2).Height(4 + cardTail)
	if a.State == "working" || a.State == "testing" {
		style = style.BorderForeground(amber)
	} else {
		style = style.BorderForeground(border)
	}
	return style.Render(strings.Join(lines, "\n"))
}

// project names the project in a card, when there is more than one to tell apart.
func project(a web.SwarmAgentView) string {
	if a.Project == "" {
		return a.Ticket
	}
	return a.Project
}

// lastEdits are the newest n file edits and test runs of an agent, one line each.
func lastEdits(a web.SwarmAgentView, n int) []string {
	var lines []string
	for _, s := range slices.Backward(a.Stream) {
		switch {
		case s.Kind == "file" && s.Path != "":
			lines = append(lines, fmt.Sprintf("%s +%d −%d", s.Path, s.Added, s.Removed))
		case s.Kind == "check" && s.Done:
			lines = append(lines, s.Text)
		default:
			continue
		}
		if len(lines) == n {
			break
		}
	}
	return lines
}

// elapsed is how long an agent has been working (or worked).
func elapsed(a web.SwarmAgentView) string {
	end := time.Now()
	if !a.Ended.IsZero() {
		end = a.Ended
	}
	d := end.Sub(a.Started).Truncate(time.Second)
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func agentGlyph(state string) string {
	switch state {
	case "done":
		return greenStyle.Render("●")
	case "stopped":
		return redStyle.Render("✗")
	}
	return amberStyle.Render("◐")
}

// collabFeed lists what the agents said to each other, newest first.
func (m model) collabFeed() string {
	var b strings.Builder
	b.WriteString(mutedStyle.Render("Agents talking") + "\n")
	shown := 0
	for _, c := range m.status.Swarm.Collab {
		if !m.shown(c.Project) {
			continue
		}
		b.WriteString(mutedStyle.Render(c.At.Local().Format("15:04")) + " " +
			clip(fmt.Sprintf("%s %s %s: %s", c.From, mutedStyle.Render("→"), c.To, c.Text), m.width-7) + "\n")
		shown++
	}
	if shown == 0 {
		b.WriteString(mutedStyle.Render("Quiet for now.") + "\n")
	}
	return b.String()
}
