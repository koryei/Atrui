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
	// smush is the font's whole layout field: both the mode bits that say
	// whether letters may touch and the rule bits that say what happens when
	// they do. Keeping the rules is what lets two letters merge instead of one
	// of them being thrown away.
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

// smushRules are the bits that say which characters may merge. They are read
// apart from the two mode bits because a font sets both: the mode says whether
// letters may touch at all, the rules say what happens when they do.
const smushRules = smEqual | smLowline | smHierarchy | smPair | smBigX | smHardblank

// figFontNames are the fonts the screen offers, in the order /font lists them.
// The first is the default: it is the widest, boldest face and reads as a
// banner rather than as text.
var figFontNames = []string{
	"ANSI Shadow", "Standard", "Slant", "Big", "Block",
	"Doom", "Ghost", "Graffiti", "Mini", "Small", "Star Wars",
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
	"Graffiti":    "fonts/Graffiti.flf",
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
	// only oldLayout, which is not the same thing: it is a signed value where
	// -1 means full width, 0 means kerning, and anything above zero means
	// smushing with that many rules.
	layout := smushMode(0)
	if len(numbers) > 6 {
		layout = smushMode(numbers[6])
	} else {
		switch old := at(3); {
		case old == 0:
			layout = smKerning
		case old < 0:
			layout = 0
		default:
			layout = smushMode(old&31) | smSmushing
		}
	}

	f := &figFont{name: name, height: height, hardblank: hardblank, glyphs: map[rune][]string{}}
	f.smush = layout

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
// trimGlyph turns one character's raw rows into padded rows: the end-of-line
// marker is removed and every row is widened to the widest one so the rows
// line up. The hard blank is left in place, because it is not a space: it is a
// gap the font insists on, and the smushing rules treat it differently. It is
// turned into a space once the whole banner is drawn.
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
	buffer := make([]string, f.height)
	prevWidth := 0
	for _, ch := range text {
		glyph, ok := f.glyphs[ch]
		if !ok {
			glyph, ok = f.glyphs['?']
			if !ok {
				continue
			}
		}
		curWidth := utf8.RuneCountInString(glyph[0])
		amount := f.smushAmount(buffer, glyph, prevWidth, curWidth)
		for i := 0; i < f.height; i++ {
			buffer[i] = f.smushRow(buffer[i], glyph[i], amount)
		}
		prevWidth = curWidth
	}
	for i, line := range buffer {
		if f.hardblank != 0 {
			line = strings.ReplaceAll(line, string(f.hardblank), " ")
		}
		buffer[i] = strings.TrimRight(line, " ")
	}
	return buffer
}

// smushAmount is how many columns the next letter may slide left over the text
// so far. Every row has to agree, so it is the smallest amount any row allows,
// and it can never be more than the letter is wide.
//
// A row allows the blank columns at the end of the text plus the blank columns
// at the start of the letter, which brings the two exactly side by side. One
// more column is allowed when the two characters that would then meet are
// allowed to merge, and that is the column where they land on top of each
// other.
func (f *figFont) smushAmount(buffer, glyph []string, prevWidth, curWidth int) int {
	if f.smush&(smSmushing|smKerning) == 0 {
		return 0
	}
	best := curWidth
	for row := 0; row < f.height; row++ {
		l, r := []rune(buffer[row]), []rune(glyph[row])

		// The last column of the text so far that has something in it.
		lineEnd := len(l) - 1
		for lineEnd >= 0 && l[lineEnd] == ' ' {
			lineEnd--
		}
		if lineEnd < 0 {
			lineEnd = 0
		}
		var left rune
		if lineEnd < len(l) {
			left = l[lineEnd]
		} else {
			lineEnd = 0
		}

		// The first column of the letter that has something in it.
		lead := 0
		for lead < len(r) && r[lead] == ' ' {
			lead++
		}
		var right rune
		if lead < len(r) {
			right = r[lead]
		} else {
			lead = len(r)
		}

		amount := lead + len(l) - 1 - lineEnd
		if left == 0 || left == ' ' {
			amount++
		} else if right != 0 && f.canSmush(left, right, prevWidth, curWidth) {
			amount++
		}
		if amount < best {
			best = amount
		}
	}
	return max(best, 0)
}

// smushRow lays one row of the next letter over one row of the text so far,
// letting the two share the last amount columns. Where two characters land on
// the same column, the font's rules decide which one survives.
func (f *figFont) smushRow(left, right string, amount int) string {
	l, r := []rune(left), []rune(right)
	for i := 0; i < amount; i++ {
		at := len(l) - amount + i
		if at < 0 || at >= len(l) || i >= len(r) {
			continue
		}
		if merged, ok := f.smushChars(l[at], r[i]); ok {
			l[at] = merged
		}
	}
	if amount > len(r) {
		amount = len(r)
	}
	return string(l) + string(r[amount:])
}

// smushing reports whether the font lets letters touch at all.
func (f *figFont) smushing() bool { return f.smush&smSmushing != 0 }

// canSmush reports whether two characters may share a column. It is the same
// question smushChars answers, asked for a yes or no.
func (f *figFont) canSmush(left, right rune, prevWidth, curWidth int) bool {
	_, ok := f.smushChars(left, right)
	return ok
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
	if !f.smushing() {
		return 0, false
	}
	if f.smush&smushRules == 0 {
		// A font that smushes without naming any rules wants the simplest
		// one: the character that arrives later wins, unless one of them is
		// a hard blank, which always gives way to a visible character.
		if left == f.hardblank {
			return right, true
		}
		if right == f.hardblank {
			return left, true
		}
		return right, true
	}
	if f.smush&smHardblank != 0 && left == f.hardblank && right == f.hardblank {
		return left, true
	}
	if left == f.hardblank || right == f.hardblank {
		return 0, false
	}
	if f.smush&smEqual != 0 && left == right {
		return left, true
	}
	for _, rule := range hierarchyRules {
		if rule.lowline && f.smush&smLowline == 0 {
			continue
		}
		if !rule.lowline && f.smush&smHierarchy == 0 {
			continue
		}
		if strings.ContainsRune(rule.light, left) && strings.ContainsRune(rule.heavy, right) {
			return right, true
		}
		if strings.ContainsRune(rule.light, right) && strings.ContainsRune(rule.heavy, left) {
			return left, true
		}
	}
	if f.smush&smPair != 0 {
		for _, pair := range []string{string([]rune{left, right}), string([]rune{right, left})} {
			if pair == "[]" || pair == "{}" || pair == "()" {
				return '|', true
			}
		}
	}
	if f.smush&smBigX != 0 {
		switch {
		case left == '/' && right == '\\':
			return '|', true
		case left == '\\' && right == '/':
			return 'Y', true
		case left == '>' && right == '<':
			return 'X', true
		}
	}
	return 0, false
}

// hierarchyRules are FIGlet's ordered pairs for the lowline and hierarchy
// rules. When one character from heavy meets one from light, the heavier one
// is the one left on the page.
var hierarchyRules = []struct {
	lowline      bool
	light, heavy string
}{
	{true, "_", `|/\[]{}()<>`},
	{false, "|", `/\[]{}()<>`},
	{false, `\/`, `[]{}()<>`},
	{false, "[]", "{}()<>"},
	{false, "{}", "()<>"},
	{false, "()", "<>"},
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
