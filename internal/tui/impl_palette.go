package tui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The popovers are the two things that appear above the composer while a
// person types: the file picker after @, and the command menu after /. Both
// filter as you type, both take the arrow keys, and both insert on tab or
// enter, so a goal can point at a file without typing its whole path.

const (
	// popoverRows is how many rows a popover shows at once.
	popoverRows = 8
	// popoverMax is how many matches are kept before the list is cut. The
	// picker only ever draws popoverRows of them.
	popoverMax = 60
)

type popoverKind int

const (
	popoverNone popoverKind = iota
	popoverFiles
	popoverCommands
	popoverProjects
	popoverRecovery
)

// popover is the open menu: which one, what has been typed after the trigger,
// where the trigger starts in the prompt, and which row is picked.
type popover struct {
	kind   popoverKind
	query  string
	start  int
	cursor int
	// standalone is true when the menu was opened with ctrl+k rather than by
	// typing /. A standalone menu is not derived from the prompt, so it stays
	// open while its own filter is typed and closes only on a choice or esc.
	standalone bool

	// The project switcher's add form: adding is true while it is collecting a
	// new project, addField is which of the two fields is being typed in, and
	// addPath and addBudget are what has been typed so far.
	adding    bool
	addField  int
	addPath   string
	addBudget string
}

// popoverItem is one row of a popover.
type popoverItem struct {
	// label is what the row says, for example "@internal/tui/impl_view.go".
	label string
	// note is the quiet second column, for example "go" or "start a goal".
	note string
	// shortcut is the key that does the same thing, right-aligned.
	shortcut string
	// insert replaces the trigger and whatever was typed after it.
	insert string
	// run does the row's action straight away, for commands that need nothing
	// typed after them. When it is nil the row is inserted into the prompt
	// instead, because the command is not finished without an argument.
	run func(model) (model, tea.Cmd)
}

// command is one row of the command menu. Every command has a key that does
// the same thing, so the menu teaches the keyboard rather than replacing it.
type command struct {
	name     string
	about    string
	shortcut string
	// takesArg adds a space after the name when it is inserted, because the
	// command is not finished until something is typed after it.
	takesArg bool
}

// commands is every action the menu offers, in the order they are worth
// learning. The order is deliberate: the first three are what a new person
// needs, and the rest are what they reach for once the first goal is running.
var commands = []command{
	{"new", "start a new goal", "enter", true},
	{"connect", "connect or manage AI providers and keys", "+", false},
	{"projects", "switch or add a project", "3", false},
	{"swarm", "open the live swarm theater", "4", false},
	{"share", "make a remote or collaborator link", "s a", true},
	{"budget", "adjust a project's daily spending cap", "ctrl+b", true},
	{"rollback", "undo the selected goal's changes", "", false},
	{"update", "check for and install the latest Atrui", "", false},
	{"details", "show raw text and diffs", "ctrl+d", false},
	{"look", "change how the mark is drawn", "", true},
	{"font", "change the lettering of the name", "", true},
	{"clear", "empty the screen, keeping the project's memory", "", false},
	{"quit", "quit Atrui", "ctrl+c", false},
}

// syncPopover reopens, refilters or closes the popover after the prompt
// changed. The trigger is the word the caret sits in: @ anywhere, / only at
// the very start of the line.
func (m model) syncPopover() model {
	if m.pop.standalone {
		// A menu opened with ctrl+k is not derived from the prompt, so typing
		// in it must not close it.
		return m
	}
	// The token being typed is the one the caret sits in, not the one at the
	// end of the line, so editing an @file in the middle of a sentence still
	// offers the right files.
	r := []rune(m.prompt)
	at := m.caret()
	start := at
	for start > 0 && !unicode.IsSpace(r[start-1]) {
		start--
	}
	token := string(r[start:at])
	switch {
	case strings.HasPrefix(token, "@"):
		m.pop = popover{kind: popoverFiles, query: token[1:], start: start}
	case start == 0 && strings.HasPrefix(token, "/"):
		m.pop = popover{kind: popoverCommands, query: token[1:], start: start}
	default:
		m.pop = popover{}
	}
	return m
}

