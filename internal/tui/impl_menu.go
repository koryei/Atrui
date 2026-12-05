package tui

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// menuItem is one action the command menu offers.
type menuItem struct {
	// name is what is typed to reach it, for example "/new".
	name string
	// title says what it does, in plain words.
	title string
	// hint says what happens next, shown beside the selected row.
	hint string
}

// menuItems is every action, in the order the menu shows them. The order is
// the order a person usually needs them: start something, connect a service,
// choose where it goes, watch it, share it, then the housekeeping.
var menuItems = []menuItem{
	{"/new", "Start a new goal", "type what you want built"},
	{"/connect", "Connect or manage AI providers & keys", "a key, a login or a gateway"},
	{"/projects", "Switch or add a project", "choose where new goals go"},
	{"/swarm", "Open Live Swarm Theater", "every agent at work, side by side"},
	{"/share", "Generate remote/collaborator link", "app.atrui.tech"},
	{"/budget", "Adjust daily spending caps", "project and dollars per day"},
	{"/rollback", "Undo last goal wave safely", "reverts the selected goal's commits"},
	{"/update", "Check for & install latest Atrui update", "replaces the program in one step"},
}

// menu is the command palette: whether it is open, what has been typed to
// filter it, and which row is selected.
type menu struct {
	open   bool
	filter string
	cursor int
}

// matches are the actions whose name or title contains what has been typed, in
// menu order. An empty filter matches everything.
func (m menu) matches() []menuItem {
	q := strings.ToLower(strings.TrimSpace(m.filter))
	if q == "" {
		return menuItems
	}
	var out []menuItem
	for _, item := range menuItems {
		if strings.Contains(strings.ToLower(item.name), q) || strings.Contains(strings.ToLower(item.title), q) {
			out = append(out, item)
		}
	}
	return out
}

// selected is the action the cursor is on, if any.
func (m menu) selected() (menuItem, bool) {
	list := m.matches()
	if m.cursor < 0 || m.cursor >= len(list) {
		return menuItem{}, false
	}
	return list[m.cursor], true
}

// openMenu shows the menu with nothing typed.
func (m model) openMenu() model {
	m.menu = menu{open: true}
	return m
}

// closeMenu hides the menu and forgets what was typed.
func (m model) closeMenu() model {
	m.menu = menu{}
	return m
}

// onMenuKey handles a key while the menu is open. The menu owns every key
// except ctrl+c, so a stray letter filters the list instead of reaching the
// view underneath.
func (m model) onMenuKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		return m.closeMenu(), nil
	case tea.KeyEnter:
		item, ok := m.menu.selected()
		if !ok {
			return m, nil
		}
		return m.runMenuItem(item)
	case tea.KeyUp:
		m.menu.cursor = max(m.menu.cursor-1, 0)
	case tea.KeyDown:
		m.menu.cursor = min(m.menu.cursor+1, max(len(m.menu.matches())-1, 0))
	case tea.KeyBackspace:
		if r := []rune(m.menu.filter); len(r) > 0 {
			m.menu.filter, m.menu.cursor = string(r[:len(r)-1]), 0
		}
	case tea.KeyCtrlU:
		m.menu.filter, m.menu.cursor = "", 0
	case tea.KeySpace:
		m.menu.filter, m.menu.cursor = m.menu.filter+" ", 0
	case tea.KeyRunes:
		m.menu.filter, m.menu.cursor = m.menu.filter+string(k.Runes), 0
	}
	return m, nil
}

// runMenuItem carries out one action from the menu.
func (m model) runMenuItem(item menuItem) (tea.Model, tea.Cmd) {
	m = m.closeMenu()
	switch item.name {
	case "/new":
		m.view, m.prompt, m.promptPrefix = viewWorkspace, "", ""
		m.flash, m.flashOK = "Type what you want built, then press enter.", true
	case "/connect":
		m.view = viewProviders
		if connector, ok := m.src.(Connector); ok {
			return m, tea.ExecProcess(connector.ConnectCommand(), func(err error) tea.Msg { return connectDoneMsg{err: err} })
		}
		m.flash, m.flashOK = "Run `atrui connect` in a terminal to add a provider.", true
	case "/projects":
		m.view = viewProjects
	case "/swarm":
		m.view = viewSwarm
	case "/share":
		m.flash, m.flashOK = "Making a link that can add goals…", true
		return m, m.submit("share collaborator", true)
	case "/budget":
		m.view, m.prompt, m.promptPrefix = viewWorkspace, "", "budget "
		m.flash, m.flashOK = "Type the project and its dollars per day, for example: shop 20", true
	case "/rollback":
		return m.rollbackSelectedGoal()
	case "/update":
		return m.runUpdate()
	}
	return m, nil
}

// rollbackSelectedGoal undoes the commits of the goal the workspace has
// selected, when the program can do that.
func (m model) rollbackSelectedGoal() (tea.Model, tea.Cmd) {
	threads := m.threads()
	if m.thread < 0 || m.thread >= len(threads) {
		m.flash, m.flashOK = "Pick a goal first, then run /rollback.", false
		return m, nil
	}
	goal := threads[m.thread]
	if !goal.CanRollback {
		m.flash, m.flashOK = "“"+goal.Title+"” cannot be undone now. It may already be on main.", false
		return m, nil
	}
	rollbacker, ok := m.src.(Rollbacker)
	if !ok {
		m.flash, m.flashOK = "Run `atrui` from a project to undo a goal.", false
		return m, nil
	}
	m.flash, m.flashOK = "Undoing “"+goal.Title+"”…", true
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandWait)
		defer cancel()
		text, err := rollbacker.RollbackGoal(ctx, goal.ID, "")
		return commandDoneMsg{text: text, err: err}
	}
}

// runUpdate runs the program's own updater with the screen stepped aside.
func (m model) runUpdate() (tea.Model, tea.Cmd) {
	updater, ok := m.src.(Updater)
	if !ok {
		m.flash, m.flashOK = "Run `atrui update` in a terminal to install the newest version.", true
		return m, nil
	}
	return m, tea.ExecProcess(updater.UpdateCommand(), func(err error) tea.Msg { return updateDoneMsg{err: err} })
}

// menuView draws the command palette: a bordered list of every action, with
// the selected row in amber and what happens next in a quiet grey.
func (m model) menuView() string {
	list := m.menu.matches()
	var b strings.Builder
	b.WriteString(amberStyle.Render("◈") + " " + boldStyle.Render("Commands"))
	if m.menu.filter != "" {
		b.WriteString(mutedStyle.Render("   filter: ") + m.menu.filter)
	}
	b.WriteString("\n\n")

	if len(list) == 0 {
		b.WriteString(mutedStyle.Render("Nothing matches. Press esc to close.") + "\n")
	}
	for i, item := range list {
		marker, name, title := "  ", mutedStyle.Render(item.name), item.title
		if i == m.menu.cursor {
			marker = amberStyle.Render("› ")
			name = amberStyle.Bold(true).Render(item.name)
			title = boldStyle.Render(item.title)
		}
		line := marker + lipgloss.NewStyle().Width(11).Render(name) + " " + title
		if i == m.menu.cursor && item.hint != "" {
			line += mutedStyle.Render("  " + item.hint)
		}
		b.WriteString(clip(line, m.width-4) + "\n")
	}

	b.WriteString("\n" + mutedStyle.Render("type to filter · ↑↓ choose · enter run · esc close"))
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(amber).
		Width(m.width - 2).
		Render(b.String())
}
