package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// The project switcher is the one menu that is not about the prompt: it changes
// which project the whole screen is looking at. It opens on ctrl+p from any
// view, and from /projects in the command menu.
//
// It is a popover rather than a fifth view because switching projects is a
// thing you do in the middle of something else, and a view would make you leave
// the goal you were watching to come back to it.

// projectRow is one line of the switcher: a project, the unified swarm, or the
// add action.
type projectRow struct {
	// name is the project's short id, or "" for the two special rows.
	name string
	// label is what the row says.
	label string
	// note is the quiet second column: the folder, what the project is doing,
	// and what it has cost today.
	note string
	// match is what the filter searches: the name and the folder. The note is
	// left out on purpose, because "blo" should not match a project merely
	// because it has a goal "building".
	match string
	// unified is true for the row that shows every project at once.
	unified bool
	// add is true for the row that starts the add form.
	add bool
}

// projectRows is every row the switcher can show, before filtering.
func (m model) projectRows() []projectRow {
	rows := []projectRow{{
		label:   "All Projects",
		note:    "every project at once, in one swarm",
		unified: true,
	}}
	for _, p := range m.status.Projects {
		rows = append(rows, projectRow{
			name:  p.Name,
			label: p.Name,
			note:  m.projectNote(p),
			match: p.Name + " " + p.Path,
		})
	}
	rows = append(rows, projectRow{label: "+ Add Project", note: "a folder, or a GitHub link to clone", add: true})
	return rows
}

// projectNote is the quiet second column of a project's row: where it lives,
// what it is doing, and what it has cost today.
func (m model) projectNote(p web.ProjectView) string {
	var parts []string
	if p.Path != "" {
		parts = append(parts, p.Path)
	}
	if doing := m.projectDoing(p.Name); doing != "" {
		parts = append(parts, doing)
	}
	switch {
	case p.DailyBudgetUSD > 0:
		parts = append(parts, fmt.Sprintf("$%.2f of $%.2f today", p.SpentTodayUSD, p.DailyBudgetUSD))
	case p.SpentTodayUSD > 0:
		parts = append(parts, fmt.Sprintf("$%.2f today", p.SpentTodayUSD))
	}
	return strings.Join(parts, " · ")
}

// projectDoing says what a project's goals are up to, in a few words: the wave
// of the goal being built, or how many are waiting for a person.
func (m model) projectDoing(name string) string {
	building, waiting := 0, 0
	wave := ""
	for _, t := range m.status.Threads {
		if t.Project != name {
			continue
		}
		switch t.State {
		case "working", "planning":
			building++
			if t.Wave > 0 && wave == "" {
				wave = fmt.Sprintf("wave %d", t.Wave)
			}
		case "needs you":
			waiting++
		}
	}
	var parts []string
	if building > 0 {
		parts = append(parts, plural(building, "goal")+" building")
	}
	if wave != "" {
		parts = append(parts, wave)
	}
	if waiting > 0 {
		parts = append(parts, plural(waiting, "goal")+" waiting for you")
	}
	if len(parts) == 0 {
		return "idle"
	}
	return strings.Join(parts, ", ")
}

// projectItems is the switcher's rows as popover rows, filtered by what has
// been typed. The two special rows always stay, because "show me everything"
// and "add one" are what a person reaches for when the list is not what they
// wanted. They keep their places at the top and the bottom, so the list never
// reshuffles under the arrow keys.
func (m model) projectItems() []popoverItem {
	type scored struct {
		item  popoverItem
		score int
	}
	var all, add popoverItem
	var matched []scored
	for _, row := range m.projectRows() {
		item := popoverItem{label: row.label, note: row.note}
		switch {
		case row.unified:
			item.shortcut = "all"
			item.run = func(m model) (model, tea.Cmd) { return m.showEveryProject(), nil }
			all = item
		case row.add:
			item.shortcut = "n"
			item.run = func(m model) (model, tea.Cmd) { return m.startAddProject(), nil }
			add = item
		default:
			score, ok := fuzzyScore(m.pop.query, row.match)
			if !ok {
				continue
			}
			name := row.name
			item.shortcut = "enter"
			item.run = func(m model) (model, tea.Cmd) { return m.switchProject(name), nil }
			matched = append(matched, scored{item, score})
		}
	}
	slices.SortStableFunc(matched, func(a, b scored) int { return b.score - a.score })
	items := make([]popoverItem, 0, len(matched)+2)
	items = append(items, all)
	for _, s := range matched {
		items = append(items, s.item)
	}
	return append(items, add)
}

// switchProject makes a project the one the whole screen is looking at: the
// workspace, the feed, the swarm theater and the diffs all follow, and a goal
// typed next goes there.
func (m model) switchProject(name string) model {
	m.active, m.unified, m.thread = name, false, 0
	m.swarmProject = name
	m.pop = popover{}
	m.reply = nil
	m.flash, m.flashOK = "Now looking at "+name+". New goals go there too.", true
	return m
}

// showEveryProject puts the screen back to the unified swarm: every project's
// goals in one list, and every agent in one theater.
func (m model) showEveryProject() model {
	m.active, m.unified, m.thread = "", true, 0
	m.swarmProject = ""
	m.pop = popover{}
	m.reply = nil
	m.flash, m.flashOK = "Showing every project at once.", true
	return m
}

// startAddProject turns the switcher into a two-field form, so a project can be
// added without leaving the screen for a terminal.
func (m model) startAddProject() model {
	m.pop = popover{kind: popoverProjects, standalone: true, adding: true}
	return m
}