// popoverItems is the filtered list the open popover shows.
func (m model) popoverItems() []popoverItem {
	switch m.pop.kind {
	case popoverFiles:
		return m.fileItems()
	case popoverCommands:
		return commandItems(m.pop.query)
	case popoverProjects:
		return m.projectItems()
	case popoverRecovery:
		return m.recoveryItems()
	}
	return nil
}

// fileItems is the project's files that match what was typed after @, best
// match first.
func (m model) fileItems() []popoverItem {
	type scored struct {
		item  popoverItem
		score int
	}
	var out []scored
	for _, path := range m.files {
		score, ok := fuzzyScore(m.pop.query, path)
		if !ok {
			continue
		}
		out = append(out, scored{popoverItem{
			label:  "@" + path,
			note:   fileKind(path),
			insert: "@" + path + " ",
		}, score})
	}
	slices.SortStableFunc(out, func(a, b scored) int { return b.score - a.score })
	items := make([]popoverItem, 0, min(len(out), popoverMax))
	for _, s := range out[:min(len(out), popoverMax)] {
		items = append(items, s.item)
	}
	return items
}

// commandItems is the commands that match what was typed after /. They keep
// the order they are declared in, which is the order they are worth learning.
func commandItems(query string) []popoverItem {
	var items []popoverItem
	for _, c := range commands {
		if _, ok := fuzzyScore(query, c.name); !ok {
			continue
		}
		insert := "/" + c.name
		if c.takesArg {
			insert += " "
		}
		item := popoverItem{
			label:    "/" + c.name,
			note:     c.about,
			shortcut: c.shortcut,
			insert:   insert,
		}
		if !c.takesArg {
			// A command that needs nothing typed runs on enter. It goes
			// through the same dispatcher a typed command uses, so the menu
			// can never do something the typed form does not.
			name := c.name
			item.run = func(m model) (model, tea.Cmd) { return m.runCommandLine("/" + name) }
		}
		items = append(items, item)
	}
	return items
}

// onPopoverKey handles the keys the open popover takes. It reports whether it
// used the key, so the workspace can carry on with the rest.
func (m model) onPopoverKey(k tea.KeyMsg) (model, tea.Cmd, bool) {
	// The switcher's add form takes every key while it is open, because its
	// two fields are free text.
	if m.pop.kind == popoverProjects && m.pop.adding {
		return m.onAddProjectKey(k)
	}
	// n starts the add form from the switcher, which is the one key the
	// switcher adds to the usual menu keys.
	if m.pop.kind == popoverProjects && k.Type == tea.KeyRunes && string(k.Runes) == "n" {
		return m.startAddProject(), nil, true
	}
	items := m.popoverItems()
	switch k.Type {
	case tea.KeyUp:
		m.pop.cursor = max(m.pop.cursor-1, 0)
		return m, nil, true
	case tea.KeyDown:
		m.pop.cursor = min(m.pop.cursor+1, max(len(items)-1, 0))
		return m, nil, true
	case tea.KeyTab, tea.KeyEnter:
		if len(items) == 0 {
			return m, nil, false
		}
		picked := items[min(m.pop.cursor, len(items)-1)]
		if picked.run != nil {
			// The row does its own work, so the menu closes first and the
			// action sees a clean screen.
			m.pop = popover{}
			next, cmd := picked.run(m)
			return next, cmd, true
		}
		return m.insertPopover(picked), nil, true
	case tea.KeyEsc:
		if m.pop.kind == popoverRecovery {
			return m.dismissRecovery(), nil, true
		}
		m.pop = popover{}
		return m, nil, true
	}
	return m, nil, false
}

// insertPopover puts the picked row where the trigger was, keeps whatever came
// after the caret, and leaves the caret at the end of what it inserted.
func (m model) insertPopover(item popoverItem) model {
	r := []rune(m.prompt)
	at := m.caret()
	start := min(m.pop.start, at)
	m.prompt = string(r[:start]) + item.insert + string(r[at:])
	m.cursor = start + len([]rune(item.insert))
	m.pop = popover{}
	return m
}

// popoverView draws the open popover, or nothing when it is closed.
func (m model) popoverView(width int) string { return m.popoverViewRows(width, popoverRows) }

