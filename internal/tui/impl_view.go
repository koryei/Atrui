package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The colours are the Obsidian Forge tokens from BRAND_KIT.md. Amber marks what
// is selected or in progress, emerald what passed, cyan agents working
// together, and crimson what needs a person. The light-background values are
// darker versions of the same hues so text stays readable there. Everything
// else is the terminal's own text, and with NO_COLOR the symbols alone carry
// the meaning.
var (
	amber   = lipgloss.AdaptiveColor{Light: "#b45309", Dark: "#F59E0B"}
	emerald = lipgloss.AdaptiveColor{Light: "#047857", Dark: "#10B981"}
	cyan    = lipgloss.AdaptiveColor{Light: "#0369a1", Dark: "#38BDF8"}
	crimson = lipgloss.AdaptiveColor{Light: "#b91c1c", Dark: "#EF4444"}

	boldStyle    = lipgloss.NewStyle().Bold(true)
	mutedStyle   = lipgloss.NewStyle().Faint(true)
	amberStyle   = lipgloss.NewStyle().Foreground(amber)
	emeraldStyle = lipgloss.NewStyle().Foreground(emerald)
	cyanStyle    = lipgloss.NewStyle().Foreground(cyan)
	crimsonStyle = lipgloss.NewStyle().Foreground(crimson)
)

const (
	wideFrom    = 96 // from this width the workspace shows two columns
	threadsWide = 36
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
	body := m.body()
	if !m.loaded {
		body = mutedStyle.Render("Loading…")
	} else if m.loadErr != nil {
		body = crimsonStyle.Render("✗ ") + "Atrui cannot read its status right now. It keeps trying; press ctrl+d for details."
		if m.details {
			body += "\n\n" + mutedStyle.Render(clip(strings.Join(strings.Fields(m.loadErr.Error()), " "), m.width-4))
		}
	}
	// The body gets whatever height the header, prompt and footer leave.
	bottom := m.bottom()
	room := max(m.height-lipgloss.Height(m.header())-lipgloss.Height(bottom)-1, 3)
	// Whatever is too wide or too tall is cut rather than wrapped, so a narrow
	// terminal never scrolls sideways or pushes the prompt off the screen.
	body = lipgloss.NewStyle().Height(room).MaxHeight(room).MaxWidth(m.width).Render(body)
	return m.header() + "\n" + body + "\n" + bottom
}

// ---- header and footer ---------------------------------------------------

func (m model) header() string {
	tabs := make([]string, viewCount)
	for i, name := range viewNames {
		label := fmt.Sprintf("%d %s", i+1, name)
		if view(i) == m.view {
			label = amberStyle.Bold(true).Render(label)
		} else {
			label = mutedStyle.Render(label)
		}
		tabs[i] = label
	}
	left := amberStyle.Render("◈") + " " + boldStyle.Render("Atrui") + "   " + strings.Join(tabs, "   ")
	right := mutedStyle.Render(m.todayLine())
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 { // too narrow for the spending note: the tabs matter more
		return left + "\n" + mutedStyle.Render(strings.Repeat("─", m.width))
	}
	return left + strings.Repeat(" ", gap) + right + "\n" + mutedStyle.Render(strings.Repeat("─", m.width))
}

