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
	commandWait  = 2 * time.Minute // a goal waits for the orchestrator model
)

type tab int

const (
	tabThreads tab = iota
	tabProjects
	tabAccounts
	tabCount
)

var tabNames = [tabCount]string{"Live Threads", "Multi-Project Queue", "10-Account Burn & Cache Meter"}

// Messages the model reacts to besides key presses.
type (
	tickMsg     time.Time
	snapshotMsg struct {
		status web.Status
		err    error
	}
	commandDoneMsg struct {
		text string
		err  error
	}
)

type model struct {
	src     Source
	tab     tab
	status  web.Status
	loadErr error
	loaded  bool

	typing  bool   // the command bar is open
	input   string // what has been typed in it
	message string // the last command's answer
	width   int
}

func newModel(src Source) model { return model{src: src, width: 100} }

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

func (m model) submit(command string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandWait)
		defer cancel()
		text, err := m.src.Submit(ctx, command)
		return commandDoneMsg{text: text, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case snapshotMsg:
		m.status, m.loadErr, m.loaded = msg.status, msg.err, true
	case commandDoneMsg:
		m.message = msg.text
		if msg.err != nil {
			m.message = "error: " + msg.err.Error()
		}
	case tea.WindowSizeMsg:
		m.width = max(msg.Width, 60)
	case tea.KeyMsg:
		return m.onKey(msg)
	}
	return m, nil
}

func (m model) onKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if m.typing {
		return m.onTyping(k)
	}
	switch k.String() {
	case "q":
		return m, tea.Quit
	case ":":
		m.typing, m.input = true, ""
	case "1":
		m.tab = tabThreads
	case "2":
		m.tab = tabProjects
	case "3":
		m.tab = tabAccounts
	case "tab", "right":
		m.tab = (m.tab + 1) % tabCount
	case "shift+tab", "left":
		m.tab = (m.tab + tabCount - 1) % tabCount
	}
	return m, nil
}

func (m model) onTyping(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEsc:
		m.typing = false
	case tea.KeyEnter:
		command := strings.TrimSpace(m.input)
		m.typing, m.input = false, ""
		if command == "" {
			return m, nil
		}
		m.message = "working on: " + command
		return m, m.submit(command)
	case tea.KeyBackspace:
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
	case tea.KeySpace:
		m.input += " "
	case tea.KeyRunes:
		m.input += string(k.Runes)
	}
	return m, nil
}
