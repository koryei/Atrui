package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// The colours are the Obsidian Forge tokens from BRAND_KIT.md. Amber marks
// what is selected or in progress, emerald what passed, cyan agents working
// together, and crimson what needs a person. The light-background values are
// darker versions of the same hues so text stays readable there. Everything
// else is the terminal's own text, and with NO_COLOR the symbols alone carry
// the meaning.
//
// The kit's `--obsidian` base is deliberately not painted: the terminal's own
// background is the canvas, and filling it would fight a light terminal.
var (
	// panel is the raised surface: the prompt composer and the popovers.
	panel    = lipgloss.AdaptiveColor{Light: "#f4f4f5", Dark: "#111114"}
	hairline = lipgloss.AdaptiveColor{Light: "#d4d4d8", Dark: "#222228"}
	// ink is body text, muted secondary text, and dim the quietest text that
	// is still allowed to be read.
	ink   = lipgloss.AdaptiveColor{Light: "#18181b", Dark: "#ECECEF"}
	muted = lipgloss.AdaptiveColor{Light: "#52525b", Dark: "#9B9BA6"}
	dim   = lipgloss.AdaptiveColor{Light: "#71717a", Dark: "#858590"}

	amber   = lipgloss.AdaptiveColor{Light: "#b45309", Dark: "#F59E0B"}
	emerald = lipgloss.AdaptiveColor{Light: "#047857", Dark: "#10B981"}
	cyan    = lipgloss.AdaptiveColor{Light: "#0369a1", Dark: "#38BDF8"}
	crimson = lipgloss.AdaptiveColor{Light: "#b91c1c", Dark: "#EF4444"}

	// A pill's background is its colour at 12% over the panel. The values are
	// worked out here rather than at run time so a terminal without truecolor
	// still gets a flat, readable fill.
	amberTint   = lipgloss.AdaptiveColor{Light: "#fdf0d5", Dark: "#2C2213"}
	emeraldTint = lipgloss.AdaptiveColor{Light: "#d9f5e9", Dark: "#112521"}
	crimsonTint = lipgloss.AdaptiveColor{Light: "#fde4e4", Dark: "#2C171A"}
)

var (
	boldStyle     = lipgloss.NewStyle().Bold(true)
	inkStyle      = lipgloss.NewStyle().Foreground(ink)
	mutedStyle    = lipgloss.NewStyle().Foreground(muted)
	dimStyle      = lipgloss.NewStyle().Foreground(dim)
	hairlineStyle = lipgloss.NewStyle().Foreground(hairline)
	amberStyle    = lipgloss.NewStyle().Foreground(amber)
	emeraldStyle  = lipgloss.NewStyle().Foreground(emerald)
	cyanStyle     = lipgloss.NewStyle().Foreground(cyan)
	crimsonStyle  = lipgloss.NewStyle().Foreground(crimson)
)

// sectionRule is a section heading with a hairline running to the edge of the
// screen, so a long view reads as groups rather than as one list. The rule is
// the quietest thing on the screen: it groups without competing.
func sectionRule(title string, width int) string {
	label := " " + mutedStyle.Render(title) + " "
	rule := max(width-lipgloss.Width(label)-2, 0)
	return hairlineStyle.Render("──") + label + hairlineStyle.Render(strings.Repeat("─", rule))
}

// spinnerFrames are the ten frames of the working spinner. They are the
// braille dots every terminal draws at the same width, so the line never
// shifts as the frame turns.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// spinner is the frame to draw now.
func (m model) spinner() string {
	return amberStyle.Render(spinnerFrames[m.frame%len(spinnerFrames)])
}

// pill draws a one-row status pill: the symbol first, then the word, on the
// colour's 12% tint. A terminal pill is one row tall, so the brand's 1px
// border becomes the tint's edge rather than a box around the text.
func pill(symbol, word string, colour, tint lipgloss.AdaptiveColor) string {
	if symbol != "" {
		word = symbol + " " + word
	}
	return lipgloss.NewStyle().
		Foreground(colour).
		Background(tint).
		Padding(0, 1).
		Render(word)
}

