package main

import (
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/web"
)

// A question is answered, not turned into a goal. Before this, typing "what's
// happening?" started a goal called "what's happening?".
func TestAQuestionIsNotAGoal(t *testing.T) {
	for _, line := range []string{
		"what's happening?",
		"what is happening",
		"why did that fail?",
		"how much have I spent",
		"status",
		"is anything running",
		"did the tests pass",
		"where is it up to",
	} {
		if intent, _ := classifyLine(line); intent != intentQuestion {
			t.Errorf("%q was read as %v, want a question", line, intent)
		}
	}
}

// A steering command changes what the workers are doing; it does not start a
// goal either.
func TestASteeringCommandIsNotAGoal(t *testing.T) {
	cases := map[string]steerVerb{
		"pause":              steerPause,
		"stop":               steerPause,
		"hold on":            steerPause,
		"resume":             steerResume,
		"continue":           steerResume,
		"go on":              steerResume,
		"go ahead":           steerResume,
		"skip":               steerSkip,
		"skip that task":     steerSkip,
		"retry":              steerRetry,
		"retry the last one": steerRetry,
	}
	for line, want := range cases {
		intent, verb := classifyLine(line)
		if intent != intentSteer || verb != want {
			t.Errorf("%q was read as %v/%v, want a steer of %v", line, intent, verb, want)
		}
	}
}

// A request to build something is still a goal, including one that happens to
// start with a word that also steers.
func TestARequestToBuildIsStillAGoal(t *testing.T) {
	for _, line := range []string{
		"add a login page",
		"stop the spinner from flickering when the queue is empty",
		"skip the onboarding screen for returning users",
		"retry logic for the uploader",
		"make the dashboard load faster",
		"cancel the subscription feature",
	} {
		if intent, _ := classifyLine(line); intent != intentAction {
			t.Errorf("%q was read as %v, want an action", line, intent)
		}
	}
}

// The answer says what is running, what is waiting for a person, and what it
// cost, in plain words.
func TestTheAnswerSaysWhatIsHappening(t *testing.T) {
	got := statusSummary(chatSample(), "")

	for _, want := range []string{
		"1 goal running",
		"1 goal waiting for you",
		"Add sign-in",
		"Speed up search",
		"$1.50 of $6.00",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the answer does not mention %q:\n%s", want, got)
		}
	}
}

// "Why did that fail?" leads with the exact reason, not the whole picture.
func TestWhyLeadsWithTheExactReason(t *testing.T) {
	st := chatSample()
	line, ok := newestProblem(st, "")
	if !ok {
		t.Fatal("no problem was found in the sample")
	}
	got := whyAnswer(line)

	if !strings.Contains(got, "Hit a snag") {
		t.Errorf("the answer does not say what happened:\n%s", got)
	}
	if !strings.Contains(got, "undefined: Check") {
		t.Errorf("the answer hides the exact error:\n%s", got)
	}
	if !strings.Contains(got, "retry") || !strings.Contains(got, "skip") {
		t.Errorf("the answer does not say what to do next:\n%s", got)
	}
}

// A question about a project is answered about that project, not about every
// project at once.
func TestAQuestionIsAnsweredAboutTheProjectAsked(t *testing.T) {
	st := chatSample()
	st.Projects = []web.ProjectView{{Name: "shop"}, {Name: "blog"}}
	st.Threads = append(st.Threads, web.ThreadView{ID: "g3", Title: "Write about Go", Project: "blog", State: "working"})

	got := statusSummary(st, "blog")
	if !strings.Contains(got, "Write about Go") {
		t.Errorf("the answer leaves out the project's own goal:\n%s", got)
	}
	if strings.Contains(got, "Add sign-in") {
		t.Errorf("the answer talks about another project's goal:\n%s", got)
	}
}

// Nothing running is a real answer, not an empty one.
func TestAnIdleWorkspaceStillGetsAnAnswer(t *testing.T) {
	got := statusSummary(web.Status{}, "")
	if !strings.Contains(got, "Nothing is running") {
		t.Errorf("an idle workspace got %q", got)
	}
}

// chatSample is a workspace with one goal building, one waiting for a person,
// and one thing that went wrong.
func chatSample() web.Status {
	now := time.Now()
	return web.Status{
		Threads: []web.ThreadView{
			{ID: "g1", Title: "Add sign-in", Project: "shop", State: "working", Progress: "Wave 2 · 3 of 6 tasks merged"},
			{ID: "g2", Title: "Speed up search", Project: "shop", State: "needs you"},
		},
		Activity: []web.ActivityView{
			{At: now, Kind: "work", Text: "Writing internal/auth"},
			{At: now.Add(-time.Minute), Kind: "problem", Thread: "g2", Text: "Hit a snag on “Check passwords”, trying again", Detail: "exit status 1: login.go:42: undefined: Check"},
		},
		Budget: web.BudgetView{SpentTodayUSD: 1.5, DailyBudgetUSD: 6},
	}
}
