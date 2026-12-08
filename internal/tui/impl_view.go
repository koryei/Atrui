package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

const (
	// compactFrom is the width below which the workspace stacks its two panes
	// instead of putting them side by side.
	compactFrom = 90
	// minWidth and minHeight are the smallest terminal the screens are laid out
	// for. Below them the screen is cut rather than redrawn.
	minWidth, minHeight = 24, 8
	// threadsWide is the goals pane's narrowest width when the two panes sit
	// side by side. The pane grows with the terminal, because a goal's title
	// and its progress line are the two things a person reads most and both
	// were being cut at thirty-six columns on a two-hundred-column screen.
	threadsWide = 36
	// threadsWidest caps that growth, so the feed keeps the room it needs for
	// a sentence and a change.
	threadsWidest = 64
	// maxReplyLines is how many lines of the orchestrator's answer the card
	// shows before it is cut, so a long answer cannot push the prompt off a
	// short terminal.
	maxReplyLines = 8
)

func run(ctx context.Context, src Source, in io.Reader, out io.Writer) error {
	opts := []tea.ProgramOption{tea.WithContext(ctx), tea.WithAltScreen()}
	if in != nil {
		opts = append(opts, tea.WithInput(in))
	}
	if out != nil {
		opts = append(opts, tea.WithOutput(out))
	}
	_, err := tea.NewProgram(newModel(src), opts...).Run()
	if err != nil && ctx.Err() != nil {
		return nil // the daemon is stopping; that is not an error
	}
	return err
}

func (m model) View() string {
	// The body gets whatever height the header, prompt and footer leave.
	bottom := m.bottom()
	room := max(m.height-lipgloss.Height(m.header())-lipgloss.Height(bottom)-1, 1)
	var body string
	switch {
	case !m.loaded:
		body = mutedStyle.Render("Loading…")
	case m.loadErr != nil:
		body = alertStyle.Render("✗ ") + "Atrui cannot read its status right now. It keeps trying; press ctrl+d for details."
		if m.details {
			body += "\n\n" + mutedStyle.Render(clip(oneLine(m.loadErr.Error()), m.width-4))
		}
	default:
		body = m.body(room)
	}
	// Whatever is too wide or too tall is cut rather than wrapped, so a narrow
	// terminal never scrolls sideways or pushes the prompt off the screen.
	body = lipgloss.NewStyle().Height(room).MaxHeight(room).MaxWidth(m.width).Render(body)
	// A terminal too short even for this is cut at the bottom rather than
	// allowed to scroll.
	return lipgloss.NewStyle().MaxHeight(m.height).Render(m.header() + "\n" + body + "\n" + bottom)
}

// ---- header and footer ---------------------------------------------------

func (m model) header() string {
	// The header gives things up in the order they matter least, so a narrow
	// terminal loses the word "today" before it loses the view names, and the
	// view names before it loses the project pill. The spending note is what a
	// person checks most often, so it is the last thing to go.
	rights := []string{mutedStyle.Render(m.todayLine())}
	if short := m.todayLineShort(); short != m.todayLine() {
		rights = append(rights, mutedStyle.Render(short))
	}
	if live := m.liveNote(); live != "" {
		for i := range rights {
			rights[i] = live + "   " + rights[i]
		}
	}
	for _, left := range m.headerLefts() {
		for _, right := range rights {
			gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
			if gap >= 2 {
				return left + strings.Repeat(" ", gap) + right + "\n" + mutedStyle.Render(strings.Repeat("─", m.width))
			}
		}
	}
	// Nothing fits beside the spending note, so the note goes and the left
	// side takes the whole line.
	lefts := m.headerLefts()
	return clip(lefts[len(lefts)-1], m.width) + "\n" + mutedStyle.Render(strings.Repeat("─", m.width))
}

