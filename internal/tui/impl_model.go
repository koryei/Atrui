package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

const (
	refreshEvery = time.Second
	commandWait  = 30 * time.Second
	maxPrompt    = 2000
	// spinEvery is how often the working spinner turns. It is fast enough to
	// read as motion and slow enough to cost nothing.
	spinEvery = 90 * time.Millisecond
	// maxDiffFetches is how many changes ctrl+d reads at once, so opening the
	// details never turns into a burst of git calls.
	maxDiffFetches = 8
)

// errNoFileList is what the @ picker says when the source cannot list files.
var errNoFileList = errors.New("this source cannot list files")

type view int

const (
	viewWorkspace view = iota
	viewProviders
	viewProjects
	viewSwarm
	viewCount
)

var viewNames = [viewCount]string{"Workspace", "Providers", "Projects", "Swarm"}

// focus is which pane the next key press acts on, and so which border is
// accent.
type focus int

const (
	focusGoals focus = iota
	focusFeed
	focusComposer
)

// Messages the model reacts to besides key presses.
type (
	tickMsg     time.Time
	spinMsg     struct{}
	snapshotMsg struct {
		status web.Status
		err    error
		// took is how long the status call itself took, which is the only
		// latency the screen is allowed to show.
		took time.Duration
	}
	commandDoneMsg struct {
		text  string
		err   error
		share bool // the text is an invite link
		// reply is true when the text is the orchestrator answering, which is
		// drawn as a card above the prompt rather than a one-line flash.
		reply bool
	}
	connectDoneMsg struct{ err error }
	updateDoneMsg  struct{ err error }
	filesMsg       struct {
		files []string
		err   error
	}
	diffMsg struct {
		commit string
		text   string
		err    error
	}
)

type model struct {
	src     Source
	view    view
	status  web.Status
	loadErr error
	loaded  bool

	prompt string // what is typed in the workspace prompt
	// cursor is where the caret sits in prompt, counted in runes rather than
	// bytes so a name with an accent or an emoji moves one step at a time.
	cursor  int
	thread  int // the selected goal
	project int // the selected project
	// starter is the picked way to start on the home canvas, or -1 for none.
	starter int
	// active names the project new goals go to ("" until one is chosen).
	active string
	// unified shows every project's goals and agents at once, which is what
	// "All Projects" in the switcher picks. It is separate from active so that
	// choosing a project later does not have to guess what was meant.
	unified bool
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
	// details shows the raw text and the change behind feed lines, which are
	// hidden by default.
	details bool
	// clearedAt is when /clear last emptied the screen. Goals finished before
	// it come off the list; nothing is deleted, so a restart brings them back.
	clearedAt time.Time
	// recovery is the two-choice card shown when a goal could not start
	// because the project's tests already fail, and recoverySeen is the goal
	// whose card has already been answered or dismissed.
	recovery     *web.RecoveryView
	recoverySeen string
	// needsSeen is the question the person has already answered, so the card
	// that asks it does not come back on the next refresh while the daemon is
	// still working through the answer.
	needsSeen string

	// reply is the orchestrator's answer to the last thing typed, drawn as a
	// card above the prompt. It is cleared as soon as the person types again,
	// so the screen never fills with old answers.
	reply []string

	// frame turns the working spinner, and spinning says whether its tick is
	// running, so an idle screen costs nothing.
	frame    int
	spinning bool
	// latency is the last measured round trip to the source, in milliseconds.
	latency float64

	// look and font are how the home canvas draws its picture and its name.
	// They are the person's choice, kept for the session and remembered by
	// the program that supplies the screen.
	look artLook
	font string

	// pop is the open @file or /command menu above the composer.
	pop popover
	// files is the project's file list, read once for the @ picker.
	files      []string
	filesErr   error
	filesAsked bool
	// diffs is the change behind each commit, read when ctrl+d asks for it.
	diffs map[string]diffResult

	width, height int
}

