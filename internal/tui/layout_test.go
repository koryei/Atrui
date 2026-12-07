package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// A goal that is waiting for a person is not a goal that failed. They used to
// share a cross, so twelve goals that were merely waiting looked like twelve
// failures and the one that had finished was the only one that did not.
func TestWaitingAndFailedDoNotShareAMark(t *testing.T) {
	// Planning and working deliberately share a mark: both mean Atrui is busy,
	// and the difference between them is in the progress line, not the glyph.
	distinct := []string{"done", "working", "needs you", "waiting"}
	seen := map[string]string{}
	for _, state := range distinct {
		mark := threadGlyph(state)
		if other, clash := seen[mark]; clash {
			t.Errorf("%q and %q share the mark %q", state, other, mark)
		}
		seen[mark] = state
	}
	if strings.Contains(threadGlyph("needs you"), "✗") {
		t.Error("a goal waiting for a person is still drawn as a failure")
	}
}

// The goals pane grows with the terminal. At thirty-six columns on a wide
// screen, a goal's title and its progress line were both cut in half.
func TestTheGoalsPaneGrowsWithTheTerminal(t *testing.T) {
	narrow := threadsWidth(90)
	wide := threadsWidth(200)
	if wide <= narrow {
		t.Fatalf("the pane is %d wide on a 200-column screen and %d on a 90-column one", wide, narrow)
	}
	if wide > threadsWidest {
		t.Errorf("the pane took %d columns, past its ceiling of %d", wide, threadsWidest)
	}
	if narrow < threadsWide {
		t.Errorf("the pane fell to %d columns, below its floor of %d", narrow, threadsWide)
	}
	// The feed must keep the larger share, because a sentence needs more room
	// than a title does.
	if wide*2 > 200 {
		t.Errorf("the goals pane took more than half of a 200-column screen")
	}
}

// A goal's title and its progress line both fit on a wide terminal now.
func TestATitleAndItsProgressFitOnAWideScreen(t *testing.T) {
	st := waiting()
	st.Threads[0].Title = "Fix the existing failing unit tests"
	st.Threads[0].Progress = "Wave 3 · 3 tasks merged · Stopped: wave 3 built nothing"
	m := loaded(t, &fakeSource{status: st}).(model)
	m.width, m.height = 200, 40
	column := m.threadsColumn(threadsWidth(200)-2, 30)
	for _, want := range []string{"Fix the existing failing unit tests", "Stopped: wave 3 built nothing"} {
		if !strings.Contains(column, want) {
			t.Errorf("the goals pane cut %q:\n%s", want, column)
		}
	}
}

// An answer is a paragraph, so it is wrapped rather than cut at the card's
// edge. Cutting it lost the end of the sentence, which is the part that says
// what to do next.
func TestTheAnswerIsWrappedNotCut(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	m.reply = []string{
		"You're mid-run at $1 of $18. One goal is working; two need you. Wave 3 built nothing because every task got stuck, and two test-fix tasks are blocked: one unit test fails a length assertion, one browser fix needs a real device.",
	}
	view := m.replyView(80, 20)
	if !strings.Contains(view, "needs a real device") {
		t.Fatalf("the end of the answer was cut off:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("a line is wider than the card: %q", line)
		}
	}
}

// A very long answer is still capped, so it cannot push the prompt off a short
// terminal.
func TestAVeryLongAnswerIsStillCapped(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()}).(model)
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, "This is one line of a very long answer.")
	}
	m.reply = lines
	view := m.replyView(80, 20)
	if got := len(strings.Split(view, "\n")); got > maxReplyLines+4 {
		t.Fatalf("the card grew to %d lines, past its cap", got)
	}
}

// The card is drawn above the prompt, so the answer and the question are both
// on screen at once.
func TestTheAnswerAndTheQuestionAreBothOnScreen(t *testing.T) {
	st := waiting()
	m := loaded(t, &fakeSource{status: st}).(model)
	m.width, m.height = 120, 40
	m.reply = []string{"Two goals need you."}
	view := m.View()
	for _, want := range []string{"◈ Atrui", "Two goals need you.", "Needs you", "retry the stuck task"} {
		if !strings.Contains(view, want) {
			t.Errorf("the screen does not show %q:\n%s", want, view)
		}
	}
}

// Nothing on the screen is wider than the terminal, at any width.
func TestTheScreenFitsEveryWidth(t *testing.T) {
	st := waiting()
	for _, width := range []int{40, 60, 80, 100, 140, 200} {
		m := loaded(t, &fakeSource{status: st}).(model)
		m.width, m.height = width, 40
		m.reply = []string{"You're mid-run at $1 of $18. One goal is working; two need you."}
		for _, line := range strings.Split(m.View(), "\n") {
			if got := len([]rune(stripANSI(line))); got > width {
				t.Errorf("at width %d a line is %d wide: %q", width, got, line)
			}
		}
	}
}

// stripANSI removes the colour codes so a line can be measured.
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

var _ = web.Status{}

// The cards above the prompt never crowd the workspace out. A screen that is
// all cards and no work is not a workspace, so the body keeps most of the
// height at every size.
func TestTheCardsNeverCrowdOutTheWorkspace(t *testing.T) {
	st := waiting()
	for _, height := range []int{24, 30, 42, 60} {
		m := loaded(t, &fakeSource{status: st}).(model)
		m.width, m.height = 120, height
		m.reply = []string{"You're mid-run at $1 of $18. One goal is working; two need you."}
		room := height - lipgloss.Height(m.header()) - lipgloss.Height(m.bottom()) - 1
		if room < height/3 {
			t.Errorf("at height %d the workspace got %d lines of %d", height, room, height)
		}
	}
}

// A question with no way to answer it is worse than no question, so the card
// is dropped rather than drawn without its choices.
func TestTheQuestionIsDroppedRatherThanDrawnUnanswerable(t *testing.T) {
	m := loaded(t, &fakeSource{status: waiting()}).(model)
	m.width, m.height = 120, 24
	m.reply = []string{"A long answer that takes up most of the room above the prompt, so there is nothing left for the question."}
	view := m.needsView(m.width, 2)
	if view != "" {
		t.Fatalf("the card was drawn with no room for its choices:\n%s", view)
	}
}

// The whole screen still fits, and the prompt is still on it, at every size.
func TestThePromptSurvivesEverySize(t *testing.T) {
	st := waiting()
	for _, size := range [][2]int{{40, 24}, {80, 24}, {80, 30}, {120, 40}, {200, 50}} {
		m := loaded(t, &fakeSource{status: st}).(model)
		m.width, m.height = size[0], size[1]
		m.reply = []string{"You're mid-run at $1 of $18. One goal is working; two need you."}
		view := m.View()
		if !strings.Contains(view, composerHint) {
			t.Errorf("at %dx%d the prompt is not on screen:\n%s", size[0], size[1], view)
		}
		if got := len(strings.Split(view, "\n")); got > size[1] {
			t.Errorf("at %dx%d the screen is %d lines tall", size[0], size[1], got)
		}
	}
}