// headerLefts is the left side of the header at each level of detail, widest
// first: the name, the project pill and the tab names; then without the pill's
// hint; then with the tabs as numbers; then the name alone.
func (m model) headerLefts() []string {
	name := accentStyle.Render("◈") + " " + boldStyle.Render("Atrui")
	named := make([]string, viewCount)
	numbered := make([]string, viewCount)
	for i, label := range viewNames {
		named[i] = mutedStyle.Render(fmt.Sprintf("%d %s", i+1, label))
		numbered[i] = mutedStyle.Render(fmt.Sprint(i + 1))
		if view(i) == m.view {
			named[i] = accentStyle.Bold(true).Render(fmt.Sprintf("%d %s", i+1, label))
			numbered[i] = accentStyle.Bold(true).Render(fmt.Sprint(i + 1))
		}
	}
	pill, short := m.projectPill(), m.projectPillShort()
	return []string{
		name + "   " + pill + "   " + strings.Join(named, "   "),
		name + "  " + short + "  " + strings.Join(named, "   "),
		name + "  " + short + "  " + strings.Join(numbered, " "),
		name + "  " + strings.Join(numbered, " "),
		name,
	}
}

// liveNote is the spinner and the count of agents at work, shown at the top
// right while anything is running. It is the one thing on the screen that moves
// on its own, so a glance says whether Atrui is busy without reading a pane.
func (m model) liveNote() string {
	if !m.loaded || !m.busy() {
		return ""
	}
	// Count the agents, which is what the Swarm view counts, so the two can
	// never disagree. A goal being planned has no agent yet, so it says
	// "working" without a number rather than claiming one.
	working := 0
	for _, a := range m.status.Swarm.Agents {
		if a.State == "working" || a.State == "testing" {
			working++
		}
	}
	if working == 0 {
		return m.spinner() + " " + mutedStyle.Render("working")
	}
	return m.spinner() + " " + mutedStyle.Render(fmt.Sprintf("%d working", working))
}

// todayLine is the short "$1.20 today" at the top right.
func (m model) todayLine() string {
	spent, cap := m.spend()
	switch {
	case !m.loaded:
		return ""
	case cap > 0:
		return fmt.Sprintf("$%.2f of $%.2f today", spent, cap) + m.heldNote()
	}
	return fmt.Sprintf("$%.2f today", spent) + m.heldNote()
}

// todayLineShort is todayLine without the word "today", for a header that is
// too narrow for both the spending note and the view names. The figure is the
// same; only the word that says which day it covers goes, and the header is a
// live view of today anyway.
func (m model) todayLineShort() string {
	spent, cap := m.spend()
	switch {
	case !m.loaded:
		return ""
	case cap > 0:
		return fmt.Sprintf("$%.2f of $%.2f", spent, cap) + m.heldNote()
	}
	return fmt.Sprintf("$%.2f", spent) + m.heldNote()
}

// heldNote says how much is committed to runs that have not been priced yet,
// when there is room to say it. That money is a ceiling rather than a bill, so
// it is kept out of the spent figure and named on its own. It is called "in
// flight" rather than "set aside" because the header has no room to explain a
// bookkeeping term, and a figure nobody understands is worse than no figure.
func (m model) heldNote() string {
	held := m.status.Budget.HeldTodayUSD
	if held <= 0 || m.width < 70 {
		return ""
	}
	return fmt.Sprintf(" · $%.2f in flight", held)
}

// spend is today's total spending and the total daily cap (0 when uncapped).
func (m model) spend() (spent, cap float64) {
	if b := m.status.Budget; b.DailyBudgetUSD > 0 {
		return b.SpentTodayUSD, b.DailyBudgetUSD
	}
	for _, p := range m.status.Providers {
		spent += p.SpentTodayUSD
		cap += p.DailyCapUSD
	}
	return spent, cap
}