func newModel(src Source) model {
	m := model{
		src: src, width: 100, height: 30, starter: -1,
		look: defaultArtLook, font: defaultFigFont,
		diffs: map[string]diffResult{},
	}
	// A program that remembers the person's choice supplies it here, so the
	// screen opens the way they left it.
	if prefs, ok := src.(Preferencer); ok {
		if look, font := prefs.Preferences(); look != "" || font != "" {
			if named, ok := artLookNamed(look); ok {
				m.look = named
			}
			if _, ok := figFontFiles[font]; ok {
				m.font = font
			}
		}
	}
	// A screen attached to a daemon that is already running opens on the
	// project whose folder it was started in, rather than on whichever project
	// comes first.
	if starter, ok := src.(Starter); ok {
		if name := starter.StartProject(); name != "" {
			m.active = name
		}
	}
	return m
}

func (m model) Init() tea.Cmd { return tea.Batch(m.fetch(), tick()) }

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func spin() tea.Cmd {
	return tea.Tick(spinEvery, func(time.Time) tea.Msg { return spinMsg{} })
}

func (m model) fetch() tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s, err := m.src.Snapshot(ctx)
		return snapshotMsg{status: s, err: err, took: time.Since(start)}
	}
}

// submitReply sends a line to the orchestrator as conversation. The answer
// comes back as a card above the prompt rather than a one-line flash, because
// an answer is usually more than one line.
func (m model) submitReply(command string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandWait)
		defer cancel()
		text, err := m.src.Submit(ctx, command)
		return commandDoneMsg{text: text, err: err, reply: true}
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

// loadFiles reads the project's file list for the @ picker.
func (m model) loadFiles() tea.Cmd {
	return func() tea.Msg {
		lister, ok := m.src.(FileLister)
		if !ok {
			return filesMsg{err: errNoFileList}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		files, err := lister.Files(ctx)
		return filesMsg{files: files, err: err}
	}
}

// loadDiffs reads the change behind every step that has one and has not been
// read yet, up to maxDiffFetches at a time.
func (m model) loadDiffs() tea.Cmd {
	differ, ok := m.src.(Differ)
	if !ok {
		return nil
	}
	var cmds []tea.Cmd
	for _, a := range m.status.Activity {
		if a.Commit == "" || len(cmds) == maxDiffFetches {
			continue
		}
		if res, seen := m.diffs[a.Commit]; seen && res.loaded {
			continue
		}
		cmds = append(cmds, m.loadDiff(differ, a.Commit))
	}
	return tea.Batch(cmds...)
}

func (m model) loadDiff(differ Differ, commit string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandWait)
		defer cancel()
		text, err := differ.Diff(ctx, commit)
		return diffMsg{commit: commit, text: text, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case spinMsg:
		if !m.busy() {
			m.spinning = false
			return m, nil
		}
		m.frame++
		return m, spin()
	case replayTickMsg:
		return m.onReplayTick(msg)
	case snapshotMsg:
		m.status, m.loadErr, m.loaded = msg.status, msg.err, true
		m.latency = float64(msg.took) / float64(time.Millisecond)
		m = m.clamp()
		m = m.offerRecovery()
		if m.busy() && !m.spinning {
			m.spinning = true
			return m, spin()
		}
	case filesMsg:
		m.files, m.filesErr, m.filesAsked = msg.files, msg.err, true
	case diffMsg:
		if m.diffs == nil {
			m.diffs = map[string]diffResult{}
		}
		m.diffs[msg.commit] = diffResult{text: msg.text, err: msg.err, loaded: true}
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
		if msg.err != nil {
			m.flash, m.flashOK = "The update did not finish. Press ctrl+d for details.", false
			m.flashRaw = msg.err.Error()
			return m, m.fetch()
		}
		m.flash, m.flashOK = "Atrui is up to date. Restart it to use the new version.", true
		return m, m.fetch()
	case tea.WindowSizeMsg:
		// The real size is used down to a small floor; drawing wider or taller
		// than the terminal would wrap lines and push the prompt off screen.
		m.width, m.height = max(msg.Width, minWidth), max(msg.Height, minHeight)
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
	case msg.reply:
		m.reply = replyLines(msg.text)
		m.flash, m.flashOK = "", true
	case msg.share:
		m.invite, m.flash, m.flashOK = msg.text, "Invite ready. Copy the link above.", true
	default:
		m.flash, m.flashOK = msg.text, true
	}
	return m
}

// clamp keeps the selections inside what exists, since the list changes.
func (m model) clamp() model {
	m.thread = min(max(m.thread, 0), max(len(m.threads())-1, 0))
	m.project = min(max(m.project, 0), max(len(m.status.Projects)-1, 0))
	if m.active == "" && !m.unified && len(m.status.Projects) > 0 {
		m.active = m.status.Projects[0].Name
	}
	return m
}

