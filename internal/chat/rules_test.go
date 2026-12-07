package chat

import (
	"context"
	"strings"
	"testing"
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
		if intent, _ := classifyLine(line); intent != IntentReply {
			t.Errorf("%q was read as %v, want a question", line, intent)
		}
	}
}

// A steering command changes what the workers are doing; it does not start a
// goal either.
func TestASteeringCommandIsNotAGoal(t *testing.T) {
	cases := map[string]Steer{
		"pause":              SteerPause,
		"stop":               SteerPause,
		"hold on":            SteerPause,
		"resume":             SteerResume,
		"continue":           SteerResume,
		"go on":              SteerResume,
		"go ahead":           SteerResume,
		"skip":               SteerSkip,
		"skip that task":     SteerSkip,
		"retry":              SteerRetry,
		"retry the last one": SteerRetry,
	}
	for line, want := range cases {
		intent, verb := classifyLine(line)
		if intent != IntentSteer || verb != want {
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
		if intent, _ := classifyLine(line); intent != IntentStartGoal {
			t.Errorf("%q was read as %v, want an action", line, intent)
		}
	}
}

// The answer says what is running, what is waiting for a person, and what it
// cost, in plain words.
func TestTheAnswerSaysWhatIsHappening(t *testing.T) {
	got := statusSummary(sampleSnapshot())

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
	snap := sampleSnapshot()
	p, ok := newestProblem(snap)
	if !ok {
		t.Fatal("no problem was found in the sample")
	}
	got := whyAnswer(p)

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

// Nothing running is a real answer, not an empty one.
func TestAnIdleWorkspaceStillGetsAnAnswer(t *testing.T) {
	got := statusSummary(Snapshot{})
	if !strings.Contains(got, "Nothing is running") {
		t.Errorf("an idle workspace got %q", got)
	}
}

// A goal that could not start because the tests already fail is named in the
// answer, with both ways out, so a person can answer from a phone.
func TestTheAnswerOffersTheTwoWaysOut(t *testing.T) {
	snap := Snapshot{Recovery: &Recovery{
		Goal:     "add billing",
		Message:  "The project's own tests already fail before any change.",
		BuildCmd: "go build ./...",
	}}
	got := statusSummary(snap)

	for _, want := range []string{"add billing", `"1"`, `"2"`, "go build ./..."} {
		if !strings.Contains(got, want) {
			t.Errorf("the answer does not mention %q:\n%s", want, got)
		}
	}
}

// The rules answer a question from the snapshot, so the prompt bar is useful
// with no provider connected at all.
func TestTheRulesAnswerAQuestionOffline(t *testing.T) {
	got := New(Options{}).Reply(context.Background(), "what's happening?", sampleSnapshot())
	if got.Intent != IntentReply {
		t.Errorf("intent is %q, want a plain reply", got.Intent)
	}
	if !strings.Contains(got.Text, "Add sign-in") {
		t.Errorf("the offline answer is %q", got.Text)
	}
	if got.Source != SourceRules {
		t.Errorf("source is %q, want the rules", got.Source)
	}
}

// A steering line answered by the rules still says what it will do, so a caller
// that only shows the text is not left with a blank card.
func TestARuleSteerSaysWhatItWillDo(t *testing.T) {
	got := New(Options{}).Reply(context.Background(), "pause", Snapshot{})
	if got.Intent != IntentSteer || got.Steer != SteerPause {
		t.Fatalf("got %q/%q, want a pause", got.Intent, got.Steer)
	}
	if !strings.Contains(got.Text, "Paused") {
		t.Errorf("the answer is %q", got.Text)
	}
}

// An empty line is answered rather than ignored.
func TestAnEmptyLineIsAnswered(t *testing.T) {
	got := New(Options{}).Reply(context.Background(), "   ", Snapshot{})
	if got.Text == "" {
		t.Error("an empty line got no answer")
	}
}