// bottom is everything under the body: the question a waiting goal is asking,
// the answer to the last thing typed, the popover and the prompt (workspace
// only, and not on the home canvas, which carries its own composer), and the
// keys that work right now.
//
// The cards sit above the prompt rather than under it, because the prompt is
// where the reply goes: what is wrong, then what Atrui says about it, then what
// the person types. A card that says "type an answer below" has to actually be
// above the place the answer is typed.
func (m model) bottom() string {
	var lines []string
	// The cards above the prompt share a budget, so a short terminal keeps
	// some of the workspace instead of turning into a stack of cards.
	//
	// The answer to what was just asked takes the budget first, because it is
	// the thing the person is waiting for. The standing question is drawn
	// under it only when there is room left for its choices: a question with
	// no way to answer it is worse than no question, and the answer usually
	// says the same thing anyway.
	budget := m.cardLines()
	reply := m.replyView(m.width, budget)
	if reply != "" {
		lines = append(lines, reply)
		budget -= lipgloss.Height(reply)
	}
	if card := m.needsView(m.width, budget); card != "" {
		lines = append(lines, card)
	}
	if m.view == viewWorkspace {
		// The home canvas carries its own composer and draws its own menu
		// above it; every other workspace puts the menu above the prompt.
		if !m.homeShown() {
			// The menu gives up list rows before it pushes the prompt off a
			// short terminal: the header, a line of body, the prompt, the
			// keys and the credit line come first, and the menu's box spends
			// four lines on its border, title and count.
			rows := min(max(m.height-15, 1), popoverRows)
			pop := m.popoverViewRows(m.width, rows)
			if pop != "" {
				lines = append(lines, pop)
			}
			// On a very short terminal the open menu takes the prompt's place;
			// what is typed still shows in the menu's title.
			if pop == "" || m.height >= 14 {
				lines = append(lines, m.composer(m.width))
			}
		}
	}
	if m.flash != "" {
		mark := accentStyle.Render("✓ ")
		if !m.flashOK {
			mark = alertStyle.Render("✗ ")
		}
		lines = append(lines, clip(mark+m.flash, m.width))
		if m.details && m.flashRaw != "" {
			lines = append(lines, mutedStyle.Render(clip("  "+oneLine(m.flashRaw), m.width)))
		}
	}
	lines = append(lines, mutedStyle.Render(clip(m.help(), m.width)))
	if v := m.status.UpdateAvailable; v != "" {
		// A quiet note, not a banner: it sits above the credit line and says
		// only what to type. Nothing is installed without the person asking.
		lines = append(lines, clip(accentStyle.Render("↑ ")+
			mutedStyle.Render("Update available ("+v+") · run /update"), m.width))
	}
	lines = append(lines, mutedStyle.Render(creditLine(m.width)))
	return strings.Join(lines, "\n")
}

// creditLine is the quiet line on every screen: where to star the project and
// who made it. On a narrow terminal the web addresses go first, then the
// credit, and the star request is always kept.
func creditLine(width int) string {
	const star = "★ Star this on GitHub: github.com/koryei/atrui"
	const made = "Made by Aarav Banshiwala / Koryei"
	const sites = "koryei.tech · aarav.wtf"
	for _, line := range []string{
		star + " · " + made + " · " + sites,
		star + " · " + made,
		star,
		"★ Star this on GitHub",
	} {
		if lipgloss.Width(line) <= width {
			return line
		}
	}
	return clip(star, width)
}

func (m model) help() string {
	// ctrl+k is the one key that works on every view, so it is named on every
	// view. A menu nobody knows about is a menu nobody uses.
	switch m.view {
	case viewWorkspace:
		if m.homeShown() {
			switch {
			case m.width >= 110:
				return "↑↓ pick a starter, enter to use it   @file   / or ctrl+k commands   ctrl+p projects   tab next view   ctrl+c quit"
			case m.width >= 100:
				return "↑↓ pick a starter, enter to use it   @file   / or ctrl+k commands   ctrl+p projects   ctrl+c quit"
			case m.width >= 70:
				return "↑↓ pick a starter   @file   / or ctrl+k commands   ctrl+p projects   ctrl+c quit"
			}
			return "↑↓ starter   @file   / or ctrl+k   ctrl+p   ctrl+c quit"
		}
		// While a goal is waiting, the number keys answer it rather than
		// switching view, so the help line says so instead of promising a
		// switch that will not happen.
		if m.needsGoal() != nil {
			switch {
			case m.width >= 90:
				return "1 retry   2 skip   3 cancel   or type an answer   ctrl+k menu   ctrl+p projects   ctrl+c quit"
			case m.width >= 60:
				return "1 retry   2 skip   3 cancel   ctrl+k menu   ctrl+c quit"
			}
			return "1 2 3 answer   ctrl+c quit"
		}
		switch {
		case m.width >= 110:
			return "enter send   @file or / commands   ctrl+k menu   ctrl+p projects   ↑↓ pick a goal   ctrl+d details   ctrl+c quit"
		case m.width >= 100:
			return "enter send   @file or / commands   ctrl+k menu   ctrl+p projects   ctrl+d details   ctrl+c quit"
		case m.width >= 80:
			return "enter send   @file or / commands   ctrl+k menu   ctrl+p projects   ctrl+c quit"
		}
		return "enter send   @file   / or ctrl+k   ctrl+p   ctrl+d   ctrl+c quit"
	case viewProviders:
		return "+ connect   ctrl+k menu   1 2 3 4 or tab: switch   q quit"
	case viewSwarm:
		return "r replay 1x 5x 20x   p all projects or one   ctrl+k menu   1 2 3 4 or tab: switch   q quit"
	}
	return "↑↓ choose   enter work on it   s share (look only)   a share (can add goals)   ctrl+k menu   q quit"
}