// threads are the goals of the active project (all of them when only one
// project exists).
func (m model) threads() []web.ThreadView {
	var out []web.ThreadView
	for _, t := range m.status.Threads {
		if !m.unified && len(m.status.Projects) >= 2 && m.active != "" && t.Project != m.active {
			continue
		}
		if m.hiddenByClear(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// hiddenByClear says whether /clear has taken a goal off the screen. Only
// finished goals go: one that is still running, or that needs a person, stays
// visible, because hiding live work would be a way to lose it. A goal with no
// recorded start time also stays, since there is no way to tell whether it
// came before the clear.
func (m model) hiddenByClear(t web.ThreadView) bool {
	if m.clearedAt.IsZero() || t.Created.IsZero() {
		return false
	}
	switch t.State {
	case "working", "planning", "needs you":
		return false
	}
	return t.Created.Before(m.clearedAt)
}

// busy says whether anything is happening right now, which is when the
// spinner turns.
func (m model) busy() bool {
	for _, t := range m.status.Threads {
		if t.State == "working" || t.State == "planning" {
			return true
		}
	}
	for _, a := range m.status.Swarm.Agents {
		if a.State == "working" || a.State == "testing" {
			return true
		}
	}
	return false
}

// focus is the pane the next key press acts on: the composer while something
// is typed or a menu is open, the timeline while the details are unfolded,
// and the goals otherwise.
func (m model) focus() focus {
	switch {
	case m.pop.kind != popoverNone || m.prompt != "":
		return focusComposer
	case m.details:
		return focusFeed
	}
	return focusGoals
}

func (m model) onKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	// ctrl+k opens the command menu from any view, which is the point of it:
	// a person who cannot remember which view holds an action should not have
	// to visit all four to find it.
	if k.Type == tea.KeyCtrlK {
		m.view = viewWorkspace
		m.pop = popover{kind: popoverCommands, standalone: true}
		return m, nil
	}
	// ctrl+p opens the project switcher from any view, for the same reason:
	// changing which project you are looking at should not mean leaving the
	// goal you were watching.
	if k.Type == tea.KeyCtrlP {
		m.view = viewWorkspace
		m.pop = popover{kind: popoverProjects, standalone: true}
		return m, nil
	}
	// An open popover takes tab and the arrows before the views do.
	if m.view == viewWorkspace && m.pop.kind != popoverNone {
		return m.onWorkspaceKey(k)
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
	// An open popover takes the arrows, tab, enter and esc before the
	// workspace does.
	if m.pop.kind != popoverNone {
		if next, cmd, handled := m.onPopoverKey(k); handled {
			return next, cmd
		}
	}
	switch k.Type {
	case tea.KeyEnter:
		// On the home canvas, enter takes the picked starter into the prompt
		// so it can be changed before it is sent.
		if m.homeShown() && m.prompt == "" && m.starter >= 0 {
			m = m.setPrompt(starterPrompts[m.starter])
			m.starter = -1
			return m, nil
		}
		line := strings.TrimSpace(m.prompt)
		if line == "" {
			return m, nil
		}
		// A line that starts with / is a command, not a goal. Without this
		// check a typed /connect would be sent as the goal "/connect".
		if strings.HasPrefix(line, "/") {
			return m.runCommandLine(line)
		}
		return m.sendGoal(line)
	case tea.KeyEsc:
		m.prompt, m.cursor, m.flash, m.pop, m.starter, m.reply = "", 0, "", popover{}, -1, nil
	case tea.KeyLeft:
		m.cursor = max(m.caret()-1, 0)
	case tea.KeyRight:
		m.cursor = min(m.caret()+1, len(m.promptRunes()))
	case tea.KeyHome, tea.KeyCtrlA:
		m.cursor = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		m.cursor = len(m.promptRunes())
	case tea.KeyDelete:
		if m.pop.standalone {
			break
		}
		m = m.deleteAtCaret()
		m = m.syncPopover()
	case tea.KeyUp:
		if m.homeShown() {
			m.starter = max(m.starter-1, 0)
			break
		}
		m.thread = max(m.thread-1, 0)
	case tea.KeyDown:
		if m.homeShown() {
			m.starter = min(m.starter+1, len(starterPrompts)-1)
			break
		}
		m.thread = min(m.thread+1, max(len(m.threads())-1, 0))
	case tea.KeyBackspace:
		if m.pop.standalone {
			if r := []rune(m.pop.query); len(r) > 0 {
				m.pop.query = string(r[:len(r)-1])
			}
			break
		}
		m = m.deleteBeforeCaret()
		m = m.syncPopover()
	case tea.KeyCtrlU:
		m.prompt, m.cursor, m.pop, m.reply = "", 0, popover{}, nil
	case tea.KeyCtrlD:
		m.details = !m.details
		if m.details {
			return m, m.loadDiffs()
		}
	case tea.KeyCtrlB:
		// The one command with no other key: change a project's daily cap.
		m = m.setPrompt("/budget ")
		m = m.syncPopover()
	case tea.KeySpace:
		if m.pop.standalone {
			m.pop.query += " "
			break
		}
		m = m.insertAtCaret(" ")
		m = m.syncPopover()
	case tea.KeyRunes:
		if m.pop.standalone {
			m.pop.query += string(k.Runes)
			break
		}
		// With nothing typed yet, 1, 2, 3 and 4 switch views, as on the others,
		// and [ and ] move between projects. Both only apply to an empty
		// prompt, so a goal that contains a bracket is still just a goal.
		if m.prompt == "" && len(k.Runes) == 1 {
			// A goal that is waiting for a person takes the number keys
			// first: the card on screen names them, and answering it is more
			// urgent than changing view.
			if verb, ok := m.needsChoiceAt(k.Runes[0]); ok {
				return m.answerNeeds(verb)
			}
			switch k.Runes[0] {
			case '[':
				return m.cycleProject(-1), nil
			case ']':
				return m.cycleProject(1), nil
			}
			if next, ok := m.switchTo(string(k.Runes)); ok {
				return next, nil
			}
		}
		m.flash, m.starter, m.reply = "", -1, nil
		m = m.insertAtCaret(string(k.Runes))
		m = m.syncPopover()
	}
	m, cmd := m.startFileFetch()
	return m, cmd
}

// startFileFetch reads the project's files the first time the @ picker opens.
func (m model) startFileFetch() (model, tea.Cmd) {
	if m.pop.kind != popoverFiles || m.filesAsked {
		return m, nil
	}
	m.filesAsked = true
	return m, m.loadFiles()
}

// promptRunes is the prompt as runes, which is the unit the caret counts in.
func (m model) promptRunes() []rune { return []rune(m.prompt) }

// caret is the cursor held inside the prompt. A stale value can never point
// past the end, so every edit below can trust it.
func (m model) caret() int { return min(max(m.cursor, 0), len(m.promptRunes())) }

// setPrompt replaces the whole line and puts the caret at its end, which is
// where it belongs after the program fills the line in.
func (m model) setPrompt(text string) model {
	m.prompt = text
	m.cursor = len([]rune(text))
	return m
}

// insertAtCaret puts text where the caret is and leaves the caret after it, so
// typing in the middle of a line reads the way it does in any other editor.
// Line breaks become spaces, because a pasted paragraph is still one goal.
func (m model) insertAtCaret(text string) model {
	text = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(text)
	r := m.promptRunes()
	at := m.caret()
	added := []rune(text)
	if len(r)+len(added) > maxPrompt {
		return m
	}
	m.prompt = string(r[:at]) + text + string(r[at:])
	m.cursor = at + len(added)
	return m
}

// deleteBeforeCaret removes the rune to the left of the caret, which is what
// backspace does.
func (m model) deleteBeforeCaret() model {
	r := m.promptRunes()
	at := m.caret()
	if at == 0 {
		return m
	}
	m.prompt = string(r[:at-1]) + string(r[at:])
	m.cursor = at - 1
	return m
}

// deleteAtCaret removes the rune under the caret, which is what the delete key
// does. It is the one edit that leaves the caret where it is.
func (m model) deleteAtCaret() model {
	r := m.promptRunes()
	at := m.caret()
	if at >= len(r) {
		return m
	}
	m.prompt = string(r[:at]) + string(r[at+1:])
	return m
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
