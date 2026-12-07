package tui

import (
	"context"
	"strings"
	"time"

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
	m.prompt, m.cursor, m.pop = "", 0, popover{}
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
		// The switcher, not the Projects view: switching is a thing you do in
		// the middle of something else, and a view would make you leave the
		// goal you were watching to come back to it.
		m.pop = popover{kind: popoverProjects, standalone: true}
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
			m = m.setPrompt("/budget ")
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

	case "look":
		return m.setLook(rest)

	case "font":
		return m.setFont(rest)

	case "clear":
		return m.clearWorkspace()

	case "quit":
		return m, tea.Quit
	}

	m.flash, m.flashOK = "There is no /"+name+" command.", false
	return m, nil
}

// clearWorkspace empties the screen so it reads as a fresh start. It is a
// view operation, not a delete: the tickets, the lessons, the spending and the
// git history are all untouched, and a restart brings the finished goals back.
//
// Only finished goals come off the list. One that is still running, or that
// needs a person, stays visible, because hiding live work would be a way to
// lose it. That is also why the flash line says how many were put away rather
// than claiming the workspace is empty when it is not.
func (m model) clearWorkspace() (model, tea.Cmd) {
	before := len(m.threads())

	m.prompt, m.cursor, m.pop = "", 0, popover{}
	m.starter, m.thread = -1, 0
	m.flash, m.flashRaw, m.flashOK = "", "", false
	m.details, m.invite = false, ""
	m.swarmProject = ""
	m.replaySpeed, m.replayAt, m.replayLast = 0, time.Time{}, time.Time{}
	m.diffs = nil
	m.clearedAt = time.Now()

	hidden := before - len(m.threads())
	switch {
	case before == 0:
		m.flash, m.flashOK = "The workspace is already empty.", true
	case hidden == 0:
		m.flash, m.flashOK = "Cleared the screen. Nothing finished to put away.", true
	default:
		m.flash, m.flashOK = "Cleared "+plural(hidden, "finished goal")+
			". Anything still running stays on screen.", true
	}
	return m, nil
}

// sendGoal starts a new goal from what was typed. When more than one project
// is registered the goal names the active one, so it lands where the person is
// looking rather than wherever the daemon happens to be.
func (m model) sendGoal(text string) (model, tea.Cmd) {
	m.prompt, m.cursor, m.pop = "", 0, popover{}
	// The orchestrator reads the line and the workspace before it answers, so
	// the wait is a second or so rather than instant. Saying so is the
	// difference between a screen that is thinking and a screen that is stuck.
	m.flash, m.flashOK = "Thinking…", true
	// The line goes to the orchestrator as conversation, not straight to the
	// planner: a question or a steering command is answered, and only a real
	// request becomes a goal.
	command := "say " + text
	if len(m.status.Projects) > 1 && m.active != "" {
		command = "say @" + m.active + " " + text
	}
	return m, m.submitReply(command)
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

// setLook changes how the home canvas draws the mark. With no argument it
// lists the looks, so a person can see what is on offer without guessing at
// names.
func (m model) setLook(rest string) (model, tea.Cmd) {
	if rest == "" {
		m.flash, m.flashOK = "Looks: "+strings.Join(artLookNames, ", ")+". Try /look braille.", true
		return m, nil
	}
	look, ok := artLookNamed(rest)
	if !ok {
		m.flash, m.flashOK = "There is no "+rest+" look. Try "+strings.Join(artLookNames, ", ")+".", false
		return m, nil
	}
	m.look = look
	return m.remembered("The mark is drawn in " + look.String() + " now.")
}

// setFont changes the lettering the name is set in. With no argument it lists
// the fonts, which is the only way to find out what they look like.
func (m model) setFont(rest string) (model, tea.Cmd) {
	if rest == "" {
		m.flash, m.flashOK = "Fonts: "+strings.Join(figFontNames, ", ")+". Try /font Slant.", true
		return m, nil
	}
	// Font names have spaces in them, so the whole argument is the name.
	name := strings.TrimSpace(rest)
	if _, ok := figFontFiles[name]; !ok {
		// A name typed in the wrong case is still the name they meant.
		for _, candidate := range figFontNames {
			if strings.EqualFold(candidate, name) {
				name = candidate
				break
			}
		}
	}
	if _, ok := figFontFiles[name]; !ok {
		m.flash, m.flashOK = "There is no "+name+" font. Try "+strings.Join(figFontNames, ", ")+".", false
		return m, nil
	}
	m.font = name
	return m.remembered("The name is set in " + name + " now.")
}

// remembered says what changed and asks the program behind the screen to keep
// the choice for next time. A program that cannot remember still gets the
// change; it just cannot promise it back.
func (m model) remembered(what string) (model, tea.Cmd) {
	m.flash, m.flashOK = what, true
	prefs, ok := m.src.(Preferencer)
	if !ok {
		return m, nil
	}
	if err := prefs.SavePreferences(m.look.String(), m.font); err != nil {
		m.flash, m.flashOK = what+" It could not be saved for next time.", false
		m.flashRaw = err.Error()
	}
	return m, nil
}