// composerHint is what the empty prompt says. It names both things the bar
// does, because the bar is a conversation now: a question is answered and a
// request is planned, and a placeholder that only offers to build hides half of
// that.
const composerHint = "Ask anything, or say what to build"

// composer is the prompt input: the placeholder when it is empty, otherwise
// what is typed with the caret where the person left it.
func (m model) composer(width int) string {
	inner := max(width-3, 8)
	text := accentStyle.Render("› ")
	if m.prompt == "" {
		text += mutedStyle.Render(composerHint)
	} else {
		text += m.promptAroundCaret(max(inner-3, 4))
	}
	return cardBox(clip(text, inner), width)
}

// promptAroundCaret draws the prompt with the caret in it. A line longer than
// the box shows the part around the caret rather than the end, so moving left
// through a long goal keeps the letters being edited on screen. An ellipsis
// marks each end that is out of view.
func (m model) promptAroundCaret(room int) string {
	r := m.promptRunes()
	at := m.caret()
	room = max(room, 3)

	// The caret itself takes one cell; the rest is text.
	text := room - 1

	// Slide a window of `text` runes so the caret sits inside it.
	start := 0
	if at > text-1 {
		start = at - (text - 1)
	}
	end := min(start+text, len(r))
	if end-start < text {
		start = max(end-text, 0)
	}

	// Each end that is out of view is marked with an ellipsis, which costs a
	// cell, so that cell comes back out of the text.
	if start > 0 {
		start++
	}
	if end < len(r) {
		end--
	}
	// The caret must stay inside the window whatever the arithmetic above did.
	start = min(start, at)
	end = max(end, at)

	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(r[start:at]))
	b.WriteString(accentStyle.Render("▏"))
	b.WriteString(string(r[at:end]))
	if end < len(r) {
		b.WriteString("…")
	}
	return b.String()
}

// cardLines is how many lines the cards above the prompt may use together. The
// body keeps the rest, because a workspace that is all cards and no work is not
// a workspace. A third of the screen is enough for a full answer or a full
// question, and leaves two thirds for the work they are about.
func (m model) cardLines() int { return max(m.height/3, 6) }

// replyView draws the orchestrator's answer as a card above the prompt, or
// nothing when there is no answer to show.
//
// It is a card rather than a flash line because an answer is usually more than
// one line: what is running, what is stuck and why, what it cost, and what to
// type next. A one-line flash would cut all of that off at the first sentence.
//
// The answer is wrapped to the card rather than cut at its edge. An answer is
// written as a paragraph, so cutting it at the terminal's width loses the end
// of the sentence — which is exactly the part that says what to do next.
func (m model) replyView(width, room int) string {
	if len(m.reply) == 0 || room < 3 {
		return ""
	}
	inner := max(width-4, 8)
	// The heading and the two borders are not part of the answer's room.
	room = min(room, maxReplyLines+2) - 2
	rows := []string{accentStyle.Render("◈ Atrui")}
	for _, line := range m.reply {
		for _, wrapped := range wrapLines(line, inner) {
			if len(rows) > room {
				rows = append(rows, mutedStyle.Render("…"))
				return popoverBox(strings.Join(rows, "\n"), width)
			}
			rows = append(rows, inkStyle.Render(wrapped))
		}
	}
	return popoverBox(strings.Join(rows, "\n"), width)
}

