package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// diffSource is a Source that can also show the change a commit made.
type diffSource struct {
	fakeSource
	changes map[string]string
	err     error
}

func (d *diffSource) Diff(_ context.Context, commit string) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	return d.changes[commit], nil
}

// sampleDiff is one small change: two lines replaced by three.
const sampleDiff = `diff --git a/internal/auth/login.go b/internal/auth/login.go
index 1111111..2222222 100644
--- a/internal/auth/login.go
+++ b/internal/auth/login.go
@@ -1,4 +1,6 @@
 package auth
-func Check(password string) bool {
-	return false
+// Check compares the password with the stored hash.
+func Check(password string) bool {
+	return hash(password) == stored
 }
`

// timelineSample is a status whose feed has a step that cost money, a step
// that made a commit, and a step that needs a person.
func timelineSample() web.Status {
	st := sample()
	now := time.Now()
	st.Activity = []web.ActivityView{
		{At: now, Kind: "work", Text: "Writing internal/auth", CostUSD: 0.14},
		{At: now.Add(-time.Minute), Kind: "done", Text: "Tests passed • Committed “Add sign-in”", Commit: "a1b2c3d"},
		{At: now.Add(-2 * time.Minute), Kind: "problem", Text: "Hit a snag on “Check passwords”, trying again", Detail: "exit status 1: login.go:42: undefined: Check"},
	}
	return st
}

// plain is text with its colour codes taken out.
func plain(s string) string {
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

// Each step is a card hung off a vertical accent bar, with the time and what
// it cost pushed to the right edge.
func TestTheTimelineDrawsEachStepAsACardWithAnAccentBar(t *testing.T) {
	m := loaded(t, &fakeSource{status: timelineSample()})
	view := m.View()
	for _, want := range []string{"│", "Writing internal/auth", "Tests passed • Committed", "$0.14"} {
		if !strings.Contains(view, want) {
			t.Errorf("the timeline lacks %q:\n%s", want, view)
		}
	}
	if !strings.Contains(view, time.Now().Format("15:04")) {
		t.Errorf("the time of a step is missing:\n%s", view)
	}
}

// The newest step carries the spinner while anything is working, and the
// spinner stops when nothing is.
func TestTheNewestStepCarriesTheSpinnerWhileWorkIsHappening(t *testing.T) {
	m := loaded(t, &fakeSource{status: timelineSample()})
	if !strings.Contains(m.View(), spinnerFrames[0]) {
		t.Errorf("no spinner on the newest step:\n%s", m.View())
	}
	st := timelineSample()
	for i := range st.Threads {
		st.Threads[i].State = "done"
	}
	st.Swarm.Agents = nil
	m = loaded(t, &fakeSource{status: st})
	for _, frame := range spinnerFrames {
		if strings.Contains(m.View(), frame) {
			t.Errorf("the spinner is still turning with nothing to do:\n%s", m.View())
		}
	}
}

// ctrl+d unfolds the raw text behind a step and the change it made.
func TestCtrlDUnfoldsTheRawTextAndTheChange(t *testing.T) {
	src := &diffSource{fakeSource: fakeSource{status: timelineSample()}, changes: map[string]string{"a1b2c3d": sampleDiff}}
	m := loaded(t, src)
	if strings.Contains(m.View(), "undefined: Check") {
		t.Fatalf("raw text shown by default:\n%s", m.View())
	}
	m, cmd := key(m, "ctrl+d")
	m = runCmd(t, m, cmd)
	view := m.View()
	for _, want := range []string{"undefined: Check", "a1b2c3d", "hash(password) == stored", "1 file changed"} {
		if !strings.Contains(view, want) {
			t.Errorf("ctrl+d did not unfold %q:\n%s", want, view)
		}
	}
	// And ctrl+d folds it away again.
	m, _ = key(m, "ctrl+d")
	if strings.Contains(m.View(), "undefined: Check") {
		t.Error("ctrl+d did not fold the details away")
	}
}

// A source that cannot show changes still shows the plain sentence.
func TestAStepWithoutAChangeStillReads(t *testing.T) {
	m := loaded(t, &fakeSource{status: timelineSample()})
	m, _ = key(m, "ctrl+d")
	view := m.View()
	if !strings.Contains(view, "undefined: Check") {
		t.Errorf("the raw text is missing:\n%s", view)
	}
	if strings.Contains(view, "a1b2c3d") {
		t.Errorf("a change was drawn without a source that can show one:\n%s", view)
	}
}

// The footer bar carries the measured round trip and what today has cost.
func TestTheFooterBarShowsTheMeasuredLatencyAndTheCost(t *testing.T) {
	m := loaded(t, &fakeSource{status: timelineSample()})
	m, _ = m.Update(snapshotMsg{status: timelineSample(), took: 300 * time.Microsecond})
	view := m.View()
	for _, want := range []string{"0.3ms IPC", "$1.50 of $6.00 today"} {
		if !strings.Contains(view, want) {
			t.Errorf("the footer bar lacks %q:\n%s", want, view)
		}
	}
}

// The workspace is two panes with 1px rounded borders, side by side on a wide
// terminal.
func TestTheWorkspaceSplitsIntoTwoBorderedPanes(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	view := m.View()
	if !strings.Contains(view, "╭") || !strings.Contains(view, "╰") {
		t.Fatalf("no rounded borders:\n%s", view)
	}
	if !sameRow(view, "Goals", "What is happening") {
		t.Errorf("the two panes are not side by side:\n%s", view)
	}
}

// Below ninety columns the two panes stack into one column.
func TestTheWorkspaceStacksIntoOneColumnBelowNinetyColumns(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 34})
	view := m.View()
	if sameRow(view, "Goals", "What is happening") {
		t.Errorf("the panes are still side by side at 80 columns:\n%s", view)
	}
	if !strings.Contains(view, "Goals") || !strings.Contains(view, "What is happening") {
		t.Errorf("a pane is missing:\n%s", view)
	}
}

