package tui

import (
	"embed"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// This file is the text-to-ASCII half of the screen's art: a FIGlet renderer,
// the same engine behind ascii-magic.com's text-to-ascii page. A FIGlet font
// is a plain text file that draws every printable character as a small block
// of rows, and the renderer lays those blocks side by side, sliding each one
// left until it touches the one before it.
//
// The fonts are the real .flf files, embedded so the binary stays a single
// file and the screen never reads from disk to draw its own name. See
// fonts/NOTICE.md for where each one came from and its licence.

//go:embed fonts/*.flf
var fontFiles embed.FS

// figFont is one parsed FIGlet font: how tall its letters are, which character
// stands for a hard blank, and the rows of every character it can draw.
type figFont struct {
	name      string
	height    int
	hardblank rune
	// glyphs holds the rows of each character, already padded to the same
	// width so two of them can be laid side by side without measuring.
	glyphs map[rune][]string
	// smush says how tightly neighbouring letters may be pushed together.
	smush smushMode
}

// smushMode is the font's own answer to "how close may two letters sit". The
// bits are FIGlet's fullLayout field, which is why they are named after it.
type smushMode uint32

const (
	smEqual     smushMode = 1 << iota // two of the same character merge into one
	smLowline                         // an underscore swallows a bracket beside it
	smHierarchy                       // the heavier of two brackets wins
	smPair                            // [] {} () facing each other become |
	smBigX                            // /\ becomes |, \/ becomes Y, >< becomes X
	smHardblank                       // two hard blanks merge
	smKerning                         // slide letters together over blank columns
	smSmushing                        // merge letters that touch, using the rules above
)

// figFontNames are the fonts the screen offers, in the order /font lists them.
// The first is the default: it is the widest, boldest face and reads as a
// banner rather than as text.
var figFontNames = []string{
	"ANSI Shadow", "Standard", "Slant", "Big", "Block",
	"Doom", "Ghost", "Mini", "Small", "Star Wars",
}

// figFontFiles maps a font's display name to the file it is read from. The
// names are the ones ascii-magic.com uses, so a person who liked a font there
// finds the same one here.
var figFontFiles = map[string]string{
	"ANSI Shadow": "fonts/ANSI_Shadow.flf",
	"Standard":    "fonts/Standard.flf",
	"Slant":       "fonts/Slant.flf",
	"Big":         "fonts/Big.flf",
	"Block":       "fonts/Block.flf",
	"Doom":        "fonts/Doom.flf",
	"Ghost":       "fonts/Ghost.flf",
	"Mini":        "fonts/Mini.flf",
	"Small":       "fonts/Small.flf",
	"Star Wars":   "fonts/Star_Wars.flf",
}

// defaultFigFont is the face the wordmark is drawn in unless a person picks
// another one. It is the clearest of the ten at the size the canvas draws it:
// the shadowed faces read as a jumble of blocks once the letters are only a
// few rows tall.
const defaultFigFont = "Big"

// The fonts are parsed once, on first use, and shared from then on. Parsing
// all ten takes a few milliseconds, which is why it is not done at startup.
var (
	figOnce  sync.Once
	figCache map[string]*figFont
)

// figFontFor returns a parsed font by its display name, or the default font
// when the name is unknown. It never fails: a screen that cannot draw its own
// name is worse than one drawing it in the wrong face.
func figFontFor(name string) *figFont {
	figOnce.Do(func() {
		figCache = make(map[string]*figFont, len(figFontFiles))
		for display, file := range figFontFiles {
			data, err := fontFiles.ReadFile(file)
			if err != nil {
				continue
			}
			if f, err := parseFigFont(display, string(data)); err == nil {
				figCache[display] = f
			}
		}
	})
	if f, ok := figCache[name]; ok {
		return f
	}
	if f, ok := figCache[defaultFigFont]; ok {
		return f
	}
	return nil
}

// parseFigFont reads one .flf file. The format is a header line, a block of
// comments, then one block of rows per printable character from space to ~.
func parseFigFont(name, data string) (*figFont, error) {
	lines := strings.Split(strings.ReplaceAll(data, "\r\n", "\n"), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "flf2a") {
		return nil, fmt.Errorf("%s: not a FIGlet font", name)
	}
	header := lines[0]
	if len(header) < 6 {
		return nil, fmt.Errorf("%s: header is too short", name)
	}
	// The sixth character of the header is the hard blank: the character a
	// font uses to keep a gap that must not be closed up.
	hardblank, _ := utf8.DecodeRuneInString(header[5:])

	fields := strings.Fields(header[6:])
	numbers := make([]int, len(fields))
	for i, field := range fields {
		// A field that is not a number is left as zero, which is what FIGlet
		// itself does with a header it does not fully understand.
		numbers[i], _ = strconv.Atoi(field)
	}
	at := func(i int) int {
		if i < len(numbers) {
			return numbers[i]
		}
		return 0
	}
	height, comments := at(0), at(4)
	if height <= 0 {
		return nil, fmt.Errorf("%s: height is %d", name, height)
	}
	// fullLayout is the eighth field. Older fonts stop before it and carry
	// only oldLayout, which uses the same low bits, so either one works.
	layout := smushMode(at(6))
	if layout == 0 {
		layout = smushMode(at(3))
	}

	f := &figFont{name: name, height: height, hardblank: hardblank, glyphs: map[rune][]string{}}
	f.smush = layout & (smSmushing | smKerning)
	if f.smush == 0 {
		// A font that asks for neither still looks wrong with letters jammed
		// together, so kerning is the floor.
		f.smush = smKerning
	}

	// Skip the header and the comment block, then read the 95 printable
	// characters in order.
	row := 1 + comments
	for ch := rune(32); ch <= '~'; ch++ {
		if row+height > len(lines) {
			return nil, fmt.Errorf("%s: stops before %q", name, ch)
		}
		block := lines[row : row+height]
		row += height
		f.glyphs[ch] = f.trimGlyph(block)
	}
	return f, nil
}

// trimGlyph turns one character's raw rows into padded rows: the end-of-line
// marker is removed, the hard blank becomes a space, and every row is widened
// to the widest one so the rows line up.
func (f *figFont) trimGlyph(block []string) []string {
	// The marker is whatever ends the first row. FIGlet puts one at the end of
	// every row and two at the end of the last, so it is stripped from the end
	// of each row rather than counted.
	endmark := rune(0)
	if len(block) > 0 {
		if r, size := utf8.DecodeLastRuneInString(block[0]); size > 0 {
			endmark = r
		}
	}
	rows := make([]string, len(block))
	width := 0
	for i, raw := range block {
		line := raw
		if endmark != 0 {
			for strings.HasSuffix(line, string(endmark)) {
				line = strings.TrimSuffix(line, string(endmark))
			}
		}
		if f.hardblank != 0 {
			line = strings.ReplaceAll(line, string(f.hardblank), " ")
		}
		rows[i] = line
		width = max(width, utf8.RuneCountInString(line))
	}
	for i, line := range rows {
		if n := utf8.RuneCountInString(line); n < width {
			rows[i] = line + strings.Repeat(" ", width-n)
		}
	}
	return rows
}

// render draws text in the font. Letters are slid together as far as the
// font's own rules allow, which is what makes a FIGlet banner look drawn
// rather than typed. A character the font cannot draw is skipped.
func (f *figFont) render(text string) []string {
	if f == nil {
		return nil
	}
	out := make([]string, f.height)
	width := 0
	for _, ch := range text {
		glyph, ok := f.glyphs[ch]
		if !ok {
			glyph, ok = f.glyphs['?']
			if !ok {
				continue
			}
		}
		overlap := f.overlap(out, width, glyph)
		for i := 0; i < f.height; i++ {
			out[i] = f.merge(out[i], glyph[i], overlap)
		}
		width = max(width, utf8.RuneCountInString(out[0]))
	}
	for i, line := range out {
		out[i] = strings.TrimRight(line, " ")
	}
	return out
}

// overlap is how many columns the next letter may slide left over the text so
// far. It is the smallest amount any row allows, because every row has to
// agree or the letters would collide somewhere.
func (f *figFont) overlap(out []string, width int, glyph []string) int {
	best := -1
	for i := 0; i < f.height; i++ {
		left := ""
		if i < len(out) {
			left = out[i]
		}
		right := glyph[i]

		// The last column of the left row that has something in it.
		leftEnd := utf8.RuneCountInString(left) - 1
		leftRunes := []rune(left)
		for leftEnd >= 0 && leftRunes[leftEnd] == ' ' {
			leftEnd--
		}
		// The first column of the right row that has something in it.
		rightRunes := []rune(right)
		rightStart := 0
		for rightStart < len(rightRunes) && rightRunes[rightStart] == ' ' {
			rightStart++
		}

		// How far right can slide before its first mark reaches the left
		// row's last mark. One extra column is allowed when a row is empty,
		// because there is nothing there to collide with.
		amount := rightStart + width - 1 - leftEnd
		if leftEnd < 0 || rightStart >= len(rightRunes) {
			amount++
		}
		if best < 0 || amount < best {
			best = amount
		}
	}
	if best < 0 {
		return 0
	}
	// Kerning only closes blank columns, so it stops one short of touching.
	// Smushing may go all the way, because the touching characters merge.
	if f.smush&smSmushing == 0 {
		best--
	}
	return max(best, 0)
}

// merge joins one row of the text so far with one row of the next letter,
// letting the two overlap by the given number of columns. Where they overlap,
// the font's smushing rules decide which character survives.
func (f *figFont) merge(left, right string, overlap int) string {
	l := []rune(left)
	r := []rune(right)
	if overlap > len(r) {
		overlap = len(r)
	}
	if overlap > len(l) {
		overlap = len(l)
	}
	for i := 0; i < overlap; i++ {
		pos := len(l) - overlap + i
		if pos < 0 {
			continue
		}
		if merged, ok := f.smushChars(l[pos], r[i]); ok {
			l[pos] = merged
		}
	}
	return string(l) + string(r[overlap:])
}

// smushChars decides what two characters become when they land on the same
// column. The rules are FIGlet's own, in its order of precedence.
func (f *figFont) smushChars(left, right rune) (rune, bool) {
	if left == ' ' {
		return right, true
	}
	if right == ' ' {
		return left, true
	}
	if f.smush&smSmushing == 0 {
		return 0, false
	}
	if left == f.hardblank || right == f.hardblank {
		if f.smush&smHardblank != 0 && left == right {
			return left, true
		}
		return 0, false
	}
	if f.smush&smEqual != 0 && left == right {
		return left, true
	}
	if f.smush&smLowline != 0 {
		if left == '_' && strings.ContainsRune("|/\\[]{}()<>", right) {
			return right, true
		}
		if right == '_' && strings.ContainsRune("|/\\[]{}()<>", left) {
			return left, true
		}
	}
	if f.smush&smHierarchy != 0 {
		if lc, rc := bracketClass(left), bracketClass(right); lc > 0 && rc > 0 && lc != rc {
			if lc > rc {
				return left, true
			}
			return right, true
		}
	}
	if f.smush&smPair != 0 {
		switch string([]rune{left, right}) {
		case "[]", "][", "{}", "}{", "()", ")(":
			return '|', true
		}
	}
	if f.smush&smBigX != 0 {
		switch string([]rune{left, right}) {
		case "/\\":
			return '|', true
		case "\\/":
			return 'Y', true
		case "><":
			return 'X', true
		}
	}
	return 0, false
}

// bracketClass ranks the bracket characters by how heavy they look, which is
// the order FIGlet's hierarchy rule uses.
func bracketClass(r rune) int {
	switch r {
	case '|':
		return 1
	case '/', '\\':
		return 2
	case '[', ']':
		return 3
	case '{', '}':
		return 4
	case '(', ')':
		return 5
	case '<', '>':
		return 6
	}
	return 0
}

// figWidth is how wide a rendered banner is.
func figWidth(rows []string) int {
	width := 0
	for _, row := range rows {
		width = max(width, utf8.RuneCountInString(row))
	}
	return width
}

// trimBlankRows drops the empty rows a font leaves above and below its
// letters, so a banner is exactly as tall as what it draws. Several fonts
// reserve a blank row for descenders that "ATRUI" never uses.
func trimBlankRows(rows []string) []string {
	start, end := 0, len(rows)
	for start < end && strings.TrimSpace(rows[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(rows[end-1]) == "" {
		end--
	}
	return rows[start:end]
}