// replyLines turns an answer into the lines the card shows. Blank lines are
// dropped and the answer is capped, so a long explanation cannot push the
// prompt off a short terminal.
func replyLines(text string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line = strings.TrimRight(line, " \t"); line != "" {
			out = append(out, line)
		}
	}
	if len(out) > maxReplyLines {
		out = append(out[:maxReplyLines], "…")
	}
	return out
}

// ---- the four views ------------------------------------------------------

func (m model) body(room int) string {
	switch m.view {
	case viewProviders:
		return m.providersView()
	case viewProjects:
		return m.projectsView()
	case viewSwarm:
		return m.swarmView()
	}
	return m.workspaceView(room)
}

// workspaceView is the two-pane workspace: the goals on the left, the
// timeline on the right, and one column when the terminal is narrow.
func (m model) workspaceView(room int) string {
	if m.homeShown() {
		return m.home(room)
	}
	if m.width < compactFrom {
		// The goals pane takes a third of the room, but never so much that the
		// feed has nothing left. On a short terminal the two panes share what
		// there is rather than each claiming a minimum it cannot have, which
		// is what used to cut the feed off in the middle of its own border.
		goalsH := min(max(room/3, 3), 9)
		feedH := max(room-goalsH-1, 3)
		return paneBox("Goals", m.threadsColumn(m.width-2, goalsH-2), m.width, goalsH, m.focus() == focusGoals) + "\n" +
			paneBox("What is happening", m.feedColumn(m.width-2, feedH-2), m.width, feedH, m.focus() == focusFeed)
	}
	rightW := m.width - threadsWidth(m.width) - 1
	return lipgloss.JoinHorizontal(lipgloss.Top,
		paneBox("Goals", m.threadsColumn(threadsWidth(m.width)-2, room-2), threadsWidth(m.width), room, m.focus() == focusGoals),
		" ",
		paneBox("What is happening", m.feedColumn(rightW-2, room-2), rightW, room, m.focus() == focusFeed),
	)
}

// threadsWidth is how wide the goals pane is on a terminal this wide. It takes
// two fifths of the screen, between a floor that keeps a title readable and a
// ceiling that leaves the feed enough room for a sentence.
func threadsWidth(width int) int {
	return min(max(width*2/5, threadsWide), threadsWidest)
}

// threadsColumn lists the goals, and under the selected goal its tasks. The
// vertical line beside the tasks is the spine: each task hangs off it with a
// symbol for how far along it is.
func (m model) threadsColumn(width, height int) string {
	var lines []string
	threads := m.threads()
	if len(threads) == 0 {
		lines = append(lines, "", "Nothing here yet.", mutedStyle.Render("Type a goal below and press enter."))
		return strings.Join(lines, "\n")
	}
	for i, t := range threads {
		marker, title := "  ", clip(t.Title, width-4)
		if i == m.thread {
			marker, title = accentStyle.Render("› "), boldStyle.Render(title)
		}
		lines = append(lines, marker+threadGlyph(t.State)+" "+title)
		if i != m.thread {
			continue
		}
		if t.Progress != "" {
			// Which wave the goal is in and what it is doing, in one quiet line.
			lines = append(lines, "  "+mutedStyle.Render("│ "+clip(t.Progress, width-6)))
		}
		for _, task := range t.Tasks {
			lines = append(lines, "  "+mutedStyle.Render("│ ")+taskGlyph(task.State)+" "+clip(task.Title, width-8))
		}
		if len(t.Tasks) == 0 {
			if words := stateWords(t.State); words != "" {
				lines = append(lines, "  "+mutedStyle.Render("│ "+words))
			}
		}
	}
	return strings.Join(lines[:min(len(lines), max(height, 1))], "\n")
}

