package chat

import (
	"context"
	"strings"
)

// The router is the conversation with a model behind it. It asks one cheap
// question per typed line, reads the decision off the answer, and falls back to
// the rules whenever the model cannot be reached or its answer cannot be read.
//
// The fallback is not a nicety. A prompt bar that stops working when a key
// expires, or that answers "something went wrong" to "what's happening?", is
// worse than one that reads the words. So every failure path ends in an answer.

// answerTokens caps the model's answer. A conversational reply is a few
// sentences; anything longer is the model writing an essay nobody asked for.
const answerTokens = 400

// answerCostUSD caps what one answer may cost on a provider that bills per run.
// A chat line is worth a fraction of a cent, not a task's worth of money.
const answerCostUSD = 0.05

// router answers a line with a model, falling back to the rules.
type router struct {
	asker      Asker
	logf       func(format string, args ...any)
	rulesFirst bool
}

// New builds the conversation. It is cheap: nothing is asked until a line is
// typed.
func New(opts Options) Conversation {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return router{asker: opts.Asker, logf: logf, rulesFirst: opts.RulesFirst}
}

// Reply asks the model what the line means and answers it. Any failure is
// answered by the rules instead, so this never returns nothing.
func (r router) Reply(ctx context.Context, line string, snap Snapshot) Reply {
	line = strings.TrimSpace(line)
	if line == "" {
		return rulesReply(line, snap)
	}
	if r.asker == nil {
		return rulesReply(line, snap)
	}
	// On a provider that charges a whole run per question, the lines the
	// rules can read with certainty never reach the model: a status question
	// is answered from the live snapshot for free instead of for a dollar.
	if r.rulesFirst {
		if reply, ok := certainReply(line, snap); ok {
			return reply
		}
	}
	text, err := r.asker.Ask(ctx, Prompt{
		Instructions:    instructions,
		Question:        question(line, snap),
		MaxAnswerTokens: answerTokens,
		MaxCostUSD:      answerCostUSD,
	})
	if err != nil {
		r.logf("the orchestrator could not answer, so the words were read instead: %v", err)
		return rulesReply(line, snap)
	}
	reply, ok := parseAnswer(text)
	if !ok {
		r.logf("the orchestrator's answer could not be read, so the words were read instead: %q", shorten(text, 200))
		return rulesReply(line, snap)
	}
	reply.Source = SourceModel
	return reply
}

// parseAnswer reads the model's answer. The first line that starts with
// "ACTION:" says what to do; every other line is what the person reads.
//
// An answer with no ACTION line is a plain reply, and so is an ACTION line
// naming something this package does not know. That default is the point:
// talking to the orchestrator must never start or stop work by accident, so
// only an answer that says so in the expected shape is acted on.
func parseAnswer(text string) (Reply, bool) {
	if strings.TrimSpace(text) == "" {
		return Reply{}, false
	}
	lines := strings.Split(text, "\n")
	reply := Reply{Intent: IntentReply}
	actionAt := -1
	for i, line := range lines {
		value, ok := cutAction(strings.TrimSpace(line))
		if !ok {
			continue
		}
		actionAt = i
		reply = actionReply(value)
		break
	}

	var body []string
	for i, line := range lines {
		if i == actionAt {
			continue
		}
		if line = strings.TrimRight(line, " \t"); line != "" {
			body = append(body, line)
		}
	}
	reply.Text = strings.TrimSpace(strings.Join(body, "\n"))
	if reply.Text == "" {
		reply.Text = defaultText(reply)
	}
	return reply, true
}

// cutAction returns what follows an "ACTION:" marker, keeping the value's own
// case because a goal's words are not shouted.
func cutAction(line string) (string, bool) {
	const marker = "action:"
	if len(line) < len(marker) || !strings.EqualFold(line[:len(marker)], marker) {
		return "", false
	}
	return strings.TrimSpace(line[len(marker):]), true
}

// actionReply turns the value of an ACTION line into a decision. Anything
// unrecognised is a plain reply, which starts and stops nothing.
func actionReply(value string) Reply {
	verb, rest, _ := strings.Cut(value, " ")
	verb = strings.ToLower(strings.TrimSpace(verb))
	rest = strings.TrimSpace(rest)
	switch verb {
	case "start_goal", "start":
		if rest == "" {
			return Reply{Intent: IntentReply}
		}
		return Reply{Intent: IntentStartGoal, Goal: rest}
	case "steer":
		name, task, _ := strings.Cut(rest, " ")
		steer, ok := steerByName(strings.ToLower(strings.TrimSpace(name)))
		if !ok {
			return Reply{Intent: IntentReply}
		}
		return Reply{Intent: IntentSteer, Steer: steer, Task: strings.TrimSpace(task)}
	}
	return Reply{Intent: IntentReply}
}

// steerByName reads a steering verb. Only the verbs the instructions name are
// accepted, plus spellings that cannot mean anything else. A loose reading is
// dangerous here: "stop" could mean pause the workers or cancel the goal, and
// guessing wrong throws away work, so an unclear verb is treated as talk.
func steerByName(name string) (Steer, bool) {
	switch name {
	case "pause":
		return SteerPause, true
	case "resume", "unpause", "continue", "carry_on":
		return SteerResume, true
	case "retry", "try_again":
		return SteerRetry, true
	case "skip":
		return SteerSkip, true
	case "cancel_goal":
		return SteerCancelGoal, true
	}
	return "", false
}

// defaultText is what to show when the model gave a decision but no words.
func defaultText(r Reply) string {
	switch r.Intent {
	case IntentStartGoal:
		return "Planning that now."
	case IntentSteer:
		return steerAnswer(r.Steer, Snapshot{})
	}
	return "I did not catch that. Ask what is happening, or say what you want built."
}

// shorten cuts text to max runes, so a log line stays one line.
func shorten(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > max {
		return string(r[:max]) + "…"
	}
	return text
}
