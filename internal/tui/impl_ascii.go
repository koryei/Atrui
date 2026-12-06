package tui

import (
	"math"
	"strings"
)

// This file is the picture half of the screen's art: the five ways of drawing
// a shape out of characters that the Devault ASCII library shows off — classic
// ASCII, braille, halftone dots, dither and brick tiles.
//
// Every look starts from the same thing: a grayscale picture, one brightness
// per pixel. A look decides how many pixels fit in one character cell and
// which character best stands for that patch of brightness. Braille packs
// eight pixels into a cell, classic ASCII packs one, and the rest sit between.
//
// The picture itself is drawn in impl_art.go, so this file knows nothing about
// what it is drawing.

// artLook is one way of drawing a picture out of characters.
type artLook int

const (
	// lookBraille is the highest-resolution look: each character is a 2×4
	// grid of dots, so a picture keeps its curves.
	lookBraille artLook = iota
	// lookClassic is the original ASCII ramp, one brightness per character.
	lookClassic
	// lookHalftone is chunky: each character is a 2×2 block of quarter
	// squares, the way a newspaper prints a photograph.
	lookHalftone
	// lookDither is stark black and white, with the error of each pixel
	// pushed into its neighbours so gradients survive the loss.
	lookDither
	// lookTiles is a brick mosaic: the same quarter squares as halftone, but
	// every other row is shifted half a tile, so the picture reads as built
	// rather than printed.
	lookTiles
	lookCount
)

// artLookNames are the names /look accepts, in the order it lists them.
var artLookNames = []string{"braille", "classic", "halftone", "dither", "tiles"}

// defaultArtLook is the look the home canvas opens with. Braille is the
// default because it is the only one that keeps the mark's curves readable at
// the size a terminal gives it.
const defaultArtLook = lookBraille

func (l artLook) String() string {
	if int(l) < 0 || int(l) >= len(artLookNames) {
		return artLookNames[defaultArtLook]
	}
	return artLookNames[l]
}

// artLookNamed finds a look by the name a person typed. The comparison ignores
// case and surrounding spaces, because a typed command should not fail over
// either.
func artLookNamed(name string) (artLook, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for i, candidate := range artLookNames {
		if candidate == name {
			return artLook(i), true
		}
	}
	return defaultArtLook, false
}

// artCell is one drawn character: what to draw, how bright it is, and which
// part of the mark it belongs to, so the caller can colour it.
type artCell struct {
	ch rune
	// tone is how bright the cell is, from 0 to 1. It is what a colour ramp
	// is chosen from.
	tone float64
	// kind is what the cell is part of: nothing, a node, or an edge between
	// nodes. The home canvas colours the two differently.
	kind artKind
}

// artKind says which part of the mark a cell belongs to.
type artKind uint8

const (
	kindNone artKind = iota
	kindNode
	kindEdge
)

// bitmap is a grayscale picture: one brightness from 0 to 1 per pixel, and
// which part of the mark each pixel belongs to.
type bitmap struct {
	w, h int
	tone []float64
	kind []artKind
}

func newBitmap(w, h int) *bitmap {
	return &bitmap{w: w, h: h, tone: make([]float64, w*h), kind: make([]artKind, w*h)}
}

// at reads one pixel, treating anything outside the picture as empty. That
// keeps every look from needing its own bounds check.
func (b *bitmap) at(x, y int) (float64, artKind) {
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return 0, kindNone
	}
	i := y*b.w + x
	return b.tone[i], b.kind[i]
}

// set writes one pixel, keeping the brighter of the two when they overlap, so
// a node drawn over an edge stays a node.
func (b *bitmap) set(x, y int, tone float64, kind artKind) {
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return
	}
	i := y*b.w + x
	if tone > b.tone[i] {
		b.tone[i] = tone
		b.kind[i] = kind
	}
}

// renderArt draws the mark in one look, in a box of cols by rows characters.
// The result is one slice of cells per row, always exactly rows long and cols
// wide, so the caller can lay it out without measuring.
func renderArt(look artLook, cols, rows int) [][]artCell {
	cols, rows = max(cols, 1), max(rows, 1)
	switch look {
	case lookClassic:
		return renderClassic(cols, rows)
	case lookHalftone:
		return renderQuarters(cols, rows, false)
	case lookDither:
		return renderDither(cols, rows)
	case lookTiles:
		return renderQuarters(cols, rows, true)
	}
	return renderBraille(cols, rows)
}

// renderBraille packs a 2×4 grid of pixels into each character. The eight dots
// of a braille cell are numbered down the left column and then down the right,
// which is the order of the bits below.
func renderBraille(cols, rows int) [][]artCell {
	// A braille dot is half a character wide and a quarter tall, which makes
	// it square on screen.
	bm := markBitmap(cols*2, rows*4, 0.5, 0.5)
	// dotBit[y][x] is the bit for the pixel at that position in the cell.
	dotBit := [4][2]rune{
		{0x01, 0x08},
		{0x02, 0x10},
		{0x04, 0x20},
		{0x40, 0x80},
	}
	out := make([][]artCell, rows)
	for cy := 0; cy < rows; cy++ {
		line := make([]artCell, cols)
		for cx := 0; cx < cols; cx++ {
			var bits rune
			var tone float64
			var kind artKind
			for y := 0; y < 4; y++ {
				for x := 0; x < 2; x++ {
					t, k := bm.at(cx*2+x, cy*4+y)
					if t >= 0.5 {
						bits |= dotBit[y][x]
					}
					if t > tone {
						tone, kind = t, k
					}
				}
			}
			// The blank braille cell is a space rather than U+2800, so a
			// terminal that does not know braille still shows a gap.
			ch := ' '
			if bits != 0 {
				ch = 0x2800 + bits
			}
			line[cx] = artCell{ch: ch, tone: tone, kind: kind}
		}
		out[cy] = line
	}
	return out
}

