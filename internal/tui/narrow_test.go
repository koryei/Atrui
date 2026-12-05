package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// A terminal can be much smaller than the screens were drawn for. Whatever its
// size, every view must fit inside it: no line wider than the terminal (which
// would wrap and push the prompt off the bottom) and no screen taller than it.
func TestEveryViewFitsEvenAVerySmallTerminal(t *testing.T) {
	views := map[string]string{"workspace": "1", "providers": "2", "projects": "3", "swarm": "4"}
	for _, withGoals := range []bool{false, true} {
		for _, w := range []int{24, 30, 40, 50, 60, 80, 120} {
			for _, h := range []int{8, 10, 14, 18, 24, 36} {
				for name, digit := range views {
					st := sample()
					if !withGoals {
						st.Threads = nil
					}
					var m tea.Model = loaded(t, &fileSource{fakeSource: fakeSource{status: st}, files: projectFiles()})
					m, _ = m.Update(tea.WindowSizeMsg{Width: w, Height: h})
					m, _ = key(m, digit)
					for _, menu := range []bool{false, true} {
						if menu {
							m, _ = key(m, "/")
						}
						view := m.View()
						if got := lipgloss.Height(view); got > h {
							t.Errorf("%s (goals=%v, menu=%v) at %dx%d is %d lines tall", name, withGoals, menu, w, h, got)
						}
						for _, line := range strings.Split(view, "\n") {
							if lw := lipgloss.Width(line); lw > w {
								t.Errorf("%s (goals=%v, menu=%v) at %dx%d has a %d-column line: %q", name, withGoals, menu, w, h, lw, line)
								break
							}
						}
					}
				}
			}
		}
	}
}
