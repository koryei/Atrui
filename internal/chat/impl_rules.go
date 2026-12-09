package chat

import (
	"fmt"
	"strings"
)

// The rules are the conversation without a model. They are what answers a line
// before a provider is connected, when the model cannot answer, and in every
// test, so the prompt bar never depends on the network to be useful.
//
// They are deliberately conservative. A word that could plausibly start a goal
// ("cancel the subscription feature") is not treated as a steering command,
// because starting a goal by mistake is cheap to notice and stopping one by
// mistake is not.

// steerWords are the first words that steer the workers rather than ask for
// work.
var steerWords = map[string]Steer{
	"pause":    SteerPause,
	"halt":     SteerPause,
	"hold":     SteerPause,
	"stop":     SteerPause,
	"resume":   SteerResume,
	"unpause":  SteerResume,
	"continue": SteerResume,
	"skip":     SteerSkip,
	"retry":    SteerRetry,
}

// questionWords start a line that asks about the work. They are the words a
// question begins with in English, plus "status", which is how people ask
// without a question mark.
var questionWords = map[string]bool{
	"what": true, "whats": true, "why": true, "how": true, "when": true,
	"where": true, "who": true, "which": true, "whose": true,
	"is": true, "are": true, "was": true, "were": true,
	"do": true, "does": true, "did": true,
	"can": true, "could": true, "should": true, "would": true, "will": true,
	"any": true, "status": true, "progress": true,
}

// steerMaxWords is the longest line still read as a steering command. "skip
// that task" is three words; "stop the spinner from flickering" is a request to
// build something, and the length is what tells them apart.
const steerMaxWords = 4

// rulesReply decides a line without asking a model.
func rulesReply(line string, snap Snapshot) Reply {
	line = strings.TrimSpace(line)
	if line == "" {
		return Reply{
			Text:   "Type what you want built, or ask what is happening.",
			Intent: IntentReply,
			Source: SourceRules,
		}
	}
	intent, steer := classifyLine(line)
	switch intent {
	case IntentSteer:
		return Reply{
			Text:   steerAnswer(steer, snap),
			Intent: IntentSteer,
			Steer:  steer,
			Source: SourceRules,
		}
	case IntentReply:
		return Reply{Text: answerFromSnapshot(line, snap), Intent: IntentReply, Source: SourceRules}
	}
	// A request to build something is left to the caller, which starts the
	// goal with the person's own words.
	return Reply{Intent: IntentStartGoal, Goal: line, Source: SourceRules}
}

// certainReply answers the lines the rules can read without guessing: a short
// steering command, or a question about the work. A request to build something
// is not one of them — the model reformulates it, and on a run-priced provider
// the run that checks it is the run the person meant to pay for.
func certainReply(line string, snap Snapshot) (Reply, bool) {
	intent, steer := classifyLine(line)
	switch intent {
	case IntentSteer:
		return Reply{Text: steerAnswer(steer, snap), Intent: IntentSteer, Steer: steer, Source: SourceRules}, true
	case IntentReply:
		return Reply{Text: answerFromSnapshot(line, snap), Intent: IntentReply, Source: SourceRules}, true
	}
	return Reply{}, false
}

// classifyLine decides what a typed line is asking for, without spending
// anything.
func classifyLine(text string) (Intent, Steer) {
	line := strings.ToLower(strings.TrimSpace(text))
	if line == "" {
		return IntentStartGoal, ""
	}
	words := strings.FieldsFunc(line, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == '.' || r == '!' || r == '?'
	})
	if len(words) == 0 {
		return IntentStartGoal, ""
	}

	if verb, ok := steerWords[words[0]]; ok && len(words) <= steerMaxWords {
		return IntentSteer, verb
	}
	// "go on" and "go ahead" mean carry on; "go add a login page" does not.
	if words[0] == "go" && len(words) <= 3 {
		switch strings.Join(words[1:], " ") {
		case "", "on", "ahead":
			return IntentSteer, SteerResume
		}
	}

	if strings.HasSuffix(strings.TrimSpace(text), "?") || questionWords[words[0]] {
		return IntentReply, ""
	}
	return IntentStartGoal, ""
}

// steerAnswer says what a steering command will do, in the words the caller
// will make true. The caller replaces it with what actually happened.
func steerAnswer(steer Steer, snap Snapshot) string {
	switch steer {
	case SteerPause:
		return "Paused. Tasks already running will finish; nothing new will start until you say resume."
	case SteerResume:
		return "Carrying on."
	case SteerSkip:
		return "Skipping the task in the way."
	case SteerRetry:
		return "Retrying the task in the way."
	case SteerCancelGoal:
		return "Cancelling the goal."
	}
	return "Nothing to do."
}

