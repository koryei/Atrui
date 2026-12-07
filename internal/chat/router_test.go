package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A model that answers with a fixed text, so the router can be tested without a
// network.
type fakeAsker struct {
	text string
	err  error
	// asked records the prompt, so a test can check what the model was told.
	asked *Prompt
}

func (f fakeAsker) Ask(_ context.Context, p Prompt) (string, error) {
	if f.asked != nil {
		*f.asked = p
	}
	return f.text, f.err
}

// The model's decision is read off the ACTION line, and the rest is what the
// person reads.
func TestTheActionLineIsReadAndTheRestIsTheAnswer(t *testing.T) {
	conv := New(Options{Asker: fakeAsker{text: "ACTION: reply_only\nNothing is running. Two goals finished."}})
	got := conv.Reply(context.Background(), "what's happening?", Snapshot{})

	if got.Intent != IntentReply {
		t.Errorf("intent is %q, want a plain reply", got.Intent)
	}
	if got.Text != "Nothing is running. Two goals finished." {
		t.Errorf("the answer is %q", got.Text)
	}
	if got.Source != SourceModel {
		t.Errorf("source is %q, want the model", got.Source)
	}
}

// A request to build something comes back as a goal, with the model's own
// wording rather than what the person typed.
func TestAStartGoalCarriesTheModelsWording(t *testing.T) {
	conv := New(Options{Asker: fakeAsker{text: "ACTION: start_goal add a Stripe webhook handler in internal/billing\nPlanning that now."}})
	got := conv.Reply(context.Background(), "we need billing", Snapshot{})

	if got.Intent != IntentStartGoal {
		t.Fatalf("intent is %q, want a goal", got.Intent)
	}
	if got.Goal != "add a Stripe webhook handler in internal/billing" {
		t.Errorf("the goal is %q", got.Goal)
	}
	if got.Text != "Planning that now." {
		t.Errorf("the answer is %q", got.Text)
	}
}

// A steering command carries its verb, and the task it names when it names one.
func TestASteerCarriesItsVerbAndTask(t *testing.T) {
	cases := map[string]Steer{
		"ACTION: steer pause\nPaused.":                   SteerPause,
		"ACTION: steer resume\nCarrying on.":             SteerResume,
		"ACTION: steer retry\nTrying it again.":          SteerRetry,
		"ACTION: steer skip\nMoving past it.":            SteerSkip,
		"ACTION: steer cancel_goal\nStopping that goal.": SteerCancelGoal,
	}
	for text, want := range cases {
		got := New(Options{Asker: fakeAsker{text: text}}).Reply(context.Background(), "x", Snapshot{})
		if got.Intent != IntentSteer || got.Steer != want {
			t.Errorf("%q gave %q/%q, want a steer of %q", text, got.Intent, got.Steer, want)
		}
	}

	got := New(Options{Asker: fakeAsker{text: "ACTION: steer skip Check passwords\nSkipping it."}}).
		Reply(context.Background(), "skip the password check", Snapshot{})
	if got.Task != "Check passwords" {
		t.Errorf("the task is %q, want the one the model named", got.Task)
	}
}

// An answer with no ACTION line is talk. This is the safety property: a model
// that forgets the format must never start or stop work.
func TestAnAnswerWithNoActionLineStartsNothing(t *testing.T) {
	conv := New(Options{Asker: fakeAsker{text: "The uploader is on its second try because the fixture is missing."}})
	got := conv.Reply(context.Background(), "why did that fail?", Snapshot{})

	if got.Intent != IntentReply {
		t.Errorf("intent is %q, want a plain reply", got.Intent)
	}
	if got.Goal != "" || got.Steer != "" {
		t.Errorf("a reply with no action line carried a goal %q or a steer %q", got.Goal, got.Steer)
	}
	if !strings.Contains(got.Text, "fixture") {
		t.Errorf("the answer was lost: %q", got.Text)
	}
}

// A verb this package does not know is talk too, for the same reason.
func TestAnUnknownVerbIsTreatedAsTalk(t *testing.T) {
	for _, text := range []string{
		"ACTION: steer stop\nStopping.",
		"ACTION: steer cancel\nCancelling.",
		"ACTION: do_something\nDoing it.",
		"ACTION: start_goal\n",
	} {
		got := New(Options{Asker: fakeAsker{text: text}}).Reply(context.Background(), "x", Snapshot{})
		if got.Intent != IntentReply {
			t.Errorf("%q gave %q, want a plain reply", text, got.Intent)
		}
	}
}

