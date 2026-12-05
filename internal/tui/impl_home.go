package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// The home canvas is what a person sees before they have asked for anything:
// the mark, one composer, three ways to start, and what Atrui is spending.
// It is the terminal's front door, so it stays quiet: one accent, one raised
// surface, and nothing that moves.

// starterPrompts are the three one-key ways to begin. They are short enough
// to sit on one row on a normal terminal and stack on a narrow one.
var starterPrompts = []string{
	"Add sign-in with email",
	"Speed up the slowest page",
	"Write tests for auth",
}

// wordmarkGlyphs draws "ATRUI" in a five-row block face. Every glyph is
// five columns wide (the I keeps its serifs so it cannot be mistaken for a
// bar) so the letters keep their spacing at any terminal size. Capitals are
// used because lowercase letters need more rows than a terminal can spare to
// stay readable; the earlier lowercase "r" looked like a stray corner.
var wordmarkGlyphs = map[rune][5]string{
	'A': {" ███ ", "█   █", "█████", "█   █", "█   █"},
	'T': {"█████", "  █  ", "  █  ", "  █  ", "  █  "},
	'R': {"████ ", "█   █", "████ ", "█  █ ", "█   █"},
	'U': {"█   █", "█   █", "█   █", "█   █", " ███ "},
	'I': {" ███ ", "  █  ", "  █  ", "  █  ", " ███ "},
}

// wordmark returns the five rows of the block wordmark, all the same width.
func wordmark() []string {
	rows := make([]string, 5)
	for i := range rows {
		var b strings.Builder
		for _, r := range "ATRUI" {
			b.WriteString(wordmarkGlyphs[r][i])
			b.WriteString(" ")
		}
		rows[i] = strings.TrimRight(b.String(), " ")
	}
	width := 0
	for _, r := range rows {
		width = max(width, lipgloss.Width(r))
	}
	for i, r := range rows {
		rows[i] = r + strings.Repeat(" ", width-lipgloss.Width(r))
	}
	return rows
}

// homeShown says whether the workspace has nothing to show yet, which is when
// the home canvas takes the screen.
func (m model) homeShown() bool {
	return m.view == viewWorkspace && m.loaded && m.loadErr == nil && len(m.threads()) == 0
}

