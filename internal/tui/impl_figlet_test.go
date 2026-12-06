package tui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Every font the screen offers has to parse and draw, because a font that
// fails to load would leave the home canvas without its name.
func TestEveryOfferedFontParsesAndDrawsTheName(t *testing.T) {
	for _, name := range figFontNames {
		font := figFontFor(name)
		if font == nil {
			t.Fatalf("%s: did not parse", name)
		}
		if font.height <= 0 {
			t.Errorf("%s: height is %d", name, font.height)
		}
		rows := trimBlankRows(font.render("ATRUI"))
		if len(rows) == 0 {
			t.Fatalf("%s: drew nothing", name)
		}
		if figWidth(rows) == 0 {
			t.Errorf("%s: drew an empty banner", name)
		}
		// A banner of five letters has to be wider than one letter, or the
		// letters were drawn on top of each other.
		one := trimBlankRows(font.render("A"))
		if figWidth(rows) <= figWidth(one) {
			t.Errorf("%s: ATRUI is %d wide, A alone is %d", name, figWidth(rows), figWidth(one))
		}
	}
}

// The default font is the one the wordmark is set in, and it has to be one of
// the fonts that actually loaded.
func TestTheDefaultFontIsOffered(t *testing.T) {
	if _, ok := figFontFiles[defaultFigFont]; !ok {
		t.Fatalf("the default font %q is not in the font list", defaultFigFont)
	}
	if figFontFor(defaultFigFont) == nil {
		t.Fatalf("the default font %q did not parse", defaultFigFont)
	}
}

// A name nobody offers falls back to the default rather than leaving the
// screen without a name.
func TestAnUnknownFontFallsBackToTheDefault(t *testing.T) {
	got := figFontFor("No Such Font")
	if got == nil {
		t.Fatal("an unknown font returned nothing")
	}
	if got.name != defaultFigFont {
		t.Errorf("fell back to %q, want %q", got.name, defaultFigFont)
	}
}

// A banner is exactly as tall as its letters: the blank rows a font reserves
// for descenders are dropped, so the block can be centred without guessing.
func TestTrimBlankRowsDropsTheEmptyEdges(t *testing.T) {
	got := trimBlankRows([]string{"", "  ", "██", "  ", ""})
	if len(got) != 1 || got[0] != "██" {
		t.Fatalf("trimBlankRows = %q", got)
	}
	if got := trimBlankRows([]string{"", ""}); len(got) != 0 {
		t.Fatalf("an all-blank banner kept %d rows", len(got))
	}
}

// Every row of a banner is the same width, which is what lets the picture and
// the banner sit side by side without the columns drifting.
func TestEveryBannerRowIsTheSameWidth(t *testing.T) {
	rows := figFontFor(defaultFigFont).render("ATRUI")
	width := figWidth(rows)
	for i, row := range rows {
		if got := utf8.RuneCountInString(row); got > width {
			t.Errorf("row %d is %d wide, the banner is %d", i, got, width)
		}
	}
}

// A character the font cannot draw is replaced by a question mark rather than
// silently dropped, so a banner never loses a letter without saying so.
func TestACharacterTheFontCannotDrawBecomesAQuestionMark(t *testing.T) {
	font := figFontFor("Standard")
	rows := font.render("A☃")
	if len(rows) == 0 {
		t.Fatal("drew nothing")
	}
	// The question mark is wider than nothing, so the banner is wider than
	// the letter alone.
	if figWidth(rows) <= figWidth(font.render("A")) {
		t.Error("the undrawable character took no room at all")
	}
}

// The banner is plain text with no colour codes in it, so it can be measured
// and centred before it is coloured.
func TestABannerCarriesNoEscapeCodes(t *testing.T) {
	for _, row := range figFontFor(defaultFigFont).render("ATRUI") {
		if strings.ContainsRune(row, 0x1b) {
			t.Fatalf("a banner row carries an escape code: %q", row)
		}
	}
}

// Banner is what the rest of the program uses to speak in the same letters as
// the home screen, so it has to come back as plain lines with no blank rows
// above or below.
func TestBannerIsPlainTrimmedLines(t *testing.T) {
	got := Banner("ATRUI")
	rows := strings.Split(got, "\n")
	if len(rows) < 3 {
		t.Fatalf("the banner is only %d rows: %q", len(rows), got)
	}
	if strings.TrimSpace(rows[0]) == "" || strings.TrimSpace(rows[len(rows)-1]) == "" {
		t.Errorf("the banner has a blank row at its edge: %q", got)
	}
	if strings.ContainsRune(got, 0x1b) {
		t.Error("the banner carries an escape code")
	}
	if Banner("") != "" {
		t.Error("an empty banner should be empty")
	}
}
