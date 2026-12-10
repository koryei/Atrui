package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// atruiWordmark is the static Big-font "ATRUI" wordmark shown on the home
// canvas and returned by Banner.
var atruiWordmark = []string{
	"       _______ _____  _    _ _____",
	"    /\\|__   __|  __ \\| |  | |_   _|",
	"   /  \\  | |  | |__) | |  | | | |",
	"  / /\\ \\ | |  |  _  /| |  | | | |",
	" / ____ \\| |  | | \\ \\| |__| |_| |_",
	"/_/    \\_\\_|  |_|  \\_\\\\____/|_____|",
}

// atruiMark is the static braille Atrui mark (one orchestrator node branching
// into three worker nodes).
var atruiMark = []string{
	"                         ⣴⣿⣿⣦",
	"                  ⢀⣀⣤⣤⣶⠶⠿⢿⣿⣿⠟",
	"  ⢀⣤⣶⣶⣦⣄   ⣀⣀⣤⣴⣶⠾⠟⠛⠋⠉⠁",
	" ⢠⣿⣿⣿⣿⣿⣿⣶⣿⣿⣛⣉⣉⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣶⣿⣿⣦",
	" ⠘⣿⣿⣿⣿⣿⣿⠿⣿⣿⣭⣉⣉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠿⣿⣿⠟",
	"  ⠈⠛⠿⠿⠟⠋   ⠉⠉⠛⠻⠿⢶⣦⣤⣄⣀⡀",
	"                  ⠈⠉⠛⠛⠿⠶⣶⣾⣿⣿⣦",
	"                         ⠻⣿⣿⠟",
}

var (
	artRampDark  = hexRamp("#34C46F", "#8A948C", 16)
	artRampLight = hexRamp("#0B7A3E", "#5F6961", 16)
)

// renderBrailleMark colours atruiMark along its width from accent at the
// orchestrator on the left to muted grey at the workers on the right.
func renderBrailleMark() []string {
	cols := blockWidth(atruiMark)
	ramp := artRampDark
	if !lipgloss.HasDarkBackground() {
		ramp = artRampLight
	}
	out := make([]string, len(atruiMark))
	for y, row := range atruiMark {
		var b strings.Builder
		x := 0
		for _, ch := range row {
			if ch == ' ' {
				b.WriteRune(' ')
				x++
				continue
			}
			pos := 0.0
			if cols > 1 {
				pos = float64(x) / float64(cols-1)
			}
			idx := min(max(int(pos*float64(len(ramp)-1)+0.5), 0), len(ramp)-1)
			b.WriteString(lipgloss.NewStyle().Foreground(ramp[idx]).Render(string(ch)))
			x++
		}
		out[y] = b.String()
	}
	return out
}

// blockWidth is the widest visible line in a block of plain or styled rows.
func blockWidth(rows []string) int {
	w := 0
	for _, r := range rows {
		w = max(w, lipgloss.Width(r))
	}
	return w
}

func hexRamp(from, to string, n int) []lipgloss.AdaptiveColor {
	ramp := make([]lipgloss.AdaptiveColor, n)
	for i := 0; i < n; i++ {
		t := 0.0
		if n > 1 {
			t = float64(i) / float64(n-1)
		}
		ramp[i] = lipgloss.AdaptiveColor{
			Light: blendHex(from, to, t),
			Dark:  blendHex(from, to, t),
		}
	}
	return ramp
}

func blendHex(from, to string, t float64) string {
	fr, fg, fb, okFrom := parseHex(from)
	tr, tg, tb, okTo := parseHex(to)
	if !okFrom || !okTo {
		return from
	}
	t = math.Min(math.Max(t, 0), 1)
	return fmt.Sprintf("#%02x%02x%02x",
		int(math.Round(fr+(tr-fr)*t)),
		int(math.Round(fg+(tg-fg)*t)),
		int(math.Round(fb+(tb-fb)*t)))
}

func parseHex(s string) (r, g, b float64, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return 0, 0, 0, false
	}
	value, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(value >> 16 & 0xff), float64(value >> 8 & 0xff), float64(value & 0xff), true
}