// A model that cannot answer is answered by the rules, so the prompt bar keeps
// working when a key expires or the network is down.
func TestAFailedModelFallsBackToTheRules(t *testing.T) {
	var logged []string
	conv := New(Options{
		Asker: fakeAsker{err: errors.New("401 unauthorized")},
		Logf:  func(format string, args ...any) { logged = append(logged, format) },
	})
	got := conv.Reply(context.Background(), "what's happening?", Snapshot{})

	if got.Source != SourceRules {
		t.Errorf("source is %q, want the rules", got.Source)
	}
	if !strings.Contains(got.Text, "Nothing is running") {
		t.Errorf("the fallback answer is %q", got.Text)
	}
	if len(logged) == 0 {
		t.Error("the failure was not logged, so nobody can find out why the answers got shorter")
	}
}

// An empty answer is a failure, not a blank card.
func TestAnEmptyAnswerFallsBackToTheRules(t *testing.T) {
	got := New(Options{Asker: fakeAsker{text: "   \n\n"}}).Reply(context.Background(), "status", Snapshot{})
	if got.Source != SourceRules {
		t.Errorf("source is %q, want the rules", got.Source)
	}
	if got.Text == "" {
		t.Error("the answer is empty")
	}
}

// With no model at all the rules answer, which is what happens before a
// provider is connected.
func TestNoModelMeansTheRulesAnswer(t *testing.T) {
	got := New(Options{}).Reply(context.Background(), "add a login page", Snapshot{})
	if got.Intent != IntentStartGoal {
		t.Errorf("intent is %q, want a goal", got.Intent)
	}
	if got.Goal != "add a login page" {
		t.Errorf("the goal is %q, want the person's own words", got.Goal)
	}
	if got.Source != SourceRules {
		t.Errorf("source is %q, want the rules", got.Source)
	}
}

// The model is told what is actually happening, so its answer is about this
// workspace rather than a generic one.
func TestTheModelIsToldWhatIsHappening(t *testing.T) {
	var asked Prompt
	conv := New(Options{Asker: fakeAsker{text: "ACTION: reply_only\nFine.", asked: &asked}})
	conv.Reply(context.Background(), "what's happening?", sampleSnapshot())

	for _, want := range []string{
		"Project: shop",
		"$1.50 of $6.00",
		"Add sign-in",
		"Wave 2",
		"Speed up search",
		"undefined: Check",
		"what's happening?",
	} {
		if !strings.Contains(asked.Question, want) {
			t.Errorf("the model was not told %q:\n%s", want, asked.Question)
		}
	}
	if !strings.Contains(asked.Instructions, "ACTION: reply_only") {
		t.Error("the model was not told the shape of its answer")
	}
	if asked.MaxAnswerTokens != answerTokens || asked.MaxCostUSD != answerCostUSD {
		t.Errorf("the answer was not capped: %d tokens, $%.2f", asked.MaxAnswerTokens, asked.MaxCostUSD)
	}
}

// A workspace with many goals is summarised rather than listed, so the question
// stays cheap.
func TestALongGoalListIsSummarised(t *testing.T) {
	snap := Snapshot{}
	for i := 0; i < maxGoalsShown+3; i++ {
		snap.Goals = append(snap.Goals, Goal{Title: "goal", State: "done"})
	}
	got := question("status", snap)
	if !strings.Contains(got, "and 3 goals older") {
		t.Errorf("the extra goals were not summarised:\n%s", got)
	}
}

// sampleSnapshot is a workspace with one goal building, one waiting for a
// person, and one thing that went wrong.
func sampleSnapshot() Snapshot {
	return Snapshot{
		Project: "shop",
		Goals: []Goal{
			{Title: "Add sign-in", State: "working", Progress: "Wave 2 · 3 of 6 tasks merged"},
			{Title: "Speed up search", State: "needs you"},
		},
		Problems: []Problem{{
			Text:   "Hit a snag on “Check passwords”, trying again",
			Detail: "exit status 1: login.go:42: undefined: Check",
			Ago:    "2 minutes ago",
		}},
		SpentTodayUSD:  1.5,
		DailyBudgetUSD: 6,
	}
}
