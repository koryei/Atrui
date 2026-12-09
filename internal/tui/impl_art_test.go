package tui

import (
	"strings"
	"testing"
)

// The mark is one node on the left branching into three on the right, so the
// picture has to have something on the left, something on the right, and a
// line joining them.
func TestTheMarkHasANodeOnEachSideAndALineBetween(t *testing.T) {
	rows := renderArt(lookBraille, 40, 10)
	cols := artWidth(rows)

	// Which columns of the picture have anything in them.
	filled := make([]bool, cols)
	for _, line := range rows {
		for x, cell := range line {
			if cell.ch != ' ' {
				filled[x] = true
			}
		}
	}
	left, right, middle := false, false, false
	for x, on := range filled {
		switch {
		case x < cols/3:
			left = left || on
		case x > cols*2/3:
			right = right || on
		default:
			middle = middle || on
		}
	}
	if !left || !right || !middle {
		t.Fatalf("the mark is missing a part: left=%v middle=%v right=%v", left, middle, right)
	}
}

// Three workers means the picture reaches the top and the bottom of its box,
// not just the middle.
func TestTheMarkReachesTheTopAndTheBottom(t *testing.T) {
	rows := renderArt(lookBraille, 40, 10)
	first, last := artText(rows)[0], artText(rows)[len(rows)-1]
	if strings.TrimSpace(first) == "" {
		t.Error("the top row is empty, so the upper worker is missing")
	}
	if strings.TrimSpace(last) == "" {
		t.Error("the bottom row is empty, so the lower worker is missing")
	}
}

// The mark keeps its proportions whatever the box, because the design is laid
// out in a fixed box and fitted into the room rather than stretched to it.
func TestTheMarkKeepsItsProportionsInEveryLook(t *testing.T) {
	for _, look := range []artLook{lookBraille, lookClassic, lookHalftone, lookDither, lookTiles} {
		rows := renderArt(look, 40, 10)
		// The picture is twice as wide as it is tall, so the leftmost and
		// rightmost filled columns are far apart and the top and bottom rows
		// are both used.
		text := artText(rows)
		firstFilled, lastFilled := -1, -1
		for x := 0; x < artWidth(rows); x++ {
			for _, line := range text {
				if runeAt(line, x) != ' ' {
					if firstFilled < 0 {
						firstFilled = x
					}
					lastFilled = x
					break
				}
			}
		}
		if firstFilled < 0 {
			t.Fatalf("%s drew nothing", look)
		}
		if span := lastFilled - firstFilled; span < 20 {
			t.Errorf("%s: the mark spans %d columns of 40, which is too narrow", look, span)
		}
	}
}

// runeAt reads one character of a row, treating anything past the end as a
// space so a caller never has to bounds-check.
func runeAt(s string, i int) rune {
	r := []rune(s)
	if i < 0 || i >= len(r) {
		return ' '
	}
	return r[i]
}

// The colour ramp runs from the orchestrator's accent to the workers' muted, so
// its ends are the two colours it was built from.
func TestTheColourRampRunsFromAccentToMuted(t *testing.T) {
	ramp := hexRamp("#34C46F", "#8A948C", 5)
	if len(ramp) != 5 {
		t.Fatalf("ramp has %d steps", len(ramp))
	}
	if got := ramp[0].Dark; got != "#34c46f" {
		t.Errorf("the ramp starts at %q", got)
	}
	if got := ramp[4].Dark; got != "#8a948c" {
		t.Errorf("the ramp ends at %q", got)
	}
	// The middle is neither end, or the gradient is not a gradient.
	if ramp[2].Dark == ramp[0].Dark || ramp[2].Dark == ramp[4].Dark {
		t.Errorf("the middle of the ramp is an end: %q", ramp[2].Dark)
	}
}

// A colour that cannot be read comes back unchanged rather than crashing the
// screen, because a typo in a hex value is not worth a panic.
func TestABadColourIsLeftAlone(t *testing.T) {
	if got := blendHex("not-a-colour", "#8A948C", 0.5); got != "not-a-colour" {
		t.Errorf("blendHex = %q", got)
	}
	if _, _, _, ok := parseHex("#12345"); ok {
		t.Error("a five-digit colour was accepted")
	}
	if _, _, _, ok := parseHex("#zzzzzz"); ok {
		t.Error("a colour with no digits was accepted")
	}
}

// The picture is drawn with no colour codes in it, so it can be measured and
// centred before it is coloured.
func TestTheDrawnPictureCarriesNoEscapeCodes(t *testing.T) {
	for _, row := range artText(renderArt(lookBraille, 40, 10)) {
		if strings.ContainsRune(row, 0x1b) {
			t.Fatalf("a picture row carries an escape code: %q", row)
		}
	}
}

// artLines drops the blank cells at the end of each row, so the block can be
// centred without a ragged right edge.
func TestArtLinesDropsTheTrailingBlanks(t *testing.T) {
	rows := [][]artCell{
		{{ch: '█'}, {ch: ' '}, {ch: ' '}},
		{{ch: ' '}, {ch: ' '}, {ch: ' '}},
	}
	got := artLines(rows)
	if got[0] != "█" {
		t.Errorf("row 0 = %q, want %q", got[0], "█")
	}
	if got[1] != "" {
		t.Errorf("row 1 = %q, want empty", got[1])
	}
}
