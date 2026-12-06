package tui

import (
	"strings"
	"testing"
)

// Every look has to fill exactly the box it was given, or the picture would
// push the composer off the screen on one look and not another.
func TestEveryLookFillsTheBoxItWasGiven(t *testing.T) {
	for _, look := range []artLook{lookBraille, lookClassic, lookHalftone, lookDither, lookTiles} {
		for _, size := range [][2]int{{40, 10}, {20, 5}, {1, 1}} {
			rows := renderArt(look, size[0], size[1])
			if len(rows) != size[1] {
				t.Errorf("%s at %dx%d: %d rows", look, size[0], size[1], len(rows))
				continue
			}
			for y, line := range rows {
				if len(line) != size[0] {
					t.Errorf("%s at %dx%d: row %d is %d cells", look, size[0], size[1], y, len(line))
					break
				}
			}
		}
	}
}

// A look that is asked for a box with no room in it still answers, because a
// terminal can be resized to almost nothing.
func TestALookWithNoRoomDrawsNothingRatherThanPanicking(t *testing.T) {
	for _, look := range []artLook{lookBraille, lookClassic, lookHalftone, lookDither, lookTiles} {
		rows := renderArt(look, 0, 0)
		if len(rows) != 1 || len(rows[0]) != 1 {
			t.Errorf("%s: %d rows of %d cells", look, len(rows), len(rows[0]))
		}
	}
}

// The mark is drawn, not left blank: every look puts something on the screen.
func TestEveryLookDrawsTheMark(t *testing.T) {
	for _, look := range []artLook{lookBraille, lookClassic, lookHalftone, lookDither, lookTiles} {
		text := strings.Join(artText(renderArt(look, 40, 10)), "")
		if strings.TrimSpace(text) == "" {
			t.Errorf("%s drew nothing", look)
		}
	}
}

// Braille is the look that packs eight pixels into a character, so its cells
// are braille patterns and spaces and nothing else.
func TestTheBrailleLookDrawsOnlyBraille(t *testing.T) {
	for _, row := range artText(renderArt(lookBraille, 40, 10)) {
		for _, r := range row {
			if r == ' ' || (r >= 0x2800 && r <= 0x28ff) {
				continue
			}
			t.Fatalf("braille drew %q", r)
		}
	}
}

// The classic look is the original ASCII ramp, so its cells come from that
// ramp and nothing else.
func TestTheClassicLookDrawsOnlyTheRamp(t *testing.T) {
	for _, row := range artText(renderArt(lookClassic, 40, 10)) {
		for _, r := range row {
			if !strings.ContainsRune(classicRamp, r) {
				t.Fatalf("classic drew %q, which is not on the ramp", r)
			}
		}
	}
}

// Dither is black and white by definition: a cell is either filled or empty.
func TestTheDitherLookIsBlackAndWhite(t *testing.T) {
	for _, row := range artText(renderArt(lookDither, 40, 10)) {
		for _, r := range row {
			if r != ' ' && r != '█' {
				t.Fatalf("dither drew %q", r)
			}
		}
	}
}

// Halftone and tiles both draw quarter squares, so their cells come from that
// set and nothing else.
func TestTheQuarterLooksDrawOnlyQuarterSquares(t *testing.T) {
	allowed := map[rune]bool{}
	for _, r := range quarterChars {
		allowed[r] = true
	}
	for _, look := range []artLook{lookHalftone, lookTiles} {
		for _, row := range artText(renderArt(look, 40, 10)) {
			for _, r := range row {
				if !allowed[r] {
					t.Fatalf("%s drew %q, which is not a quarter square", look, r)
				}
			}
		}
	}
}

// Tiles shifts every other row half a tile, which is what makes it a mosaic
// rather than a halftone. The two looks must not come out identical.
func TestTilesAndHalftoneAreNotTheSamePicture(t *testing.T) {
	halftone := strings.Join(artText(renderArt(lookHalftone, 40, 10)), "\n")
	tiles := strings.Join(artText(renderArt(lookTiles, 40, 10)), "\n")
	if halftone == tiles {
		t.Error("tiles and halftone drew the same picture")
	}
}

// The names are what /look accepts, so they have to round-trip and a name
// nobody offers has to be refused rather than silently accepted.
func TestLookNamesRoundTrip(t *testing.T) {
	for i, name := range artLookNames {
		got, ok := artLookNamed(name)
		if !ok || got != artLook(i) {
			t.Errorf("%q = %v, %v", name, got, ok)
		}
		if got.String() != name {
			t.Errorf("%v prints as %q, want %q", got, got.String(), name)
		}
	}
	if _, ok := artLookNamed("watercolour"); ok {
		t.Error("an unknown look was accepted")
	}
	// Case and stray spaces are the person's typing, not a different look.
	if got, ok := artLookNamed("  BRAILLE "); !ok || got != lookBraille {
		t.Errorf("a shouted name was refused: %v, %v", got, ok)
	}
}

// A look number outside the list still prints something, because a flash
// message is not worth a panic.
func TestAnOutOfRangeLookStillPrints(t *testing.T) {
	if got := artLook(99).String(); got == "" {
		t.Error("an out-of-range look printed nothing")
	}
}
