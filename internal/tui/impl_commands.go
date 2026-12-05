package tui

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// The command dispatcher. Everything the command menu offers is understood
// here, in one place, so the menu and a typed command can never drift apart:
// the menu is a shortcut into this function, not a second implementation of
// the same actions.
//
// A command is a line that starts with /. The name is the first word and
// whatever follows is its argument, which is why `/share viewer` and
// `/share` (meaning a collaborator link) both work.

// runCommandLine carries out one line that starts with /. It returns the model
// and any work to start, exactly like a key press.
func (m model) runCommandLine(line string) (model, tea.Cmd) {
	// The line has been read, so the prompt is done with it. Leaving it there
	// would mean the next enter ran the same command again.
	m.prompt, m.pop = "", popover{}
	line = strings.TrimSpace(line)
	name, rest, _ := strings.Cut(strings.TrimPrefix(line, "/"), " ")
	rest = strings.TrimSpace(rest)

	switch name {
	case "new", "goal":
		// The old name stays: a person who learned /goal should not have to
		// relearn it because the menu renamed the row.
		if rest == "" {
			m.flash, m.flashOK = "Type what you want built, then press enter.", true
			return m, nil
		}
		return m.sendGoal(rest)

	case "connect":
		connector, ok := m.src.(Connector)
		if !ok {
			m.flash, m.flashOK = "Run `atrui connect` in a terminal to add a provider.", true
			return m, nil
		}
		m.flash, m.flashOK = "Opening the provider setup…", true
		return m, tea.ExecProcess(connector.ConnectCommand(), func(err error) tea.Msg {
			return connectDoneMsg{err: err}
		})

	case "projects":
		m.view = viewProjects
		return m, nil

	case "swarm":
		m.view = viewSwarm
		return m, nil

	case "share":
		// A link with no role named is the useful default: someone who can
		// watch and add goals, not just watch.
		role := rest
		if role == "" {
			role = "collaborator"
		}
		m.flash, m.flashOK = "Making an invite link…", true
		return m, m.submit("share "+role, true)

	case "budget":
		if rest == "" {
			// Nothing to set yet, so put the person where they can type it.
			m.prompt = "/budget "
			m = m.syncPopover()
			return m, nil
		}
		m.flash, m.flashOK = "Changing the daily cap…", true
		return m, m.submit("budget "+rest, false)

	case "project":
		// The old name, kept for the same reason as /goal. With no argument
		// it opens the view, which is what /projects does.
		if rest == "" {
			m.view = viewProjects
			return m, nil
		}
		return m, m.submit("project "+rest, false)

	case "rollback":
		return m.rollbackSelectedGoal()

	case "update":
		return m.runUpdate()

	case "details":
		m.details = !m.details
		if m.details {
			return m, m.loadDiffs()
		}
		return m, nil

	case "clear":
		m.prompt, m.pop = "", popover{}
		return m, nil

	case "quit":
		return m, tea.Quit
	}

	m.flash, m.flashOK = "There is no /"+name+" command.", false
	return m, nil
}

// sendGoal starts a new goal from what was typed. When more than one project
// is registered the goal names the active one, so it lands where the person is
// looking rather than wherever the daemon happens to be.
func (m model) sendGoal(text string) (model, tea.Cmd) {
	m.prompt, m.pop = "", popover{}
	m.flash, m.flashOK = "Sending your goal…", true
	command := "goal " + text
	if len(m.status.Projects) > 1 && m.active != "" {
		command = "goal @" + m.active + " " + text
	}
	return m, m.submit(command, false)
}

// rollbackSelectedGoal undoes the selected goal's commits.
//
// It is safe in the way that matters: the undo is a new commit, not a rewrite,
// so the work is still in the history and can be brought back. Nothing is
// removed from the person's repository.
func (m model) rollbackSelectedGoal() (model, tea.Cmd) {
	rollbacker, ok := m.src.(Rollbacker)
	if !ok {
		m.flash, m.flashOK = "This source cannot undo a goal.", false
		return m, nil
	}
	goals := m.threads()
	if len(goals) == 0 {
		m.flash, m.flashOK = "There is no goal to undo yet.", true
		return m, nil
	}
	goal := goals[min(m.thread, len(goals)-1)]
	if goal.RolledBack {
		m.flash, m.flashOK = "That goal was already undone.", true
		return m, nil
	}
	m.flash, m.flashOK = "Undoing "+goal.Title+"…", true
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandWait)
		defer cancel()
		text, err := rollbacker.RollbackGoal(ctx, goal.ID, "you")
		return commandDoneMsg{text: text, err: err}
	}
}

// runUpdate hands the terminal to `atrui update` and comes back when it is
// done. The screen steps aside because the update prints what it is doing, and
// a progress line hidden behind a full-screen view would look like a hang.
func (m model) runUpdate() (model, tea.Cmd) {
	updater, ok := m.src.(Updater)
	if !ok {
		m.flash, m.flashOK = "Run `atrui update` in a terminal to install the newest version.", true
		return m, nil
	}
	m.flash, m.flashOK = "Checking for a newer Atrui…", true
	return m, tea.ExecProcess(updater.UpdateCommand(), func(err error) tea.Msg {
		return updateDoneMsg{err: err}
	})
}
