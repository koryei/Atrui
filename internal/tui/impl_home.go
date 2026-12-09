package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// The home canvas is what a person sees before they have asked for anything:
// the mark, the name, one composer, three ways to start, and what Atrui is
// spending. It is the terminal's front door, so it earns its decoration: the
// mark is drawn as a real picture out of characters, and the name is set in a
// FIGlet banner rather than typed.
//
// Everything here gives way in a fixed order as the terminal shrinks. The
// picture goes first, then the banner's size, then the banner itself. The
// composer and the three ways to start are the last things to go, because they
// are the only parts a person can act on.

// starterPrompts are the three one-key ways to begin. They are short enough
// to sit on one row on a normal terminal and stack on a narrow one.
var starterPrompts = []string{
	"Add sign-in with email",
	"Speed up the slowest page",
	"Write tests for auth",
}

// homeShown says whether the workspace has nothing to show yet, which is when
// the home canvas takes the screen.
func (m model) homeShown() bool {
	return m.view == viewWorkspace && m.loaded && m.loadErr == nil && len(m.threads()) == 0
}

// home draws the canvas in the room the body has.
func (m model) home(room int) string {
	composerW := min(max(m.width-8, 24), 72)
	composer := m.composer(composerW)

	// While a menu is open the home canvas gives its room to the menu and the
	// composer, so the menu is drawn once, above the composer, and fits.
	menuOpen := m.pop.kind != popoverNone

	var body []string
	if !menuOpen {
		body = append(body, m.homeArt(room)...)
	}
	if room >= 12 && !menuOpen {
		body = append(body, "", center(m.tagline(), m.width))
	}
	if menuOpen {
		// A menu box spends four lines on its border, title and count; what is
		// left after the composer is how many rows it may list.
		rows := min(max(room-lipgloss.Height(composer)-4, 1), popoverRows)
		pop := m.popoverViewRows(composerW, rows)
		body = append(body, centerBlock(strings.Split(pop, "\n"), m.width)...)
	}
	body = append(body, "")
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

// homeArt is the mark and the name. On a wide terminal the picture sits to the
// left of the banner, which is the most striking arrangement and the one that
// costs the fewest rows. On a narrower one the picture goes and the banner
// stays; on a narrow one the banner goes too and only the name is left.
func (m model) homeArt(room int) []string {
	banner := trimBlankRows(figFontFor(m.font).render("ATRUI"))
	bannerW := figWidth(banner)

	// The picture is the first thing to give way. Everything under it needs
	// about fourteen rows: a gap, the tagline, a gap, the composer, a gap, the
	// chips, a gap and the pills.
	artRows := min(max(room-14, 0), 14)
	artCols := artRows * 4 // the mark is twice as wide as it is tall, and a
	// braille cell is half as wide as it is tall.
	for artRows > 0 && artCols+3+bannerW > m.width-4 {
		artRows--
		artCols = artRows * 4
	}
	if artRows < 4 {
		artRows, artCols = 0, 0
	}

	switch {
	case artRows > 0:
		return centerBlock(m.artBesideBanner(artCols, artRows, banner), m.width)
	case bannerW > 0 && bannerW <= m.width-4:
		return centerBlock(banner, m.width)
	}
	// Too narrow even for the banner: the name, in the same shape the header
	// uses, so the screen still says whose it is.
	return []string{center(accentStyle.Render("◈")+" "+boldStyle.Render("Atrui"), m.width)}
}

// artBesideBanner puts the picture and the banner on the same rows, each
// centred against the other's height, with a gap between them.
func (m model) artBesideBanner(cols, rows int, banner []string) []string {
	art := artLines(renderArt(m.look, cols, rows))
	// artLines drops the blank cells at the end of each row, so the rows are
	// padded back to the picture's full width before they are joined.
	for i, line := range art {
		if pad := cols - lipgloss.Width(line); pad > 0 {
			art[i] = line + strings.Repeat(" ", pad)
		}
	}
	bannerW := figWidth(banner)
	for i, line := range banner {
		if pad := bannerW - lipgloss.Width(line); pad > 0 {
			banner[i] = line + strings.Repeat(" ", pad)
		}
	}

	const gap = 3
	height := max(len(art), len(banner))
	artTop := (height - len(art)) / 2
	bannerTop := (height - len(banner)) / 2

	out := make([]string, height)
	for i := 0; i < height; i++ {
		left, right := strings.Repeat(" ", cols), strings.Repeat(" ", bannerW)
		if j := i - artTop; j >= 0 && j < len(art) {
			left = art[j]
		}
		if j := i - bannerTop; j >= 0 && j < len(banner) {
			right = banner[j]
		}
		out[i] = left + strings.Repeat(" ", gap) + right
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
// per row when they do not. The picked one is accent and carries a marker, so
// the arrow keys have something to show for themselves even without colour.
func (m model) starterChips(width int) []string {
	chips := make([]string, len(starterPrompts))
	for i, prompt := range starterPrompts {
		// Each part carries the chip's fill itself. A nested style ends with a
		// reset, so a fill applied only to the outside would stop at the first
		// coloured word and leave the rest of the chip on the canvas.
		bg, mark, number, text := panel, " ", accent, ink
		bold := false
		if i == m.starter {
			bg, mark, number, text, bold = accentTint, "▸", accent, accent, true
		}
		on := func(colour lipgloss.AdaptiveColor, s string) string {
			style := lipgloss.NewStyle().Background(bg).Foreground(colour)
			if bold {
				style = style.Bold(true)
			}
			return style.Render(s)
		}
		chips[i] = on(accent, " "+mark+" ") + on(number, fmt.Sprintf("%d", i+1)) + on(text, " "+prompt+" ")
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
		return pill("●", p.Name+" ready", accent, accentTint)
	case "busy":
		return pill("◐", p.Name+" busy", accent, accentTint)
	case "out of budget":
		return pill("✗", p.Name+" out of budget", alert, alertTint)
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
