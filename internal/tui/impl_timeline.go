package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// The timeline is the right-hand feed: one card per step, newest first, each
// hung off a vertical accent bar so the eye can run down the column. A card
// is one plain sentence, the time it happened and what it cost. The raw text
// and the change behind it stay folded away until ctrl+d.

const (
	// timelineRows is how many steps the feed shows before it stops.
	timelineRows = 12
	// diffRows is how many lines of a change are shown inline.
	diffRows = 14
)

// accentBar is the vertical rule beside a step, coloured by what happened.
func accentBar(kind string) string {
	switch kind {
	case "done":
		return emeraldStyle.Render("│")
	case "problem":
		return crimsonStyle.Render("│")
	case "plan", "work":
		return amberStyle.Render("│")
	}
	return mutedStyle.Render("│")
}

// feedColumn is the timeline, sized to the pane: the title, as many cards as
// fit, and the footer bar on the bottom edge. One column of gutter keeps the
// accent bars off the pane's own border.
func (m model) feedColumn(width, height int) string {
	height = max(height, 1)
	inner := max(width-1, 8)
	lines := []string{mutedStyle.Render("What is happening")}
	if len(m.status.Activity) == 0 {
		lines = append(lines, "", mutedStyle.Render("Quiet for now."))
	} else {
		for i, a := range m.status.Activity {
			if i == timelineRows {
				break
			}
			lines = append(lines, m.timelineCard(a, i == 0, inner)...)
		}
	}
	// One row is kept for the footer bar.
	lines = lines[:min(len(lines), max(height-1, 0))]
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, m.timelineFooter(inner))
	for i, line := range lines {
		lines[i] = " " + line
	}
	return strings.Join(lines, "\n")
}

// timelineCard is one step: the accent bar, the symbol, the sentence, and the
// time and cost pushed to the right edge. The newest step carries the spinner
// while anything is working.
func (m model) timelineCard(a web.ActivityView, newest bool, width int) []string {
	glyph := activityGlyph(a.Kind)
	if newest && m.busy() {
		glyph = m.spinner()
	}
	right := mutedStyle.Render(a.At.Local().Format("15:04"))
	if a.CostUSD > 0 {
		right += "  " + costPill(a.CostUSD)
	}
	room := max(width-4-lipgloss.Width(right)-1, 8)
	line := accentBar(a.Kind) + " " + glyph + " " + clip(a.Text, room)
	gap := max(width-lipgloss.Width(line)-lipgloss.Width(right), 1)
	lines := []string{line + strings.Repeat(" ", gap) + right}
	if m.details {
		lines = append(lines, m.cardDetails(a, width)...)
	}
	return lines
}

// cardDetails is what ctrl+d unfolds under a step: the raw text behind it and
// the change it made.
func (m model) cardDetails(a web.ActivityView, width int) []string {
	var lines []string
	if a.Detail != "" {
		lines = append(lines, "│   "+dimStyle.Render(clip(oneLine(a.Detail), max(width-6, 8))))
	}
	if a.Commit != "" {
		// A source that cannot show changes has nothing to unfold, so the
		// block is left out rather than left waiting.
		if _, ok := m.src.(Differ); ok {
			lines = append(lines, m.diffBlock(a.Commit, width)...)
		}
	}
	return lines
}

// diffBlock is the folded change behind a step: a header naming the commit,
// the colourised lines, and a closing line saying how much there was.
func (m model) diffBlock(commit string, width int) []string {
	head := "│   " + mutedStyle.Render("┌ ") + amberStyle.Render(commit)
	res := m.diffs[commit]
	switch {
	case res.err != nil:
		return []string{head, "│   " + mutedStyle.Render("└ "+clip(oneLine(res.err.Error()), max(width-8, 8)))}
	case !res.loaded:
		return []string{head, "│   " + mutedStyle.Render("└ reading the change…")}
	}
	parsed := parseDiff(res.text)
	if len(parsed) == 0 {
		return []string{head, "│   " + mutedStyle.Render("└ no lines to show")}
	}
	lines := []string{head}
	for i, d := range parsed {
		if i == diffRows {
			break
		}
		lines = append(lines, "│   "+diffLineText(d, max(width-6, 8)))
	}
	lines = append(lines, "│   "+mutedStyle.Render("└ "+plural(diffFiles(parsed), "file")+" changed"))
	return lines
}

// timelineFooter is the quiet bar under the feed: the measured round trip to
// the daemon and what today has cost.
func (m model) timelineFooter(width int) string {
	var parts []string
	if m.latency > 0 {
		parts = append(parts, pill("", latencyText(m.latency)+" IPC", muted, panel))
	}
	parts = append(parts, m.budgetPill())
	row := strings.Join(parts, " ")
	if lipgloss.Width(row) > width {
		row = clip(row, width)
	}
	return row
}

// oneLine squashes text onto one line so a raw error never breaks the layout.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// plural is "1 file" or "3 files".
func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
