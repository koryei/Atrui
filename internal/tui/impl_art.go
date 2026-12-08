package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// This file draws the Atrui mark — one orchestrator node branching into three
// worker nodes — as a picture, and colours it.
//
// The mark is drawn from shapes rather than loaded from a file, so it stays
// sharp at any size the terminal gives it and the binary carries no image. The
// shapes are laid out in a fixed 100×50 design box, which is twice as wide as
// it is tall because a terminal character is about twice as tall as it is
// wide. Every look then maps that box onto its own grid of pixels, so the mark
// keeps its proportions whether it is drawn in braille or in plain ASCII.

const (
	// designW and designH are the box the mark is laid out in. The ratio is
	// what makes a circle look like a circle once it is drawn in characters.
	designW, designH = 100.0, 50.0

	// The orchestrator node sits on the left, the three workers on the right.
	orchestratorX, orchestratorY, orchestratorR = 16.0, 25.0, 11.0
	workerX, workerR                            = 84.0, 6.5
	// edgeHalf is half the thickness of the lines joining them.
	edgeHalf = 2.0
)

// workerYs are the heights of the three worker nodes: one above the
// orchestrator, one level with it, one below. They are spread as far apart as
// the box allows, because at the sizes the screen draws them a tighter spacing
// runs the three circles into one another and the mark reads as a bar.
var workerYs = [3]float64{6.5, 25, 43.5}

// markBitmap draws the mark into a w by h grid of pixels, where one pixel is
// pxW characters wide and pxH characters tall. The pixel size is what lets the
// same design come out the right shape in every look: braille pixels are
// square, classic ASCII pixels are two characters tall.
func markBitmap(w, h int, pxW, pxH float64) *bitmap {
	bm := newBitmap(w, h)
	if w <= 0 || h <= 0 {
		return bm
	}
	// Fit the design box into the room, keeping its proportions, and centre
	// what is left over.
	physW, physH := float64(w)*pxW, float64(h)*pxH
	scale := math.Min(physW/designW, physH/designH)
	if scale <= 0 {
		return bm
	}
	offX := (physW - designW*scale) / 2
	offY := (physH - designH*scale) / 2

	// Each pixel is sampled on a small grid inside itself, so the edges of a
	// circle come out soft instead of jagged.
	const samples = 3
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var node, edge float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					charX := (float64(x) + (float64(sx)+0.5)/samples) * pxW
					charY := (float64(y) + (float64(sy)+0.5)/samples) * pxH
					dx := (charX - offX) / scale
					dy := (charY - offY) / scale
					if insideMark(dx, dy) {
						node++
					} else if onEdge(dx, dy) {
						edge++
					}
				}
			}
			total := float64(samples * samples)
			switch {
			case node > 0:
				bm.set(x, y, node/total, kindNode)
			case edge > 0:
				bm.set(x, y, edge/total, kindEdge)
			}
		}
	}
	return bm
}

// insideMark says whether a point of the design box is inside one of the four
// nodes.
func insideMark(x, y float64) bool {
	if math.Hypot(x-orchestratorX, y-orchestratorY) <= orchestratorR {
		return true
	}
	for _, wy := range workerYs {
		if math.Hypot(x-workerX, y-wy) <= workerR {
			return true
		}
	}
	return false
}

// onEdge says whether a point lies on one of the three lines from the
// orchestrator to a worker.
func onEdge(x, y float64) bool {
	for _, wy := range workerYs {
		if distanceToSegment(x, y, orchestratorX, orchestratorY, workerX, wy) <= edgeHalf {
			return true
		}
	}
	return false
}

// distanceToSegment is how far a point is from the nearest point of a line
// segment. It is the standard projection, clamped to the segment's ends so a
// point past the end measures to the end rather than to the infinite line.
func distanceToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	lengthSquared := dx*dx + dy*dy
	if lengthSquared == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	t := ((px-x1)*dx + (py-y1)*dy) / lengthSquared
	t = math.Min(math.Max(t, 0), 1)
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}

// ---- colour --------------------------------------------------------------

// The mark is coloured along its length: the accent at the orchestrator,
// fading to grey at the workers, blended in between. Green is the brand's one
// accent and grey is what it uses for everything that is not active, so the
// gradient says what the picture says — one node handing work to three.
//
// The ramps are worked out once, as plain hex, so a terminal without truecolor
// still gets a readable set of shades rather than a single flat colour.
var (
	artRampDark  = hexRamp("#34C46F", "#8A948C", 16)
	artRampLight = hexRamp("#0B7A3E", "#5F6961", 16)
)

// hexRamp blends two hex colours into n steps, darkest first. A colour that
// cannot be parsed is skipped rather than crashing the screen.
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

// blendHex mixes two #rrggbb colours, t of the way from the first to the
// second. A colour that cannot be read comes back unchanged, so a typo shows
// as a flat colour rather than as a broken screen.
func blendHex(from, to string, t float64) string {
	fr, fg, fb, okFrom := parseHex(from)
	tr, tg, tb, okTo := parseHex(to)
	if !okFrom || !okTo {
		return from
	}
	t = clamp01(t)
	return fmt.Sprintf("#%02x%02x%02x",
		int(math.Round(fr+(tr-fr)*t)),
		int(math.Round(fg+(tg-fg)*t)),
		int(math.Round(fb+(tb-fb)*t)))
}

// parseHex reads a #rrggbb colour into its three channels.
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

// artStyle is the colour for one cell of the mark: where it sits across the
// picture decides its place on the ramp, and how bright it is decides whether
// it is drawn at all.
func artStyle(x, cols int, tone float64) lipgloss.Style {
	if tone <= 0 {
		return lipgloss.NewStyle()
	}
	ramp := artRampDark
	if lipgloss.HasDarkBackground() {
		ramp = artRampDark
	} else {
		ramp = artRampLight
	}
	pos := 0.0
	if cols > 1 {
		pos = float64(x) / float64(cols-1)
	}
	// A cell that is only partly covered is drawn dimmer, which is what gives
	// the mark its soft edge.
	idx := int(pos*float64(len(ramp)-1) + 0.5)
	idx = min(max(idx, 0), len(ramp)-1)
	style := lipgloss.NewStyle().Foreground(ramp[idx])
	if tone < 0.5 {
		style = style.Faint(true)
	}
	return style
}

// artLines turns a drawn picture into the lines the screen shows, coloured
// along its length. Trailing blank cells are dropped so the block can be
// centred without a ragged right edge.
func artLines(rows [][]artCell) []string {
	out := make([]string, len(rows))
	for y, line := range rows {
		var b strings.Builder
		last := -1
		for x, cell := range line {
			if cell.ch != ' ' {
				last = x
			}
		}
		for x := 0; x <= last; x++ {
			cell := line[x]
			if cell.ch == ' ' {
				b.WriteRune(' ')
				continue
			}
			b.WriteString(artStyle(x, len(line), cell.tone).Render(string(cell.ch)))
		}
		out[y] = b.String()
	}
	return out
}