// todayLine is the short "$1.20 today" at the top right.
func (m model) todayLine() string {
	spent, cap := m.spend()
	switch {
	case !m.loaded:
		return ""
	case cap > 0:
		return fmt.Sprintf("$%.2f of $%.2f today", spent, cap)
	}
	return fmt.Sprintf("$%.2f today", spent)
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

// bottom is everything under the body: the prompt (workspace only), the
// answer to the last action, and the keys that work right now. The command
// menu is a modal, so it hides the prompt and carries its own key hints.
func (m model) bottom() string {
	var lines []string
	if m.view == viewWorkspace && !m.menu.open {
		lines = append(lines, m.promptBox())
	}
	if m.flash != "" {
		mark := emeraldStyle.Render("✓ ")
		if !m.flashOK {
			mark = crimsonStyle.Render("✗ ")
		}
		lines = append(lines, clip(mark+m.flash, m.width))
		if m.details && m.flashRaw != "" {
			lines = append(lines, mutedStyle.Render(clip("  "+strings.Join(strings.Fields(m.flashRaw), " "), m.width)))
		}
	}
	if !m.menu.open {
		lines = append(lines, mutedStyle.Width(m.width).Render(m.help()))
	}
	// A newer Atrui is worth one quiet line, never a pop-up: the work on
	// screen matters more than the program's own housekeeping.
	if v := m.status.UpdateAvailable; v != "" {
		lines = append(lines, clip(amberStyle.Render("↑ ")+mutedStyle.Render("Update available ("+v+") · run /update"), m.width))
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
	switch m.view {
	case viewWorkspace:
		return "enter send   @file attaches it   ↑↓ pick a goal   / commands   ctrl+d details   tab next view   ctrl+c quit"
	case viewProviders:
		return "+ connect a provider   / commands   1 2 3 4 or tab: switch   q quit"
	case viewSwarm:
		return "r replay 1x 5x 20x   p all projects or one   / commands   1 2 3 4 or tab: switch   q quit"
	}
	return "↑↓ choose   enter work on it   s share (look only)   a share (can add goals)   / commands   q quit"
}

// promptBox is the big input at the bottom of the workspace.
func (m model) promptBox() string {
	inner := m.width - 4
	text := amberStyle.Render("› ")
	// The prefix is part of what will be sent, so it is shown as typed text.
	shown := m.promptPrefix + m.prompt
	if shown == "" {
		text += mutedStyle.Render("What do you want to build?")
	} else {
		// Long text shows its end, where the cursor is.
		r := []rune(shown)
		if len(r) > inner-3 {
			r = append([]rune("…"), r[len(r)-(inner-4):]...)
		}
		text += string(r) + amberStyle.Render("▏")
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(amber).
		Width(m.width - 2).
		Render(text)
}

// ---- the three views -----------------------------------------------------

func (m model) body() string {
	if m.menu.open {
		return m.menuView()
	}
	switch m.view {
	case viewProviders:
		return m.providersView()
	case viewProjects:
		return m.projectsView()
	case viewSwarm:
		return m.swarmView()
	}
	return m.workspaceView()
}

func (m model) workspaceView() string {
	if m.width < wideFrom {
		return m.threadsColumn(m.width) + "\n\n" + m.feedColumn(m.width)
	}
	left := lipgloss.NewStyle().Width(threadsWide).Render(m.threadsColumn(threadsWide))
	right := m.feedColumn(m.width - threadsWide - 4)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, "    ", right)
}

// threadsColumn lists the goals, and under the selected goal its tasks. The
// vertical line beside the tasks is the spine: each task hangs off it with a
// symbol for how far along it is.
func (m model) threadsColumn(width int) string {
	var b strings.Builder
	b.WriteString(mutedStyle.Render("Goals") + "\n")
	threads := m.threads()
	if len(threads) == 0 {
		b.WriteString("\nNothing here yet.\n")
		b.WriteString(mutedStyle.Render("Type a goal below and press enter."))
		return b.String()
	}
	for i, t := range threads {
		marker := "  "
		title := clip(t.Title, width-4)
		if i == m.thread {
			marker, title = amberStyle.Render("› "), boldStyle.Render(title)
		}
		b.WriteString(marker + threadGlyph(t.State) + " " + title + "\n")
		if i != m.thread {
			continue
		}
		for _, task := range t.Tasks {
			b.WriteString("  " + mutedStyle.Render("│ ") + taskGlyph(task.State) + " " + clip(task.Title, width-8) + "\n")
		}
		if len(t.Tasks) == 0 {
			b.WriteString("  " + mutedStyle.Render("│ "+stateWords(t.State)) + "\n")
		}
	}
	return b.String()
}

// feedColumn is the live feed: one plain sentence per line, newest first.
func (m model) feedColumn(width int) string {
	var b strings.Builder
	b.WriteString(mutedStyle.Render("What is happening") + "\n")
	if len(m.status.Activity) == 0 {
		b.WriteString("\n" + mutedStyle.Render("Quiet for now."))
		return b.String()
	}
	for _, a := range m.status.Activity {
		b.WriteString(mutedStyle.Render(a.At.Local().Format("15:04")) + " " + activityGlyph(a.Kind) + " " + clip(a.Text, width-8) + "\n")
		if m.details && a.Detail != "" {
			b.WriteString("      " + mutedStyle.Render(clip(strings.Join(strings.Fields(a.Detail), " "), width-8)) + "\n")
		}
	}
	return b.String()
}

func (m model) providersView() string {
	var b strings.Builder
	spent, cap := m.spend()
	b.WriteString(mutedStyle.Render("Today") + "\n")
	b.WriteString(budgetLine(spent, cap, min(m.width-30, 40)) + "\n\n")

	b.WriteString(mutedStyle.Render("Connected") + "\n")
	if len(m.status.Providers) == 0 {
		b.WriteString("Nothing connected yet.\n")
	}
	for _, p := range m.status.Providers {
		line := fmt.Sprintf("%s %-22s %s", providerGlyph(p.State), clip(p.Name, 22), mutedStyle.Render(p.Detail))
		if p.DailyCapUSD > 0 {
			line += mutedStyle.Render(fmt.Sprintf("   $%.2f of $%.2f", p.SpentTodayUSD, p.DailyCapUSD))
		} else if p.SpentTodayUSD > 0 {
			line += mutedStyle.Render(fmt.Sprintf("   $%.2f", p.SpentTodayUSD))
		}
		b.WriteString(clip(line, m.width) + "\n")
	}
	b.WriteString("\n" + amberStyle.Render("+") + " Connect provider\n")

	b.WriteString("\n" + mutedStyle.Render("Working now") + "\n")
	routes := m.status.ActiveRoutes
	if len(routes) == 0 {
		b.WriteString("No agents are running.\n")
	}
	for _, r := range routes {
		b.WriteString(clip(fmt.Sprintf("%s %s %s",
			amberStyle.Render("◐"), m.taskTitle(r.TicketID), mutedStyle.Render("on "+r.AccountID+", "+since(r.Since))), m.width) + "\n")
	}
	if k := m.status.KPIs; k != nil && k.Commits > 0 {
		b.WriteString("\n" + mutedStyle.Render("Last 24 hours") + "\n")
		b.WriteString(wrap(fmt.Sprintf("%d committed · %.0f%% right the first time · $%.2f per commit · +%d / −%d lines",
			k.Commits, k.FirstPassPct, k.CostPerCommitUSD, k.LinesAdded, k.LinesRemoved), m.width) + "\n")
	}
	return b.String()
}

func (m model) projectsView() string {
	var b strings.Builder
	b.WriteString(mutedStyle.Render("Projects") + "\n")
	if len(m.status.Projects) == 0 {
		b.WriteString("This is a single project. Add more with `atrui project add <folder>`.\n")
	}
	for i, p := range m.status.Projects {
		marker := "  "
		name := p.Name
		if i == m.project {
			marker, name = amberStyle.Render("› "), boldStyle.Render(p.Name)
		}
		note := fmt.Sprintf("%d waiting · %d working · %d done", p.Todo, p.InProgress, p.Done)
		if p.Blocked > 0 {
			note += fmt.Sprintf(" · %d need you", p.Blocked)
		}
		line := marker + name
		if p.Name == m.active {
			line += emeraldStyle.Render("  ● new goals go here")
		}
		b.WriteString(clip(line, m.width) + "\n")
		b.WriteString("    " + mutedStyle.Render(clip(note, m.width-4)) + "\n")
	}
	b.WriteString("\n" + mutedStyle.Render("Share") + "\n")
	b.WriteString(wrap("Make a link so someone can watch (s) or watch and add goals (a).", m.width) + "\n")
	if m.invite != "" {
		b.WriteString("\n" + amberStyle.Render(wrap(m.invite, m.width)) + "\n")
		b.WriteString(mutedStyle.Render(wrap("Send it only to people you trust. See and stop links with: atrui share --list", m.width)) + "\n")
	}
	return b.String()
}

// ---- small pieces --------------------------------------------------------

func threadGlyph(state string) string {
	switch state {
	case "done":
		return emeraldStyle.Render("●")
	case "needs you":
		return crimsonStyle.Render("✗")
	case "working", "planning":
		return amberStyle.Render("◐")
	}
	return "○"
}

func taskGlyph(state string) string {
	switch state {
	case "done":
		return emeraldStyle.Render("●")
	case "stuck":
		return crimsonStyle.Render("✗")
	case "working":
		return amberStyle.Render("◐")
	}
	return "○"
}

func activityGlyph(kind string) string {
	switch kind {
	case "done":
		return emeraldStyle.Render("✓")
	case "problem":
		return crimsonStyle.Render("✗")
	case "plan":
		return amberStyle.Render("›")
	}
	return mutedStyle.Render("•")
}

func providerGlyph(state string) string {
	switch state {
	case "ready":
		return emeraldStyle.Render("●")
	case "busy":
		return amberStyle.Render("◐")
	}
	return crimsonStyle.Render("○")
}

func stateWords(state string) string {
	if state == "planning" {
		return "planning the tasks…"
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
	style := amberStyle
	if spent >= cap*0.9 {
		style = crimsonStyle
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