func (m model) providersView() string {
	var b strings.Builder
	spent, cap := m.spend()
	b.WriteString(sectionRule("Today", m.width) + "\n")
	b.WriteString(budgetLine(spent, cap, min(m.width-30, 40)) + "\n\n")

	b.WriteString(sectionRule("Connected", m.width) + "\n")
	if len(m.status.Providers) == 0 {
		b.WriteString("Nothing connected yet. Press + below, or type /connect, to add a provider.\n")
	}
	detailWidth, moneyWidth := providerColumns(m.status.Providers)
	for _, p := range m.status.Providers {
		line := fmt.Sprintf("%s %-22s %s", providerGlyph(p.State), clip(p.Name, 22), mutedStyle.Render(fmt.Sprintf("%-*s", detailWidth, p.Detail)))
		if p.DailyCapUSD > 0 {
			line += mutedStyle.Render(fmt.Sprintf("   $%*.2f of $%*.2f", moneyWidth, p.SpentTodayUSD, moneyWidth, p.DailyCapUSD))
		} else if p.SpentTodayUSD > 0 {
			line += mutedStyle.Render(fmt.Sprintf("   $%*.2f", moneyWidth, p.SpentTodayUSD))
		}
		b.WriteString(clip(line, m.width) + "\n")
	}
	b.WriteString("\n" + accentStyle.Render("+") + " Connect provider\n")

	b.WriteString("\n" + sectionRule("Working now", m.width) + "\n")
	routes := m.status.ActiveRoutes
	if len(routes) == 0 {
		b.WriteString("No agents are running. Send a goal and they start.\n")
	}
	for _, r := range routes {
		b.WriteString(clip(fmt.Sprintf("%s %s %s",
			accentStyle.Render("◐"), m.taskTitle(r.TicketID), mutedStyle.Render("on "+r.AccountID+", "+since(r.Since))), m.width) + "\n")
	}
	if k := m.status.KPIs; k != nil && k.Commits > 0 {
		b.WriteString("\n" + sectionRule("Last 24 hours", m.width) + "\n")
		b.WriteString(wrap(fmt.Sprintf("%d committed · %.0f%% right the first time · $%.2f per commit · +%d / −%d lines",
			k.Commits, k.FirstPassPct, k.CostPerCommitUSD, k.LinesAdded, k.LinesRemoved), m.width) + "\n")
		if k.WastedUSD > 0 || k.HeldUSD > 0 {
			b.WriteString(wrap(fmt.Sprintf("$%.2f spent on work that did not merge (%.0f%%) · $%.2f set aside, not spent yet",
				k.WastedUSD, k.WastePct, k.HeldUSD), m.width) + "\n")
		}
	}
	return b.String()
}

func (m model) projectsView() string {
	var b strings.Builder
	b.WriteString(sectionRule("Projects", m.width) + "\n")
	if len(m.status.Projects) == 0 {
		b.WriteString("This is a single project. Add more with `atrui project add <folder>`.\n")
	}
	counts := projectColumns(m.status.Projects)
	for i, p := range m.status.Projects {
		marker, name := "  ", p.Name
		if i == m.project {
			marker, name = accentStyle.Render("› "), boldStyle.Render(p.Name)
		}
		note := fmt.Sprintf("%*d waiting · %*d working · %*d done", counts.todo, p.Todo, counts.working, p.InProgress, counts.done, p.Done)
		if p.Blocked > 0 {
			note += fmt.Sprintf(" · %d need you", p.Blocked)
		}
		line := marker + name
		if p.Name == m.active {
			line += accentStyle.Render("  ● new goals go here")
		}
		b.WriteString(clip(line, m.width) + "\n")
		if p.Purpose != "" {
			b.WriteString("    " + clip(p.Purpose, m.width-4) + "\n")
		}
		b.WriteString("    " + mutedStyle.Render(clip(note, m.width-4)) + "\n")
	}
	b.WriteString("\n" + sectionRule("Share", m.width) + "\n")
	b.WriteString(wrap("Make a link so someone can watch (s) or watch and add goals (a).", m.width) + "\n")
	if m.invite != "" {
		b.WriteString("\n" + accentStyle.Render(wrap(m.invite, m.width)) + "\n")
		b.WriteString(mutedStyle.Render(wrap("Send it only to people you trust. See and stop links with: atrui share --list", m.width)) + "\n")
	}
	return b.String()
}

// ---- small pieces --------------------------------------------------------

