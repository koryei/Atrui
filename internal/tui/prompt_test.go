package tui

import (
	"strings"
	"testing"
)

// The arrow keys move a caret through the prompt, so a typo in the middle of a
// goal can be fixed without retyping the whole line.
func TestTheArrowKeysMoveThroughThePrompt(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeText(m, "helo")
	if got := m.(model).prompt; got != "helo" {
		t.Fatalf("prompt = %q", got)
	}

	// Two steps left puts the caret between "he" and "lo".
	m, _ = key(m, "left")
	m, _ = key(m, "left")
	if got := m.(model).caret(); got != 2 {
		t.Fatalf("caret = %d, want 2", got)
	}

	// Typing there fills the gap rather than appending.
	m = typeText(m, "l")
	if got := m.(model).prompt; got != "hello" {
		t.Errorf("prompt = %q, want hello", got)
	}
	if got := m.(model).caret(); got != 3 {
		t.Errorf("caret = %d, want 3", got)
	}

	// Right walks back towards the end and stops there.
	for range 10 {
		m, _ = key(m, "right")
	}
	if got := m.(model).caret(); got != 5 {
		t.Errorf("caret = %d after walking right, want 5", got)
	}
}

// Home and end jump to either end of the line.
func TestHomeAndEndJumpToTheEnds(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeText(m, "add billing")

	m, _ = key(m, "home")
	if got := m.(model).caret(); got != 0 {
		t.Errorf("caret = %d after home, want 0", got)
	}
	m, _ = key(m, "end")
	if got := m.(model).caret(); got != len([]rune("add billing")) {
		t.Errorf("caret = %d after end, want the end of the line", got)
	}
}

// Backspace removes the letter before the caret, and delete removes the one
// under it, which is what those keys do everywhere else.
func TestBackspaceAndDeleteWorkWhereTheCaretIs(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeText(m, "abcd")

	m, _ = key(m, "left")
	m, _ = key(m, "left") // caret between b and c
	m, _ = key(m, "backspace")
	if got := m.(model).prompt; got != "acd" {
		t.Errorf("after backspace prompt = %q, want acd", got)
	}
	if got := m.(model).caret(); got != 1 {
		t.Errorf("after backspace caret = %d, want 1", got)
	}

	m, _ = key(m, "delete")
	if got := m.(model).prompt; got != "ad" {
		t.Errorf("after delete prompt = %q, want ad", got)
	}
	if got := m.(model).caret(); got != 1 {
		t.Errorf("delete moved the caret to %d, want it left at 1", got)
	}
}

// A caret at either end cannot be walked off the line.
func TestTheCaretStaysInsideTheLine(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m = typeText(m, "hi")

	for range 5 {
		m, _ = key(m, "right")
	}
	if got := m.(model).caret(); got != 2 {
		t.Errorf("caret = %d past the end, want 2", got)
	}
	for range 5 {
		m, _ = key(m, "left")
	}
	if got := m.(model).caret(); got != 0 {
		t.Errorf("caret = %d before the start, want 0", got)
	}
	// Backspace at the start and delete at the end do nothing at all.
	m, _ = key(m, "backspace")
	m, _ = key(m, "end")
	m, _ = key(m, "delete")
	if got := m.(model).prompt; got != "hi" {
		t.Errorf("prompt = %q, want it untouched", got)
	}
}

// A goal longer than the box keeps the caret on screen, because the point of
// moving left is to see what is being edited.
func TestALongLineScrollsToKeepTheCaretVisible(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	m = m.setPrompt(strings.Repeat("x", 200))

	const room = 20
	for _, at := range []int{0, 1, 10, 100, 199, 200} {
		m.cursor = at
		drawn := m.promptAroundCaret(room)
		width := len([]rune(plain(drawn)))
		if width > room {
			t.Errorf("caret at %d drew %d cells, more than the %d allowed", at, width, room)
		}
		if !strings.Contains(drawn, "▏") {
			t.Errorf("caret at %d drew no caret: %q", at, drawn)
		}
	}
}