// onAddProjectKey handles the keys of the add form: tab moves between the two
// fields, enter adds the project, esc goes back to the list.
func (m model) onAddProjectKey(k tea.KeyMsg) (model, tea.Cmd, bool) {
	switch k.Type {
	case tea.KeyEsc:
		m.pop = popover{kind: popoverProjects, standalone: true}
		return m, nil, true
	case tea.KeyTab, tea.KeyUp, tea.KeyDown:
		m.pop.addField = 1 - m.pop.addField
		return m, nil, true
	case tea.KeyBackspace:
		if m.pop.addField == 0 {
			if r := []rune(m.pop.addPath); len(r) > 0 {
				m.pop.addPath = string(r[:len(r)-1])
			}
		} else if r := []rune(m.pop.addBudget); len(r) > 0 {
			m.pop.addBudget = string(r[:len(r)-1])
		}
		return m, nil, true
	case tea.KeyEnter:
		path := strings.TrimSpace(m.pop.addPath)
		if path == "" {
			m.flash, m.flashOK = "Type the project's folder, or a GitHub link to clone.", false
			return m, nil, true
		}
		budget := strings.TrimSpace(m.pop.addBudget)
		m.pop = popover{}
		m.flash, m.flashOK = "Adding "+path+"…", true
		command := "project add " + path
		if budget != "" {
			command += " " + budget
		}
		return m, m.submit(command, false), true
	case tea.KeySpace:
		if m.pop.addField == 0 {
			m.pop.addPath += " "
		} else {
			m.pop.addBudget += " "
		}
		return m, nil, true
	case tea.KeyRunes:
		if m.pop.addField == 0 {
			m.pop.addPath += string(k.Runes)
		} else {
			m.pop.addBudget += string(k.Runes)
		}
		return m, nil, true
	}
	return m, nil, false
}

// addProjectView draws the two-field form the switcher becomes when a person
// presses n.
func (m model) addProjectView(width int) string {
	field := func(label, value, hint string, picked bool) string {
		mark := "  "
		text := inkStyle.Render(value)
		if value == "" {
			text = dimStyle.Render(hint)
		}
		if picked {
			mark = accentStyle.Render("› ")
			if value == "" {
				text = mutedStyle.Render(hint)
			}
		}
		return mark + mutedStyle.Render(label) + " " + text
	}
	rows := []string{
		mutedStyle.Render("Add a project"),
		field("Folder", m.pop.addPath, "~/code/remy, or https://github.com/you/remy", m.pop.addField == 0),
		field("Budget", m.pop.addBudget, "dollars per day (blank for no project limit)", m.pop.addField == 1),
		dimStyle.Render("tab next field · enter add · esc back"),
	}
	return popoverBox(strings.Join(rows, "\n"), width)
}

// projectSwitcherView draws the switcher: the filter, the rows, and the keys.
func (m model) projectSwitcherView(width, rowLimit int) string {
	items := m.projectItems()
	head := mutedStyle.Render("Projects")
	if m.pop.query != "" {
		head += mutedStyle.Render(" · ") + accentStyle.Render(m.pop.query)
	}
	if len(m.status.Projects) == 0 {
		head += "\n" + dimStyle.Render("No project is registered yet. Press n to add one.")
		return popoverBox(head, width)
	}

	first := min(max(m.pop.cursor-rowLimit+1, 0), max(len(items)-rowLimit, 0))
	rows := []string{head}
	for i := first; i < min(first+rowLimit, len(items)); i++ {
		rows = append(rows, popoverRow(items[i], i == m.pop.cursor, width-4))
	}
	if len(items) > rowLimit {
		rows = append(rows, dimStyle.Render(fmt.Sprintf("%d of %d", m.pop.cursor+1, len(items))))
	}
	rows = append(rows, dimStyle.Render("enter switch · n add · esc close"))
	return popoverBox(strings.Join(rows, "\n"), width)
}

// cycleProject moves to the next or previous project, which is what [ and ] do
// when nothing is being typed. From the unified swarm, ] goes to the first
// project and [ to the last, so the keys always move in the direction pressed.
func (m model) cycleProject(delta int) model {
	n := len(m.status.Projects)
	if n == 0 {
		return m
	}
	at := -1
	for i, p := range m.status.Projects {
		if p.Name == m.active {
			at = i
			break
		}
	}
	switch {
	case m.unified || at < 0:
		if delta > 0 {
			at = 0
		} else {
			at = n - 1
		}
	default:
		at = (at + delta + n) % n
	}
	return m.switchProject(m.status.Projects[at].Name)
}

// projectPill is the header badge that says which project the screen is on, and
// how to change it. It is the one place that answers "where am I?" without
// opening anything.
func (m model) projectPill() string {
	name := m.active
	if m.unified || name == "" {
		name = "All Projects"
	}
	return accentStyle.Render("◈ ") + inkStyle.Render(name) + dimStyle.Render("  ▾  ctrl+p")
}

// projectPillShort is the pill without the key hint, for a header too narrow
// for both the hint and the view names. The help line still names ctrl+p.
func (m model) projectPillShort() string {
	name := m.active
	if m.unified || name == "" {
		name = "All Projects"
	}
	return accentStyle.Render("◈ ") + inkStyle.Render(name)
}

// projectPillWidth is how much room the pill needs, so the header can decide
// whether it fits.
func (m model) projectPillWidth() int { return lipgloss.Width(m.projectPill()) }