// The amber border follows the keys: the goals while nothing is typed, the
// composer while something is, and the timeline while the details are open.
func TestTheAmberBorderFollowsTheKeys(t *testing.T) {
	m := loaded(t, &fakeSource{status: sample()})
	if got := state(m).focus(); got != focusGoals {
		t.Errorf("focus = %v, want the goals", got)
	}
	m = typeText(m, "x")
	if got := state(m).focus(); got != focusComposer {
		t.Errorf("focus = %v, want the composer", got)
	}
	m, _ = key(m, "esc")
	m, _ = key(m, "ctrl+d")
	if got := state(m).focus(); got != focusFeed {
		t.Errorf("focus = %v, want the timeline", got)
	}
}

// sameRow says whether two pieces of text share a line of the view.
func sameRow(view, a, b string) bool {
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, a) && strings.Contains(line, b) {
			return true
		}
	}
	return false
}

func TestParseDiffKeepsHeadersHunksAndChanges(t *testing.T) {
	lines := parseDiff(sampleDiff)
	if got := diffFiles(lines); got != 1 {
		t.Fatalf("files = %d, want 1", got)
	}
	var added, removed, hunks int
	for _, l := range lines {
		switch l.kind {
		case '+':
			added++
		case '-':
			removed++
		case '@':
			hunks++
		}
	}
	if added != 3 || removed != 2 || hunks != 1 {
		t.Errorf("added %d, removed %d, hunks %d", added, removed, hunks)
	}
}

// A changed line keeps its text exactly and carries the + or - that says what
// happened to it.
func TestAChangedLineKeepsItsTextAndItsMarker(t *testing.T) {
	added := diffLineText(diffLine{kind: '+', text: "func Check(password string) bool {"}, 60)
	if got, want := plain(added), "+func Check(password string) bool {"; got != want {
		t.Errorf("added line = %q, want %q", got, want)
	}
	removed := diffLineText(diffLine{kind: '-', text: "    return false"}, 60)
	if got, want := plain(removed), "-    return false"; got != want {
		t.Errorf("removed line = %q, want %q", got, want)
	}
}

// The highlighter colours a line without changing a single character of it.
func TestHighlightCodeKeepsEveryCharacter(t *testing.T) {
	for _, code := range []string{
		`func Check(password string) bool { // the gate`,
		`return hash(password) == stored`,
		`# a python comment`,
		`const name = "atrui"`,
		`if x >= 10 { y := 3.5 }`,
	} {
		if got := plain(highlightCode(code, emeraldStyle)); got != code {
			t.Errorf("highlightCode(%q) = %q", code, got)
		}
	}
}

// The terminal uses the Obsidian Forge tokens, not a palette of its own.
func TestTheTerminalUsesTheObsidianForgeTokens(t *testing.T) {
	for _, c := range []struct {
		name string
		got  lipgloss.TerminalColor
		dark string
	}{
		{"amber", amberStyle.GetForeground(), "#F59E0B"},
		{"emerald", emeraldStyle.GetForeground(), "#10B981"},
		{"cyan", cyanStyle.GetForeground(), "#38BDF8"},
		{"crimson", crimsonStyle.GetForeground(), "#EF4444"},
		{"hairline", hairline, "#222228"},
		{"panel", panel, "#111114"},
	} {
		adaptive, ok := c.got.(lipgloss.AdaptiveColor)
		if !ok {
			t.Errorf("%s is not an adaptive colour", c.name)
			continue
		}
		if adaptive.Dark != c.dark {
			t.Errorf("%s = %s, want %s", c.name, adaptive.Dark, c.dark)
		}
	}
}
