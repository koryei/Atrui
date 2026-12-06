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

// The Swarm view is a live control room in the terminal: the orchestrator's
// bar on top, every agent in its own pane side by side (its file, step and the
// handoffs it sends and gets), and under them the messages everyone passes on.
// The r key replays the recent past at 1x, 5x or 20x.

const (
	paneMinWidth = 28
	paneMaxCols  = 4
	// paneLines is how many lines of text a pane holds: who, file, step,
	// time and money, then handoffs and the latest edits.
	paneLines = 8
	// paneRowsTall is the terminal height from which two rows of panes fit.
	paneRowsTall = 40
	// feedLines is how many messages the "Agents talking" list shows.
	feedLines = 6
)

// onSwarmKey handles keys on the Swarm view: p steps through "all projects"
// and each project in turn, and r steps through live, 1x, 5x and 20x replay.
func (m model) onSwarmKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if next, ok := m.switchTo(k.String()); ok {
		return next, nil
	}
	switch k.String() {
	case "q":
		return m, tea.Quit
	case "p":
		m.swarmProject = m.nextSwarmProject()
	case "r":
		return m.onReplayKey()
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
	for _, c := range m.swarm().Collab {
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

// swarm is what the view draws: the live swarm, or the replay of its recent
// past while replay is on.
func (m model) swarm() web.SwarmView {
	if m.replaySpeed == 0 {
		return m.status.Swarm
	}
	return replayView(m.status.Swarm, m.replayAt)
}

// clock is "now" for every timer on the screen. A replay has its own.
func (m model) clock() time.Time {
	if m.replaySpeed > 0 && !m.replayAt.IsZero() {
		return m.replayAt
	}
	return time.Now()
}

func (m model) swarmView() string {
	sw := m.swarm()
	var agents []web.SwarmAgentView
	for _, a := range sw.Agents {
		if m.shown(a.Project) {
			agents = append(agents, a)
		}
	}
	var b strings.Builder
	b.WriteString(m.orchestratorBar(sw, agents) + "\n")
	b.WriteString(m.swarmTitle(agents) + "\n\n")
	switch {
	case len(agents) > 0:
		b.WriteString(m.panes(sw, agents) + "\n")
	case m.replaySpeed > 0:
		b.WriteString("Nothing to replay yet.\n")
		b.WriteString(mutedStyle.Render("Replay shows the agents that worked lately. Press r to go back to live.") + "\n")
	default:
		// Nothing is running, so the screen shows the mark rather than a blank
		// page: it is the one moment the picture has room to breathe.
		if art := m.swarmArt(); len(art) > 0 {
			b.WriteString(strings.Join(art, "\n") + "\n\n")
		}
		b.WriteString("No agents are running right now.\n")
		b.WriteString(mutedStyle.Render("Send a goal from the workspace and the workers appear here.") + "\n")
	}
	b.WriteString("\n" + m.collabFeed(sw))
	return b.String()
}

// orchestratorBar is the strip at the top: the planner in the middle of it
// all, how many agents it has out, what they have cost, and whether the
// screen is live or replaying.
func (m model) orchestratorBar(sw web.SwarmView, agents []web.SwarmAgentView) string {
	model := sw.Orchestrator.Model
	if model == "" {
		model = "Particle-1"
	}
	dot, doing := mutedStyle.Render("○"), mutedStyle.Render("waiting for work")
	if sw.Orchestrator.Busy {
		dot, doing = amberStyle.Render("●"), "planning and handing out work"
	}
	var spent float64
	working := 0
	for _, a := range agents {
		spent += a.CostUSD
		if a.State == "working" || a.State == "testing" {
			working++
		}
	}
	mode := emeraldStyle.Render("● LIVE")
	if m.replaySpeed > 0 {
		mode = amberStyle.Render(fmt.Sprintf("▶ REPLAY %dx", m.replaySpeed))
		if !m.replayAt.IsZero() {
			mode += mutedStyle.Render(" " + m.replayAt.Local().Format("15:04:05"))
		}
	}
	inner := m.width - 5 // the border and its padding, and one column kept free
	left := dot + " " + boldStyle.Render(clip("Orchestrator ("+model+")", inner/2)) + "  " + mutedStyle.Render(clip(doing, inner/2))
	right := mutedStyle.Render(fmt.Sprintf("%d working · $%.2f", working, spent)) + "   " + mode
	gap := max(inner-lipgloss.Width(left)-lipgloss.Width(right), 1)
	line := clip(left+strings.Repeat(" ", gap)+right, inner)
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(amber).Padding(0, 1).Width(m.width - 3).Render(line)
}

// swarmTitle is "Agents  All projects".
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

// panes lays the agents out side by side, in one row, or two on a tall screen.
func (m model) panes(sw web.SwarmView, agents []web.SwarmAgentView) string {
	// One column is kept free: a line that fills the terminal edge to edge
	// can wrap in some terminals and tear the box.
	room := m.width - 1
	cols := min(max(room/paneMinWidth, 1), paneMaxCols)
	gap := 1
	width := (room - gap*(cols-1)) / cols

	rowsFit := 1
	if m.height >= paneRowsTall {
		rowsFit = 2
	}
	limit := cols * rowsFit
	extra := max(len(agents)-limit, 0)
	agents = agents[:min(len(agents), limit)]

	var rows []string
	for start := 0; start < len(agents); start += cols {
		var cells []string
		for _, a := range agents[start:min(start+cols, len(agents))] {
			cells = append(cells, m.pane(sw, a, width))
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, interleave(cells, strings.Repeat(" ", gap))...))
	}
	out := strings.Join(rows, "\n")
	if extra > 0 {
		out += "\n" + mutedStyle.Render(fmt.Sprintf("… and %d more. Press p to look at one project.", extra))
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

// pane is one agent in its own box: who it is, the file it is on right now,
// what it is doing, its time and money, then the handoffs it has sent or got
// and its latest edits.
func (m model) pane(sw web.SwarmView, a web.SwarmAgentView, width int) string {
	inner := width - 4
	model := mutedStyle.Render(a.Model)
	name := agentGlyph(a.State) + " " + boldStyle.Render(clip(a.Name, inner-lipgloss.Width(a.Model)-4))
	head := name + strings.Repeat(" ", max(inner-lipgloss.Width(name)-lipgloss.Width(model), 1)) + model

	file := mutedStyle.Render("▸ no file yet")
	if path, added, removed, ok := activeFile(a); ok {
		counts := emeraldStyle.Render(fmt.Sprintf("+%d", added)) + " " + crimsonStyle.Render(fmt.Sprintf("−%d", removed))
		file = "▸ " + clip(path, max(inner-2-lipgloss.Width(counts)-1, 4)) + " " + counts
	}
	lines := []string{
		head,
		mutedStyle.Render(clip(a.Role+" · "+project(a), inner)),
		file,
		clip(a.Step, inner),
		mutedStyle.Render(elapsedAt(a, m.clock())+"  "+fmt.Sprintf("$%.2f", a.CostUSD)) + "  " +
			emeraldStyle.Render(fmt.Sprintf("+%d", a.Added)) + " " + crimsonStyle.Render(fmt.Sprintf("−%d", a.Removed)),
	}
	for _, line := range paneNotes(sw, a, paneLines-len(lines)) {
		lines = append(lines, clip(line, inner))
	}
	border := hairline
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Width(width - 2).Height(paneLines)
	if a.State == "working" || a.State == "testing" {
		style = style.BorderForeground(amber)
	} else {
		style = style.BorderForeground(border)
	}
	return style.Render(strings.Join(lines, "\n"))
}

// activeFile is the file an agent edited last, with the line counts of that edit.
func activeFile(a web.SwarmAgentView) (path string, added, removed int, ok bool) {
	for _, s := range slices.Backward(a.Stream) {
		if s.Kind == "file" && s.Path != "" {
			return s.Path, s.Added, s.Removed, true
		}
	}
	return "", 0, 0, false
}

// paneNotes fills the rest of a pane: first the handoffs this agent sent or
// got (newest first), then its latest edits and test runs.
func paneNotes(sw web.SwarmView, a web.SwarmAgentView, room int) []string {
	var notes []string
	for _, c := range sw.Collab {
		if len(notes) == min(room, 2) {
			break
		}
		switch {
		case c.Project == a.Project && c.From == a.Name:
			notes = append(notes, cyanStyle.Render("→ ")+c.To+mutedStyle.Render(": "+c.Text))
		case c.Project == a.Project && c.To == a.Name:
			notes = append(notes, amberStyle.Render("← ")+c.From+mutedStyle.Render(": "+c.Text))
		}
	}
	for _, line := range lastEdits(a, room-len(notes)) {
		notes = append(notes, mutedStyle.Render(line))
	}
	return notes
}

// project names the project in a pane, or the ticket when there is none.
func project(a web.SwarmAgentView) string {
	if a.Project == "" {
		return a.Ticket
	}
	return a.Project
}

// lastEdits are the newest n file edits and test runs of an agent, one line each.
func lastEdits(a web.SwarmAgentView, n int) []string {
	var lines []string
	if n <= 0 {
		return lines
	}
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

// elapsedAt is how long an agent had been working (or worked) at time now.
func elapsedAt(a web.SwarmAgentView, now time.Time) string {
	end := now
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
		return emeraldStyle.Render("●")
	case "stopped":
		return crimsonStyle.Render("✗")
	}
	return amberStyle.Render("◐")
}

// collabFeed lists what the agents said to each other, newest first.
func (m model) collabFeed(sw web.SwarmView) string {
	var b strings.Builder
	b.WriteString(sectionRule("Agents talking", m.width) + "\n")
	shown := 0
	for _, c := range sw.Collab {
		if !m.shown(c.Project) {
			continue
		}
		if shown == feedLines {
			break
		}
		b.WriteString(mutedStyle.Render(c.At.Local().Format("15:04:05")) + " " +
			clip(fmt.Sprintf("%s %s %s: %s", c.From, cyanStyle.Render("→"), c.To, c.Text), m.width-10) + "\n")
		shown++
	}
	if shown == 0 {
		b.WriteString(mutedStyle.Render("Quiet for now.") + "\n")
	}
	return b.String()
}

// swarmArt is the mark, drawn in the look the person picked, for the moment
// when no agent is running and the screen would otherwise be blank. It takes
// only the room the rest of the view does not need, and gives up entirely on a
// short or narrow terminal, where the message matters more than the picture.
func (m model) swarmArt() []string {
	rows := min(max(m.height-22, 0), 14)
	cols := rows * 4 // the mark is twice as wide as it is tall, and a braille
	// cell is half as wide as it is tall.
	if cols > m.width-4 {
		cols = (m.width - 4) / 4 * 4
		rows = cols / 4
	}
	// Below twelve rows the three workers on the right run into each other
	// and the mark reads as a blob, so the message is better off on its own.
	if rows < 12 || cols < 48 {
		return nil
	}
	return centerBlock(artLines(renderArt(m.look, cols, rows)), m.width)
}