// home draws the canvas in the room the body has. The wordmark and the
// tagline are the first things to go on a short terminal: the composer and
// the ways to start matter more than the decoration.
func (m model) home(room int) string {
	composerW := min(max(m.width-8, 24), 72)
	composer := m.composer(composerW)

	// While a menu is open the home canvas gives its room to the menu and the
	// composer, so the menu is drawn once, above the composer, and fits.
	menuOpen := m.pop.kind != popoverNone

	var body []string
	switch {
	case menuOpen:
	case room >= 16:
		body = append(body, m.wordmarkBlock(m.width)...)
		body = append(body, "")
	case room >= 10:
		// A short terminal keeps the mark, just not the block letters.
		body = append(body, center(amberStyle.Render("◈")+" "+boldStyle.Render("Atrui"), m.width), "")
	}
	if room >= 12 && !menuOpen {
		body = append(body, center(m.tagline(), m.width))
		body = append(body, "")
	}
	if menuOpen {
		// A menu box spends four lines on its border, title and count; what is
		// left after the composer is how many rows it may list.
		rows := min(max(room-lipgloss.Height(composer)-4, 1), popoverRows)
		pop := m.popoverViewRows(composerW, rows)
		body = append(body, centerBlock(strings.Split(pop, "\n"), m.width)...)
	}
	body = append(body, centerBlock(strings.Split(composer, "\n"), m.width)...)
	if chips := m.starterChips(m.width); len(chips) > 0 && !menuOpen {
		body = append(body, "")
		body = append(body, chips...)
	}
	if pills := m.homePills(m.width); pills != "" && !menuOpen {
		body = append(body, "")
		body = append(body, pills)
	}

	// Centre the block in the room the body has, and never overflow it.
	top := max((room-len(body))/2, 0)
	lines := make([]string, 0, room)
	for i := 0; i < top && len(lines) < room; i++ {
		lines = append(lines, "")
	}
	for _, line := range body {
		if len(lines) == room {
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// wordmarkBlock is the block wordmark with the brand's diamond hanging at its
// optical centre, centred in width.
func (m model) wordmarkBlock(width int) []string {
	rows := wordmark()
	// The diamond and its space sit to the left of the mark, so the block is
	// two columns wider than the letters.
	blockW := lipgloss.Width(rows[0]) + 2
	pad := strings.Repeat(" ", max((width-blockW)/2, 0))
	out := make([]string, len(rows))
	for i, row := range rows {
		if i == 2 {
			out[i] = pad + amberStyle.Render("◈") + " " + inkStyle.Render(row)
			continue
		}
		out[i] = pad + "  " + inkStyle.Render(row)
	}
	return out
}

// tagline is the one sentence under the mark.
func (m model) tagline() string {
	const long = "Type a goal. Atrui plans it, builds it and shows you every step."
	const short = "Type a goal and press enter."
	if lipgloss.Width(long) <= m.width-4 {
		return mutedStyle.Render(long)
	}
	return mutedStyle.Render(short)
}

// starterChips are the three ways to start, on one row when they fit and one
// per row when they do not. The picked one is amber and carries a marker, so
// the arrow keys have something to show for themselves even without colour.
func (m model) starterChips(width int) []string {
	chips := make([]string, len(starterPrompts))
	for i, prompt := range starterPrompts {
		style := lipgloss.NewStyle().Background(panel)
		number, text, mark := amberStyle, inkStyle, " "
		if i == m.starter {
			style, number, text, mark = lipgloss.NewStyle().Background(amberTint), amberStyle.Bold(true), amberStyle, "▸"
		}
		chips[i] = style.Padding(0, 1).Render(
			amberStyle.Render(mark) + " " + number.Render(fmt.Sprintf("%d", i+1)) + " " + text.Render(prompt))
	}
	if row := strings.Join(chips, "  "); lipgloss.Width(row) <= width-2 {
		return []string{center(row, width)}
	}
	out := make([]string, len(chips))
	for i, chip := range chips {
		out[i] = center(chip, width)
	}
	return out
}

// homePills is the quiet row under the chips: which providers are connected
// and what today has cost. On a narrow terminal the providers go first and
// the spending stays.
func (m model) homePills(width int) string {
	var providers []string
	for _, p := range m.status.Providers {
		if len(providers) == 3 {
			break
		}
		providers = append(providers, providerPill(p))
	}
	budget := m.budgetPill()
	row := func() string { return strings.Join(append(append([]string{}, providers...), budget), "  ") }
	// The spending pill is always kept; the providers give way first.
	for len(providers) > 0 && lipgloss.Width(row()) > width-2 {
		providers = providers[:len(providers)-1]
	}
	return center(row(), width)
}

// budgetPill is what today has cost, against the cap when there is one.
func (m model) budgetPill() string {
	spent, cap := m.spend()
	if cap > 0 {
		return pill("", fmt.Sprintf("$%.2f of $%.2f today", spent, cap), muted, panel)
	}
	return pill("", fmt.Sprintf("$%.2f today", spent), muted, panel)
}

// providerPill is one connected service and its state, symbol first.
func providerPill(p web.ProviderView) string {
	switch p.State {
	case "ready":
		return pill("●", p.Name+" ready", emerald, emeraldTint)
	case "busy":
		return pill("◐", p.Name+" busy", amber, amberTint)
	case "out of budget":
		return pill("✗", p.Name+" out of budget", crimson, crimsonTint)
	}
	return pill("○", p.Name+" resting", muted, panel)
}

// center puts one line in the middle of width columns.
func center(s string, width int) string {
	return strings.Repeat(" ", max((width-lipgloss.Width(s))/2, 0)) + s
}

// centerBlock centres a block of lines that are all the same width.
func centerBlock(lines []string, width int) []string {
	if len(lines) == 0 {
		return nil
	}
	blockW := 0
	for _, line := range lines {
		blockW = max(blockW, lipgloss.Width(line))
	}
	pad := strings.Repeat(" ", max((width-blockW)/2, 0))
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = pad + line
	}
	return out
}
