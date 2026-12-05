package tui

import (
	"strings"
	"testing"
)

// A goal that is built in waves says which wave it is in and what it is doing,
// under its title, so a person can leave it running for hours and still see
// where it is.
func TestTheSelectedGoalShowsItsWaveProgress(t *testing.T) {
	st := sample()
	st.Threads[0].Wave = 3
	st.Threads[0].Progress = "Wave 3 · 18 tasks merged · Auditing remaining gaps…"
	m := loaded(t, &fakeSource{status: st})

	view := m.View()

	if !strings.Contains(view, "Wave 3 · 18 tasks merged") {
		t.Errorf("the wave progress is not shown:\n%s", view)
	}
}
