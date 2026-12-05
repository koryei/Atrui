package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

const (
	refreshEvery = time.Second
	commandWait  = 30 * time.Second
	maxPrompt    = 2000
)

type view int

const (
	viewWorkspace view = iota
	viewProviders
	viewProjects
	viewSwarm
	viewCount
)

var viewNames = [viewCount]string{"Workspace", "Providers", "Projects", "Swarm"}

// Messages the model reacts to besides key presses.
type (
	tickMsg     time.Time
	snapshotMsg struct {
		status web.Status
		err    error
	}
	commandDoneMsg struct {
		text  string
		err   error
		share bool // the text is an invite link
	}
	connectDoneMsg struct{ err error }
	updateDoneMsg  struct{ err error }
)

type model struct {
	src     Source
	view    view
	status  web.Status
	loadErr error
	loaded  bool

	prompt string // what is typed in the workspace prompt
	// promptPrefix is put in front of what is typed before it is sent, so the
	// same box can ask for a goal or for a spending limit. It is empty for a
	// goal, which is the usual case.
	promptPrefix string
	thread       int // the selected goal
	project      int // the selected project
	// active names the project new goals go to ("" until one is chosen).
	active  string
	flash   string // the last answer or problem, shown once
	flashOK bool
	// flashRaw is the technical text behind a problem. It shows only after
	// ctrl+d, never in the main view.
	flashRaw string
	invite   string // the newest invite link made on the Projects view
	// swarmProject limits the Swarm view to one project ("" shows them all).
	swarmProject string
	// The replay on the Swarm view: its speed (0 is live, else 1, 5 or 20),
	// the moment of the past it shows, the real time of its last tick, and a
	// number that lets an old replay's ticks be told from the current one's.
	replaySpeed int
	replayAt    time.Time
	replayLast  time.Time
	replayGen   int
	// details shows the raw text behind feed lines (such as error messages),
	// which is hidden by default.
	details bool
	// menu is the command palette, opened with / or ctrl+k.
	menu menu

	width, height int
}

func newModel(src Source) model { return model{src: src, width: 100, height: 30} }

func (m model) Init() tea.Cmd { return tea.Batch(m.fetch(), tick()) }

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) fetch() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s, err := m.src.Snapshot(ctx)
		return snapshotMsg{status: s, err: err}
	}
}

func (m model) submit(command string, share bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandWait)
		defer cancel()
		text, err := m.src.Submit(ctx, command)
		return commandDoneMsg{text: text, err: err, share: share}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case replayTickMsg:
		return m.onReplayTick(msg)
	case snapshotMsg:
		m.status, m.loadErr, m.loaded = msg.status, msg.err, true
		m = m.clamp()
	case commandDoneMsg:
		return m.onCommandDone(msg), nil
	case connectDoneMsg:
		m.flashRaw = ""
		m.flash, m.flashOK = "Back from connecting. New providers show up in a moment.", true
		if msg.err != nil {
			m.flash, m.flashOK = "That provider could not be connected. Press ctrl+d for details.", false
			m.flashRaw = msg.err.Error()
		}
		return m, m.fetch()
	case updateDoneMsg:
		m.flashRaw = ""
		m.flash, m.flashOK = "Back from updating. Restart Atrui to use the new version.", true
		if msg.err != nil {
			m.flash, m.flashOK = "The update did not finish. Press ctrl+d for details.", false
			m.flashRaw = msg.err.Error()
		}
		return m, m.fetch()
	case tea.WindowSizeMsg:
		m.width, m.height = max(msg.Width, 60), max(msg.Height, 16)
	case tea.KeyMsg:
		return m.onKey(msg)
	}
	return m, nil
}

func (m model) onCommandDone(msg commandDoneMsg) model {
	m.flashRaw = ""
	switch {
	case msg.err != nil:
		m.flash, m.flashOK = msg.err.Error(), false
	case msg.share:
		// The link is drawn on the Projects view, so go there: "copy the link
		// above" has to be true wherever the share was started from.
		m.invite, m.flash, m.flashOK = msg.text, "Invite ready. Copy the link above.", true
		m.view = viewProjects
	default:
		m.flash, m.flashOK = msg.text, true
	}
	return m
}

// clamp keeps the selections inside what exists, since the list changes.
func (m model) clamp() model {
	m.thread = min(max(m.thread, 0), max(len(m.threads())-1, 0))
	m.project = min(max(m.project, 0), max(len(m.status.Projects)-1, 0))
	if m.active == "" && len(m.status.Projects) > 0 {
		m.active = m.status.Projects[0].Name
	}
	return m
}

// threads are the goals of the active project (all of them when only one
// project exists).
func (m model) threads() []web.ThreadView {
	if len(m.status.Projects) < 2 || m.active == "" {
		return m.status.Threads
	}
	var out []web.ThreadView
	for _, t := range m.status.Threads {
		if t.Project == m.active {
			out = append(out, t)
		}
	}
	return out
}