// answerFromSnapshot answers a question from the live picture, in plain words.
func answerFromSnapshot(line string, snap Snapshot) string {
	if asksWhy(line) {
		if p, ok := newestProblem(snap); ok {
			return whyAnswer(p)
		}
		return "Nothing has gone wrong lately. " + statusSummary(snap)
	}
	return statusSummary(snap)
}

// asksWhy is true for a line that asks about a failure rather than the whole
// picture, so the answer can lead with the exact reason.
func asksWhy(text string) bool {
	lower := strings.ToLower(text)
	for _, word := range []string{"fail", "wrong", "broke", "broken", "stuck", "error", "snag", "problem", "stop"} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// newestProblem is the most recent thing that went wrong, which is what a
// person asking "why did that fail?" means.
func newestProblem(snap Snapshot) (Problem, bool) {
	if len(snap.Problems) == 0 {
		return Problem{}, false
	}
	return snap.Problems[0], true
}

// whyAnswer explains one failure: what happened, when, and what to do next.
func whyAnswer(p Problem) string {
	var b strings.Builder
	b.WriteString(p.Text)
	if p.Ago != "" {
		b.WriteString(" (" + p.Ago + ")")
	}
	if p.Detail != "" {
		b.WriteString("\n" + firstLines(p.Detail, 3))
	}
	b.WriteString("\nReply \"retry\" to try it again, or \"skip\" to move past it.")
	return b.String()
}

// statusSummary is the whole picture in a few lines: what is running, what is
// waiting for a person, what it has cost, and what to do next.
func statusSummary(snap Snapshot) string {
	var b strings.Builder
	running, waiting, finished := 0, 0, 0
	for _, g := range snap.Goals {
		switch g.State {
		case "working", "planning":
			running++
		case "needs you":
			waiting++
		default:
			finished++
		}
	}

	switch {
	case len(snap.Goals) == 0:
		b.WriteString("Nothing is running yet. Type what you want built and I will plan it.")
	case running == 0 && waiting == 0:
		b.WriteString(fmt.Sprintf("Nothing is running. %s finished.", plural(finished, "goal")))
	default:
		b.WriteString(fmt.Sprintf("%s running", plural(running, "goal")))
		if waiting > 0 {
			b.WriteString(fmt.Sprintf(", %s waiting for you", plural(waiting, "goal")))
		}
		b.WriteString(".")
	}

	// One line per goal that is doing something or needs a person, newest
	// first, which is the order the workspace shows them in.
	shown := 0
	for _, g := range snap.Goals {
		if shown == 4 {
			break
		}
		switch g.State {
		case "working", "planning", "needs you":
		default:
			continue
		}
		shown++
		b.WriteString("\n- \"" + g.Title + "\" ")
		switch g.State {
		case "planning":
			b.WriteString("is being planned")
		case "needs you":
			b.WriteString("is waiting for you")
		default:
			b.WriteString("is building")
		}
		if g.Progress != "" {
			b.WriteString(": " + g.Progress)
		} else if g.Total > 0 {
			b.WriteString(fmt.Sprintf(": %d of %s merged", g.Done, plural(g.Total, "task")))
		}
	}

	if snap.DailyBudgetUSD > 0 {
		b.WriteString(fmt.Sprintf("\nToday: $%.2f of $%.2f.", snap.SpentTodayUSD, snap.DailyBudgetUSD))
	} else if snap.SpentTodayUSD > 0 {
		b.WriteString(fmt.Sprintf("\nToday: $%.2f.", snap.SpentTodayUSD))
	}

	if snap.Recovery != nil {
		b.WriteString("\n" + recoverySentence(*snap.Recovery))
	}
	if waiting > 0 {
		b.WriteString("\nAsk \"why did that fail?\" for the exact reason, or reply \"retry\" or \"skip\".")
	}
	return b.String()
}

// recoverySentence says, in one line, that a goal is waiting for a choice and
// what the choices are.
func recoverySentence(r Recovery) string {
	sentence := "The goal \"" + r.Goal + "\" could not start because the project's tests already fail. " +
		"Reply \"1\" to fix the tests first"
	if r.BuildCmd != "" {
		sentence += ", or \"2\" to use the build check (" + r.BuildCmd + ") for this goal."
	} else {
		sentence += "."
	}
	return sentence
}

// plural says a count with its noun, in the form a person would write.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// firstLines keeps the first n lines of text, so a long error does not fill the
// screen when a person only asked what went wrong.
func firstLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.Join(lines, "\n")
}