// popoverViewRows is popoverView with a limit on how many list rows it may
// show, for a short terminal that cannot spare the usual eight.
func (m model) popoverViewRows(width, rowLimit int) string {
	if m.pop.kind == popoverNone {
		return ""
	}
	if m.pop.kind == popoverProjects {
		if m.pop.adding {
			return m.addProjectView(width)
		}
		return m.projectSwitcherView(width, rowLimit)
	}
	if m.pop.kind == popoverRecovery {
		return m.recoveryView(width)
	}
	items := m.popoverItems()
	title := "Files"
	if m.pop.kind == popoverCommands {
		title = "Commands"
	}
	head := mutedStyle.Render(title)
	if m.pop.query != "" {
		head += mutedStyle.Render(" · ") + accentStyle.Render(m.pop.query)
	}
	if len(items) == 0 {
		head += "\n" + dimStyle.Render(m.emptyPopover())
		return popoverBox(head, width)
	}

	// Keep the picked row in view when the list is longer than the box.
	first := min(max(m.pop.cursor-rowLimit+1, 0), max(len(items)-rowLimit, 0))
	rows := []string{head}
	for i := first; i < min(first+rowLimit, len(items)); i++ {
		rows = append(rows, popoverRow(items[i], i == m.pop.cursor, width-4))
	}
	if len(items) > rowLimit {
		rows = append(rows, dimStyle.Render(fmt.Sprintf("%d of %d", m.pop.cursor+1, len(items))))
	}
	return popoverBox(strings.Join(rows, "\n"), width)
}

// emptyPopover says why there is nothing to pick.
func (m model) emptyPopover() string {
	switch {
	case m.pop.kind == popoverCommands:
		return "No command matches that."
	case m.pop.kind == popoverProjects:
		return "No project matches that. Press n to add one."
	case m.filesErr != nil:
		return "This source cannot list files. Type the path instead."
	case !m.filesAsked:
		return "Reading the project's files…"
	}
	return "No file matches that."
}

// popoverRow draws one row: the label, its quiet note, and the shortcut that
// does the same thing, right-aligned.
func popoverRow(item popoverItem, selected bool, width int) string {
	marker, label := "  ", inkStyle.Render(item.label)
	if selected {
		marker, label = accentStyle.Render("› "), accentStyle.Render(item.label)
	}
	right := ""
	if item.shortcut != "" {
		right = mutedStyle.Render(item.shortcut)
	}
	room := max(width-lipgloss.Width(right)-1, 8)
	left := marker + label
	if item.note != "" && lipgloss.Width(left)+2+lipgloss.Width(item.note) <= room {
		left += "  " + dimStyle.Render(item.note)
	}
	if lipgloss.Width(left) > room {
		left = clip(left, room)
	}
	return left + strings.Repeat(" ", max(width-lipgloss.Width(left)-lipgloss.Width(right), 1)) + right
}

// popoverBox is the floating card the popover sits in: the same rounded
// border as the composer, one step quieter. The width includes the padding,
// so the rows inside get width-4 columns.
func popoverBox(body string, width int) string {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(hairline).
		Background(panel).
		Padding(0, 1).
		Width(max(width-2, 4)).
		Render(fill(panel, body))
}

// fileKind is the short word for a file's type, from its extension.
func fileKind(path string) string {
	if i := strings.LastIndex(path, "."); i >= 0 && i > strings.LastIndex(path, "/") {
		return path[i+1:]
	}
	return ""
}

// fuzzyScore says how well pattern matches text, and whether it matches at
// all. Higher is better: a match at the start of a word, or a run of
// consecutive characters, scores higher, and a shorter name wins a tie.
func fuzzyScore(pattern, text string) (int, bool) {
	if pattern == "" {
		return 0, true
	}
	p, t := []rune(strings.ToLower(pattern)), []rune(strings.ToLower(text))
	score, pi, last := 0, 0, -2
	for ti, r := range t {
		if pi == len(p) {
			break
		}
		if r != p[pi] {
			continue
		}
		score++
		if ti == last+1 {
			score += 4 // a run of matching characters
		}
		if ti == 0 || strings.ContainsRune("/-_ .", t[ti-1]) {
			score += 6 // the start of a word
		}
		last, pi = ti, pi+1
	}
	if pi < len(p) {
		return 0, false
	}
	return score - len(t)/8, true
}
