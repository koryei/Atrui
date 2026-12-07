package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/web"
)

// noisyFeed is the feed from a real run: six money-only lines in a row, with
// the two lines that say what actually went wrong buried among them.
func noisyFeed() []web.ActivityView {
	now := time.Now()
	return []web.ActivityView{
		{At: now, Kind: "work", Text: "$0.06 spent on “Fix the reported unit test failures”", CostUSD: 0.06, CostOnly: true},
		{At: now.Add(-1 * time.Minute), Kind: "work", Text: "$0.04 spent on “Fix the browser test failures”", CostUSD: 0.04, CostOnly: true},
		{At: now.Add(-2 * time.Minute), Kind: "work", Text: "$0.06 spent on “Fix the reported unit test failures”", CostUSD: 0.06, CostOnly: true},
		{At: now.Add(-3 * time.Minute), Kind: "problem", Text: "Stopped: wave 3 built nothing; every task of it got stuck"},
		{At: now.Add(-4 * time.Minute), Kind: "problem", Text: "“Fix the reported unit test failures” needs your help"},
		{At: now.Add(-5 * time.Minute), Kind: "work", Text: "$0.04 spent on “Fix the browser test failures”", CostUSD: 0.04, CostOnly: true},
		{At: now.Add(-6 * time.Minute), Kind: "work", Text: "$0.10 spent on “Fix the browser test failures”", CostUSD: 0.10, CostOnly: true},
		{At: now.Add(-7 * time.Minute), Kind: "work", Text: "$0.11 spent on “Fix the reported unit test failures”", CostUSD: 0.11, CostOnly: true},
	}
}

// Six lines that only report money become one line that reports the total, so
// the two lines that say what went wrong are no longer pushed off the bottom.
func TestARunOfCostLinesBecomesOneRow(t *testing.T) {
	got := collapseCosts(noisyFeed())
	if len(got) != 4 {
		t.Fatalf("collapsed to %d rows, want 4:\n%v", len(got), texts(got))
	}
	if got[0].Text != "$0.16 spent on 3 runs" {
		t.Errorf("the first run of costs = %q, want the three of them added up", got[0].Text)
	}
	if got[1].Text != "Stopped: wave 3 built nothing; every task of it got stuck" {
		t.Errorf("the line that says what went wrong was lost: %q", got[1].Text)
	}
	if got[3].Text != "$0.25 spent on 3 runs" {
		t.Errorf("the second run of costs = %q", got[3].Text)
	}
}

// A single cost line is information, not noise, so it is left exactly as it
// was rather than turned into a summary of one.
func TestOneCostLineIsLeftAlone(t *testing.T) {
	one := []web.ActivityView{
		{Kind: "work", Text: "$0.14 spent on “Check passwords”", CostUSD: 0.14, CostOnly: true},
	}
	got := collapseCosts(one)
	if len(got) != 1 || got[0].Text != "$0.14 spent on “Check passwords”" {
		t.Fatalf("a single cost line was rewritten: %v", texts(got))
	}
}

// The total is the sum of what was actually spent, so the feed never claims a
// figure the runs did not add up to.
func TestTheCollapsedRowAddsUp(t *testing.T) {
	got := collapseCosts(noisyFeed())
	total := 0.0
	for _, a := range got {
		total += a.CostUSD
	}
	if diff := total - 0.41; diff > 0.001 || diff < -0.001 {
		t.Fatalf("the rows add up to $%.2f, want $0.41", total)
	}
}

// The whole point: on a short pane the lines that matter are on screen.
func TestTheLinesThatMatterSurviveAShortPane(t *testing.T) {
	st := sample()
	st.Activity = noisyFeed()
	m := loaded(t, &fakeSource{status: st}).(model)
	feed := m.feedColumn(80, 8)
	if !strings.Contains(feed, "Stopped: wave 3 built nothing") {
		t.Errorf("the line saying what went wrong is not on screen:\n%s", feed)
	}
	if strings.Count(feed, "spent on") > 2 {
		t.Errorf("the feed is still mostly cost lines:\n%s", feed)
	}
}

func texts(list []web.ActivityView) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Text
	}
	return out
}