func (m model) onKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	// The command menu owns every key while it is open, so a stray letter
	// filters the list instead of reaching the view underneath.
	if m.menu.open {
		if k.String() == "ctrl+k" {
			return m.closeMenu(), nil
		}
		return m.onMenuKey(k)
	}
	// ctrl+k opens the menu from anywhere. A bare "/" opens it only when
	// nothing is being typed, so a path such as src/main.go can still be
	// typed into the prompt.
	if k.String() == "ctrl+k" || (k.String() == "/" && m.prompt == "") {
		return m.openMenu(), nil
	}
	switch k.String() {
	case "tab":
		m.view = (m.view + 1) % viewCount
		return m, nil
	case "shift+tab":
		m.view = (m.view + viewCount - 1) % viewCount
		return m, nil
	}
	switch m.view {
	case viewWorkspace:
		return m.onWorkspaceKey(k)
	case viewProviders:
		return m.onProvidersKey(k)
	case viewSwarm:
		return m.onSwarmKey(k)
	}
	return m.onProjectsKey(k)
}

// switchTo handles the 1, 2, 3, 4 keys shared by every view.
func (m model) switchTo(key string) (model, bool) {
	switch key {
	case "1":
		m.view = viewWorkspace
	case "2":
		m.view = viewProviders
	case "3":
		m.view = viewProjects
	case "4":
		m.view = viewSwarm
	default:
		return m, false
	}
	return m, true
}

func (m model) onWorkspaceKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEnter:
		text := strings.TrimSpace(m.prompt)
		if text == "" {
			return m, nil
		}
		// The prefix decides what the box is asking for: a goal, or a
		// spending limit when /budget opened it.
		command, said := "goal "+text, "Sending your goal…"
		switch {
		case m.promptPrefix != "":
			command, said = m.promptPrefix+text, "Saving the new limit…"
		case len(m.status.Projects) > 1 && m.active != "":
			command = "goal @" + m.active + " " + text
		}
		m.prompt, m.promptPrefix = "", ""
		m.flash, m.flashOK = said, true
		return m, m.submit(command, false)
	case tea.KeyEsc:
		m.prompt, m.promptPrefix, m.flash = "", "", ""
	case tea.KeyUp:
		m.thread = max(m.thread-1, 0)
	case tea.KeyDown:
		m.thread = min(m.thread+1, max(len(m.threads())-1, 0))
	case tea.KeyBackspace:
		if r := []rune(m.prompt); len(r) > 0 {
			m.prompt = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		m.prompt = ""
	case tea.KeyCtrlD:
		m.details = !m.details
	case tea.KeySpace:
		m.prompt = appendPrompt(m.prompt, " ")
	case tea.KeyRunes:
		// With nothing typed yet, 1, 2, 3 and 4 switch views, as on the others.
		if m.prompt == "" && len(k.Runes) == 1 {
			if next, ok := m.switchTo(string(k.Runes)); ok {
				return next, nil
			}
		}
		m.flash = ""
		m.prompt = appendPrompt(m.prompt, string(k.Runes))
	}
	return m, nil
}

// appendPrompt adds typed or pasted text, turning line breaks into spaces so a
// pasted paragraph stays one goal.
func appendPrompt(prompt, text string) string {
	text = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(text)
	if len([]rune(prompt))+len([]rune(text)) > maxPrompt {
		return prompt
	}
	return prompt + text
}

func (m model) onProvidersKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if next, ok := m.switchTo(k.String()); ok {
		return next, nil
	}
	switch k.String() {
	case "q":
		return m, tea.Quit
	case "esc":
		m.flash = ""
	case "+", "c", "enter":
		if connector, ok := m.src.(Connector); ok {
			return m, tea.ExecProcess(connector.ConnectCommand(), func(err error) tea.Msg { return connectDoneMsg{err: err} })
		}
		m.flash, m.flashOK = "Run `atrui connect` in a terminal to add a provider.", true
	}
	return m, nil
}

func (m model) onProjectsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if next, ok := m.switchTo(k.String()); ok {
		return next, nil
	}
	switch k.String() {
	case "q":
		return m, tea.Quit
	case "esc":
		m.flash = ""
	case "up", "k":
		m.project = max(m.project-1, 0)
	case "down", "j":
		m.project = min(m.project+1, max(len(m.status.Projects)-1, 0))
	case "enter":
		if m.project < len(m.status.Projects) {
			m.active = m.status.Projects[m.project].Name
			m.thread = 0
			m.flash, m.flashOK = "New goals now go to "+m.active+".", true
		}
	case "s":
		m.flash, m.flashOK = "Making a look-only link…", true
		return m, m.submit("share viewer", true)
	case "a":
		m.flash, m.flashOK = "Making a link that can add goals…", true
		return m, m.submit("share collaborator", true)
	}
	return m, nil
}
