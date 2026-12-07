package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// The orchestrator's answer is drawn as a card above the prompt, because an
// answer is more than one line and a one-line flash would cut it off.
func TestTheAnswerIsDrawnAsACard(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	m = m.onCommandDone(commandDoneMsg{reply: true, text: "1 goal running.\n- \"Add sign-in\" is building: Wave 2\nToday: $1.50 of $6.00."})

	if len(m.reply) != 3 {
		t.Fatalf("the answer became %d lines, want 3: %v", len(m.reply), m.reply)
	}
	card := m.replyView(80, 20)
	for _, want := range []string{"Atrui", "1 goal running", "Today: $1.50"} {
		if !strings.Contains(card, want) {
			t.Errorf("the card does not show %q:\n%s", want, card)
		}
	}
	if m.flash != "" {
		t.Errorf("the answer also set the flash line to %q", m.flash)
	}
}

// Typing again clears the old answer, so the screen never fills with answers to
// questions nobody is asking any more.
func TestTypingClearsTheOldAnswer(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	m = m.onCommandDone(commandDoneMsg{reply: true, text: "1 goal running."})
	if len(m.reply) == 0 {
		t.Fatal("the answer was not kept")
	}

	var next tea.Model = m
	next = typeText(next, "a")
	if got := next.(model).reply; len(got) != 0 {
		t.Errorf("the old answer survived typing: %v", got)
	}
}

// A long answer is capped, so it cannot push the prompt off a short terminal.
func TestALongAnswerIsCapped(t *testing.T) {
	var b strings.Builder
	for range 40 {
		b.WriteString("a line of the answer\n")
	}
	got := replyLines(b.String())

	if len(got) != maxReplyLines+1 {
		t.Errorf("a long answer became %d lines, want %d plus the cut mark", len(got), maxReplyLines)
	}
	if got[len(got)-1] != "…" {
		t.Errorf("the cut is not marked: %q", got[len(got)-1])
	}
}

// A blank answer draws nothing at all, rather than an empty box.
func TestAnEmptyAnswerDrawsNothing(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	if card := m.replyView(80, 20); card != "" {
		t.Errorf("an empty answer drew %q", card)
	}
}