// classicRamp is the original ASCII brightness ramp, darkest first. It is the
// ramp the first ASCII art used, and it is still the one that reads best.
const classicRamp = " .:-=+*#%@"

// renderClassic gives each character one pixel of the picture and picks the
// ramp character that matches its brightness.
func renderClassic(cols, rows int) [][]artCell {
	// One character is one pixel, and a character is twice as tall as it is
	// wide.
	bm := markBitmap(cols, rows, 1, 2)
	out := make([][]artCell, rows)
	for y := 0; y < rows; y++ {
		line := make([]artCell, cols)
		for x := 0; x < cols; x++ {
			t, k := bm.at(x, y)
			idx := int(t*float64(len(classicRamp)-1) + 0.5)
			line[x] = artCell{ch: rune(classicRamp[min(max(idx, 0), len(classicRamp)-1)]), tone: t, kind: k}
		}
		out[y] = line
	}
	return out
}

// quarterChars turns the four quarters of a cell into the one character that
// fills exactly those quarters. The order of the bits is top-left, top-right,
// bottom-left, bottom-right.
var quarterChars = [16]rune{
	' ', '▘', '▝', '▀',
	'▖', '▌', '▞', '▛',
	'▗', '▚', '▐', '▜',
	'▄', '▙', '▟', '█',
}

// renderQuarters draws each character as a 2×2 block of quarter squares. With
// brick set, every other row is shifted half a tile, which is what turns a
// printed-looking halftone into a mosaic of bricks.
func renderQuarters(cols, rows int, brick bool) [][]artCell {
	// A quarter square is half a character wide and half a character tall.
	bm := markBitmap(cols*2, rows*2, 0.5, 1)
	out := make([][]artCell, rows)
	for y := 0; y < rows; y++ {
		line := make([]artCell, cols)
		shift := 0
		if brick && y%2 == 1 {
			shift = 1
		}
		for x := 0; x < cols; x++ {
			var bits int
			var tone float64
			var kind artKind
			for qy := 0; qy < 2; qy++ {
				for qx := 0; qx < 2; qx++ {
					t, k := bm.at(x*2+qx+shift, y*2+qy)
					if t >= 0.5 {
						bits |= 1 << (qy*2 + qx)
					}
					if t > tone {
						tone, kind = t, k
					}
				}
			}
			line[x] = artCell{ch: quarterChars[bits], tone: tone, kind: kind}
		}
		out[y] = line
	}
	return out
}

// renderDither turns the picture black and white with Floyd–Steinberg
// dithering: each pixel is rounded to black or white, and the error it made is
// pushed into the pixels not yet drawn, so a smooth gradient becomes a pattern
// of dots instead of a hard edge.
func renderDither(cols, rows int) [][]artCell {
	bm := markBitmap(cols, rows, 1, 2)
	// Work on a copy: the error diffusion rewrites the picture as it goes.
	tone := make([]float64, len(bm.tone))
	copy(tone, bm.tone)
	at := func(x, y int) float64 {
		if x < 0 || y < 0 || x >= cols || y >= rows {
			return 0
		}
		return tone[y*cols+x]
	}
	add := func(x, y int, err float64) {
		if x < 0 || y < 0 || x >= cols || y >= rows {
			return
		}
		tone[y*cols+x] += err
	}
	out := make([][]artCell, rows)
	for y := 0; y < rows; y++ {
		line := make([]artCell, cols)
		for x := 0; x < cols; x++ {
			old := at(x, y)
			lit := old >= 0.5
			ch := ' '
			if lit {
				ch = '█'
			}
			line[x] = artCell{ch: ch, tone: old, kind: bm.kind[y*cols+x]}
			err := old
			if lit {
				err = old - 1
			}
			// The classic Floyd–Steinberg weights: seven sixteenths to the
			// next pixel, and the rest to the row below.
			add(x+1, y, err*7/16)
			add(x-1, y+1, err*3/16)
			add(x, y+1, err*5/16)
			add(x+1, y+1, err*1/16)
		}
		out[y] = line
	}
	return out
}

// artText is the plain text of a drawn picture, one string per row. It is what
// the tests compare against and what a terminal without colour shows.
func artText(rows [][]artCell) []string {
	out := make([]string, len(rows))
	for i, line := range rows {
		var b strings.Builder
		for _, cell := range line {
			b.WriteRune(cell.ch)
		}
		out[i] = b.String()
	}
	return out
}

// artWidth is how many characters wide a drawn picture is.
func artWidth(rows [][]artCell) int {
	if len(rows) == 0 {
		return 0
	}
	return len(rows[0])
}

// clamp01 keeps a brightness inside the range a colour ramp can use.
func clamp01(v float64) float64 { return math.Min(math.Max(v, 0), 1) }