// threadGlyph is the mark beside a goal. The four marks are one family, so a
// glance down the list reads as a progression rather than as a wall of red:
// filled is done, half is working, dotted is waiting for a person, hollow is
// waiting for its turn.
//
// "Waiting for a person" used to be a cross, which is the mark for a failure.
// Twelve goals that were merely waiting therefore looked like twelve failures,
// and the one goal that had actually finished was the only one that did not.
func threadGlyph(state string) string {
	switch state {
	case "done":
		return accentStyle.Render("●")
	case "needs you":
		return alertStyle.Render("◌")
	case "working", "planning":
		return accentStyle.Render("◐")
	}
	return mutedStyle.Render("○")
}

func taskGlyph(state string) string {
	switch state {
	case "done":
		return accentStyle.Render("●")
	case "stuck":
		return alertStyle.Render("✗")
	case "working":
		return accentStyle.Render("◐")
	}
	return "○"
}

func activityGlyph(kind string) string {
	switch kind {
	case "done":
		return accentStyle.Render("✓")
	case "problem":
		return alertStyle.Render("✗")
	case "plan":
		return accentStyle.Render("›")
	}
	return mutedStyle.Render("•")
}

func providerGlyph(state string) string {
	switch state {
	case "ready":
		return accentStyle.Render("●")
	case "busy":
		return accentStyle.Render("◐")
	case "out of budget":
		return alertStyle.Render("○")
	}
	return mutedStyle.Render("○")
}

// stateWords is the quiet line under a goal that has no tasks to list. A
// finished goal says nothing, because its filled mark already says it.
func stateWords(state string) string {
	switch state {
	case "planning":
		return "planning the tasks…"
	case "done":
		return ""
	}
	return state
}

// taskTitle finds a task's plain title from its id, falling back to the id.
func (m model) taskTitle(id string) string {
	for _, t := range m.status.Threads {
		for _, task := range t.Tasks {
			if task.ID == id {
				return task.Title
			}
		}
	}
	return id
}

// wrap breaks text into lines no wider than width.
func wrap(s string, width int) string { return lipgloss.NewStyle().Width(width).Render(s) }

func since(t time.Time) string {
	d := time.Since(t).Truncate(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

// budgetLine draws "$ spent / $ cap" with a bar. The bar turns red near the
// cap. With no cap there is nothing to measure against, so only the amount shows.
func budgetLine(spent, cap float64, width int) string {
	if cap <= 0 {
		return fmt.Sprintf("$%.2f spent, no daily limit set", spent)
	}
	width = max(width, 10)
	full := min(max(int(spent/cap*float64(width)+0.5), 0), width)
	style := accentStyle
	if spent >= cap*0.9 {
		style = alertStyle
	}
	return style.Render(strings.Repeat("█", full)) + mutedStyle.Render(strings.Repeat("░", width-full)) +
		fmt.Sprintf("  $%.2f / $%.2f", spent, cap)
}

func clip(s string, n int) string {
	if n < 2 {
		return ""
	}
	if lipgloss.Width(s) <= n {
		return s
	}
	// Styled text is cut by display width, which keeps the colour codes intact.
	return lipgloss.NewStyle().MaxWidth(n-1).Render(s) + "…"
}

// providerColumns measures the provider list, so the words and the money line
// up from one row to the next instead of jumping with each name.
func providerColumns(list []web.ProviderView) (detail, money int) {
	money = 4 // "0.00"
	for _, p := range list {
		detail = max(detail, min(len([]rune(p.Detail)), 28))
		for _, v := range []float64{p.SpentTodayUSD, p.DailyCapUSD} {
			money = max(money, len(fmt.Sprintf("%.2f", v)))
		}
	}
	return detail, money
}

// projectColumnWidths are the widest task counts across the projects.
type projectColumnWidths struct{ todo, working, done int }

// projectColumns measures the counts in the project list so they line up.
func projectColumns(list []web.ProjectView) projectColumnWidths {
	w := projectColumnWidths{1, 1, 1}
	for _, p := range list {
		w.todo = max(w.todo, len(fmt.Sprint(p.Todo)))
		w.working = max(w.working, len(fmt.Sprint(p.InProgress)))
		w.done = max(w.done, len(fmt.Sprint(p.Done)))
	}
	return w
}