// tabular pads a number to a fixed width so a column of them lines up. A
// terminal's digits are already monospaced, so this is the terminal's
// `tabular-nums`: every value takes the same room, and a live figure never
// moves the layout around it.
func tabular(format string, width int, v float64) string {
	return fmt.Sprintf("%*s", width, fmt.Sprintf(format, v))
}

// latencyText is a measured round trip, in the shortest honest form: one
// decimal below ten milliseconds, whole milliseconds above it, and a floor
// rather than a fake zero for a call that came back at once. Every form is
// padded to the same width, so a figure that changes never moves the layout
// around it.
func latencyText(ms float64) string {
	switch {
	case ms < 0.1:
		return "<0.1ms"
	case ms < 10:
		return tabular("%.1fms", 6, ms)
	}
	return tabular("%.0fms", 6, ms)
}

// costPill is the money a step cost, in the mono figures the brand asks for.
func costPill(usd float64) string {
	if usd < 0.005 {
		return mutedStyle.Render("under $0.01")
	}
	return amberStyle.Render(fmt.Sprintf("$%.2f", usd))
}

// paneBox draws one pane of the workspace: a 1px rounded border, amber while
// the keys go to it and hairline while they do not. The pane's name sits in
// the top edge, so the eye knows what it is looking at without reading the
// first row of the body. The body is cut to exactly the room the pane has, so
// a long feed never pushes the prompt off the screen and never eats the border.
func paneBox(title, body string, width, height int, focused bool) string {
	edge, titleStyle := hairline, mutedStyle
	if focused {
		edge, titleStyle = amber, amberStyle.Bold(true)
	}
	edgeStyle := lipgloss.NewStyle().Foreground(edge)
	innerW, innerH := max(width-2, 4), max(height-2, 1)

	// The top edge is drawn by hand rather than by the border style, because
	// a border style cannot carry a label.
	label := ""
	if title != "" {
		label = " " + titleStyle.Render(clip(title, max(innerW-4, 1))) + " "
	}
	rule := max(innerW-lipgloss.Width(label)-1, 0)
	lines := make([]string, 0, height)
	lines = append(lines, edgeStyle.Render("╭─")+label+edgeStyle.Render(strings.Repeat("─", rule)+"╮"))

	bodyLines := strings.Split(fitBlock(body, innerW, innerH), "\n")
	for i := 0; i < innerH; i++ {
		line := ""
		if i < len(bodyLines) {
			line = bodyLines[i]
		}
		pad := max(innerW-lipgloss.Width(line), 0)
		lines = append(lines, edgeStyle.Render("│")+line+strings.Repeat(" ", pad)+edgeStyle.Render("│"))
	}
	lines = append(lines, edgeStyle.Render("╰"+strings.Repeat("─", innerW)+"╯"))
	return strings.Join(lines, "\n")
}

// fitBlock cuts text to the room a pane has: no line wider than width, no more
// than height lines. It is done before the border is drawn, because a style's
// MaxWidth would cut the border itself.
func fitBlock(body string, width, height int) string {
	lines := strings.Split(body, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = clip(line, width)
	}
	return strings.Join(lines, "\n")
}

// fill paints a background behind text that already carries its own colours.
//
// A nested style ends with a reset, and a reset clears the fill as well as the
// colour, so a box whose interior is built from coloured words would only be
// painted up to the first one. Putting the fill back after every reset is what
// makes the raised surface continuous.
func fill(bg lipgloss.AdaptiveColor, s string) string {
	seq := backgroundSeq(bg)
	if seq == "" {
		return s
	}
	return strings.ReplaceAll(s, "\x1b[0m", "\x1b[0m"+seq) + "\x1b[0m"
}

// backgroundSeq is the escape sequence that turns a background on, taken from
// the renderer itself so it matches whatever colour profile is in use.
func backgroundSeq(bg lipgloss.AdaptiveColor) string {
	probe := lipgloss.NewStyle().Background(bg).Render("x")
	if !strings.HasPrefix(probe, "\x1b[") {
		return ""
	}
	if i := strings.IndexByte(probe, 'm'); i > 0 {
		return probe[:i+1]
	}
	return ""
}

// cardBox draws the prompt composer: the same rounded border, always amber
// because the composer is where typing goes, on the raised panel surface.
func cardBox(body string, width int) string {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(amber).
		Background(panel).
		Width(max(width-2, 4)).
		Render(fill(panel, body))
}
