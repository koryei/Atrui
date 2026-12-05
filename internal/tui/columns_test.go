package tui

import (
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/web"
)

// column finds where a word starts on a line, counting characters.
func column(line, word string) int {
	i := strings.Index(line, word)
	if i < 0 {
		return -1
	}
	return len([]rune(line[:i]))
}

func TestProviderMoneyLinesUpWhateverTheNamesAndAmounts(t *testing.T) {
	st := sample()
	st.Providers = []web.ProviderView{
		{Name: "AgentRun Cloud", Detail: "10 keys", State: "busy", SpentTodayUSD: 1.5, DailyCapUSD: 60},
		{Name: "Mistral", Detail: "1 key", State: "ready", SpentTodayUSD: 12.25, DailyCapUSD: 6},
	}
	m := loaded(t, &fakeSource{status: st})
	m, _ = key(m, "2")

	var rows []string
	for _, line := range strings.Split(m.View(), "\n") {
		if strings.Contains(line, " of $") && (strings.Contains(line, "AgentRun") || strings.Contains(line, "Mistral")) {
			rows = append(rows, line)
		}
	}

	if len(rows) != 2 {
		t.Fatalf("found %d money rows in:\n%s", len(rows), m.View())
	}
	if a, b := column(rows[0], " of $"), column(rows[1], " of $"); a != b || a < 0 {
		t.Errorf("the money columns start at %d and %d:\n%s\n%s", a, b, rows[0], rows[1])
	}
	if a, b := len([]rune(strings.TrimRight(rows[0], " "))), len([]rune(strings.TrimRight(rows[1], " "))); a != b {
		t.Errorf("the rows end at %d and %d, so the amounts are not right-aligned:\n%s\n%s", a, b, rows[0], rows[1])
	}
}

func TestProjectCountsLineUp(t *testing.T) {
	st := sample()
	st.Projects = []web.ProjectView{
		{Name: "shop", Todo: 1, InProgress: 2, Done: 5},
		{Name: "engine", Todo: 120, InProgress: 12, Done: 1500},
	}
	m := loaded(t, &fakeSource{status: st})
	m, _ = key(m, "3")

	var rows []string
	for _, line := range strings.Split(m.View(), "\n") {
		if strings.Contains(line, " waiting ·") {
			rows = append(rows, line)
		}
	}

	if len(rows) != 2 {
		t.Fatalf("found %d count rows in:\n%s", len(rows), m.View())
	}
	for _, word := range []string{"waiting", "working", "done"} {
		if a, b := column(rows[0], word), column(rows[1], word); a != b || a < 0 {
			t.Errorf("%q starts at %d and %d:\n%s\n%s", word, a, b, rows[0], rows[1])
		}
	}
}

func TestEmptyProviderAndAgentListsSayWhatToDoNext(t *testing.T) {
	st := sample()
	st.Providers, st.ActiveRoutes = nil, nil
	m := loaded(t, &fakeSource{status: st})
	m, _ = key(m, "2")

	view := m.View()

	for _, want := range []string{"Nothing connected yet. Press +", "No agents are running. Send a goal"} {
		if !strings.Contains(view, want) {
			t.Errorf("the view lacks %q:\n%s", want, view)
		}
	}
}
