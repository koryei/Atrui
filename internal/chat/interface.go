// Package chat is the orchestrator's side of the prompt bar.
//
// A person types one line. It may be a greeting, a question about the work, an
// instruction to stop or retry something, or a request to build a feature. The
// prompt bar used to guess which of those it was by reading the words, and a
// guess made from keywords is wrong often enough to be annoying: "why is the
// build slow?" was answered as a status report, and "stop the spinner from
// flickering" was read as a request to stop the workers.
//
// So the decision is now made by a small, cheap model that is told what is
// actually happening in the workspace. It answers in plain English and puts its
// decision on one line, which this package reads. The rules are still here as a
// fallback: with no provider connected, or when the model cannot answer, the
// same three decisions are made by reading the words, so the prompt bar works
// offline and the tests never touch the network.
//
// The package owns the conversation and nothing else. It does not start goals,
// stop workers or spend money beyond the one question it asks; the caller
// carries out whatever the reply asks for.
package chat

import "context"

// Intent is what a typed line asks the orchestrator to do.
type Intent string

const (
	// IntentReply means the person is talking: a greeting, a question, a
	// status check, a thought about the design. The answer is the whole
	// result, and nothing starts or stops.
	IntentReply Intent = "reply_only"
	// IntentSteer means the person wants to change work that is already
	// running. Steer says which change.
	IntentSteer Intent = "steer"
	// IntentStartGoal means the person asked for something to be built, fixed
	// or shipped. Goal carries it, written as one concrete sentence.
	IntentStartGoal Intent = "start_goal"
)

// Steer is the change a steering line asks for.
type Steer string

const (
	// SteerPause stops new work starting. Tasks already running finish.
	SteerPause Steer = "pause"
	// SteerResume puts paused work back on the queue.
	SteerResume Steer = "resume"
	// SteerRetry gives a stuck task a fresh set of attempts.
	SteerRetry Steer = "retry"
	// SteerSkip takes a task off the queue for good, so the goal can move on.
	SteerSkip Steer = "skip"
	// SteerCancelGoal stops a whole goal: its unfinished tasks come off the
	// queue and it is marked cancelled. Work already committed stays.
	SteerCancelGoal Steer = "cancel_goal"
)

// Source says how a reply was decided, so a person can tell a considered answer
// from the offline one.
type Source string

const (
	// SourceModel means the cheap model read the line and the workspace.
	SourceModel Source = "model"
	// SourceRules means the words were read without asking a model, because
	// no provider is connected or the model could not answer.
	SourceRules Source = "rules"
)

// Reply is the orchestrator's answer to one typed line.
type Reply struct {
	// Text is what to show the person, in plain English. It is never empty.
	Text string
	// Intent is what the line asked for.
	Intent Intent
	// Steer is set when Intent is IntentSteer.
	Steer Steer
	// Goal is the concrete goal to start when Intent is IntentStartGoal. It is
	// empty when the line was not reformulated, and the caller then uses what
	// the person typed.
	Goal string
	// Task names the task a retry or a skip is about, when the person named
	// one. Empty means "the one in the way".
	Task string
	// Source says whether a model decided this or the rules did.
	Source Source
}

// Snapshot is the live picture of the work, as the orchestrator sees it when it
// answers. It is built from the daemon's own status, so an answer is about what
// is really happening rather than what a model remembers.
//
// It is deliberately small: only what a person would want to know, because
// every line of it is paid for on each question.
type Snapshot struct {
	// Project is the project the line was typed in, empty for all of them.
	Project string
	// Projects are the other projects this daemon works on.
	Projects []Project
	// Goals are the goals of Project, newest first.
	Goals []Goal
	// Problems are the most recent things that went wrong, newest first.
	Problems []Problem
	// SpentTodayUSD is money paid today and DailyBudgetUSD the day's limit. A
	// zero budget means there is no daily limit.
	SpentTodayUSD  float64
	DailyBudgetUSD float64
	// Recovery is set when a goal could not start because the project's own
	// tests already fail, so the answer can offer the two ways out.
	Recovery *Recovery
}

// Project is one project this daemon works on.
type Project struct {
	Name string
	// Doing is one line saying what the project is working on, empty when it
	// is idle.
	Doing string
}

// Goal is one goal and where it stands.
type Goal struct {
	Title string
	// State is "planning", "working", "needs you" or "done".
	State string
	// Progress is one line saying where the goal stands, when there is one.
	Progress string
	// Done and Total count the goal's tasks.
	Done, Total int
}

// Problem is one thing that went wrong, in the words the feed uses.
type Problem struct {
	// Text is the plain sentence the feed shows.
	Text string
	// Detail is the raw error behind it, when there is one.
	Detail string
	// Ago is how long before now it happened, in words ("2 minutes ago").
	Ago string
}

// Recovery is a goal that could not start because the project's tests already
// fail, and the two ways out of it.
type Recovery struct {
	// Goal is the goal that did not start.
	Goal string
	// Message is the one plain sentence the feed already shows.
	Message string
	// BuildCmd is the quicker check that can stand in for the failing tests.
	// It is empty when Atrui could not work one out.
	BuildCmd string
}

// Prompt is one question to a model.
type Prompt struct {
	// Instructions are the standing orders: who the model is and what shape
	// its answer must take.
	Instructions string
	// Question is the live picture plus what the person typed.
	Question string
	// MaxAnswerTokens caps the answer. Zero keeps the caller's default.
	MaxAnswerTokens int
	// MaxCostUSD caps what the answer may cost, for providers that bill per
	// run. Zero keeps the caller's default.
	MaxCostUSD float64
}

// Asker puts one question to a model and returns its answer as text. It is the
// conversation's only model call, so a test can answer without a network.
type Asker interface {
	Ask(ctx context.Context, p Prompt) (string, error)
}

// Conversation answers what a person types in the prompt bar.
type Conversation interface {
	// Reply decides what a line asks for and answers it. It never fails: a
	// line the model could not answer is answered by the rules instead, so a
	// person always gets something back.
	Reply(ctx context.Context, line string, snap Snapshot) Reply
}

// Options configures a Conversation.
type Options struct {
	// Asker is the model to ask. Nil means the rules answer every line, which
	// is what happens before a provider is connected and in tests.
	Asker Asker
	// Logf receives a line when the model could not answer, so a person can
	// find out why the answers got shorter. Nil discards them.
	Logf func(format string, args ...any)
	// RulesFirst, when set, answers a line with the rules whenever they can
	// read it with certainty — a short steering command or a question about
	// the work — and asks the model only for a line they would have to guess.
	// It exists for providers where one question means starting a paid run
	// (AgentRun holds a dollar against the day's budget and answers in
	// minutes): "what's happening?" and "retry" deserve a free, instant
	// answer, while "maybe tidy the auth flow" still needs the model's
	// judgment.
	RulesFirst bool
}
