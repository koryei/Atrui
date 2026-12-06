package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/web"
)

// chat.go is the orchestrator's side of the prompt bar.
//
// The bar used to do one thing: send whatever was typed to the planner as a new
// goal. That made every question expensive and wrong — typing "what's
// happening?" started a goal called "what's happening?", and typing "pause"
// started a goal called "pause". A person talking to a colleague expects an
// answer, not a new project.
//
// So a typed line is now one of three things, decided before anything is spent:
//
//	an action    something to build; it starts a goal, as before
//	a question   what is happening, why something failed, what it cost; it is
//	             answered from the live status, and nothing is started
//	a steer      pause, resume, skip, retry; it changes what the workers are
//	             doing, and nothing is started
//
// The decision is made by reading the words, not by asking a model, because an
// answer that takes ten seconds and costs a cent is not a conversation.

// chatIntent is what a typed line is asking for.
type chatIntent int

const (
	// intentAction is a request to build something.
	intentAction chatIntent = iota
	// intentQuestion asks about the work rather than asking for more of it.
	intentQuestion
	// intentSteer changes what the workers are doing right now.
	intentSteer
)

// steerVerb is the change a steering line asks for.
type steerVerb int

const (
	steerNone steerVerb = iota
	steerPause
	steerResume
	steerSkip
	steerRetry
)

// steerWords are the first words that steer the workers rather than ask for
// work. The list is deliberately short: a word that could plausibly start a
// goal ("cancel the subscription feature") is left out, because starting a goal
// by mistake is cheap to notice and stopping one by mistake is not.
var steerWords = map[string]steerVerb{
	"pause":    steerPause,
	"halt":     steerPause,
	"hold":     steerPause,
	"stop":     steerPause,
	"resume":   steerResume,
	"unpause":  steerResume,
	"continue": steerResume,
	"skip":     steerSkip,
	"retry":    steerRetry,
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

// classifyLine decides what a typed line is asking for, without spending
// anything. It is the one place that decides whether a line becomes a goal.
func classifyLine(text string) (chatIntent, steerVerb) {
	line := strings.ToLower(strings.TrimSpace(text))
	if line == "" {
		return intentAction, steerNone
	}
	words := strings.FieldsFunc(line, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == '.' || r == '!' || r == '?'
	})
	if len(words) == 0 {
		return intentAction, steerNone
	}

	if verb, ok := steerWords[words[0]]; ok && len(words) <= steerMaxWords {
		return intentSteer, verb
	}
	// "go on" and "go ahead" mean carry on; "go add a login page" does not.
	if words[0] == "go" && len(words) <= 3 {
		switch strings.Join(words[1:], " ") {
		case "", "on", "ahead":
			return intentSteer, steerResume
		}
	}

	if strings.HasSuffix(strings.TrimSpace(text), "?") || questionWords[words[0]] {
		return intentQuestion, steerNone
	}
	return intentAction, steerNone
}

// converse answers a typed line. It reports whether the line was handled as
// conversation: when it was, no goal was started and the answer is what to
// show. When it was not, the caller starts a goal as usual.
func (sw *fleet) converse(ctx context.Context, project, text string) (answer string, handled bool, err error) {
	// A goal that could not start because the tests already fail is waiting for
	// a choice, and the two choices are the most useful thing a person can say
	// next. This is checked first so "fix the tests" is never read as a request
	// to build something called "fix the tests".
	if choice, ok := recoveryChoice(text); ok {
		if offer := sw.recoveries.newest(); offer != nil {
			answer, err := sw.recoverCommand(ctx, offer.Goal+" "+choice)
			return answer, true, err
		}
	}
	intent, verb := classifyLine(text)
	switch intent {
	case intentQuestion:
		answer, err := sw.answerQuestion(ctx, project, text)
		return answer, true, err
	case intentSteer:
		answer, err := sw.steer(ctx, project, verb, text)
		return answer, true, err
	}
	return "", false, nil
}

// recoveryChoice reads a line as one of the two ways out of a goal that could
// not start. It is deliberately narrow: "fix the footer" is a request to build
// something, and only a line that names the tests or the build check counts.
func recoveryChoice(text string) (string, bool) {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(words) == 0 {
		return "", false
	}
	// The two choices are numbered in the screen and in the chat, so "1" and
	// "2" are the shortest way to answer from a phone.
	switch words[0] {
	case "1":
		return recoveryFix, true
	case "2":
		return recoveryGate, true
	}
	namesTests := func(from int) bool {
		for _, w := range words[from:] {
			switch strings.Trim(w, ".,!?") {
			case "test", "tests", "suite", "baseline", "them", "first":
				return true
			}
		}
		return false
	}
	namesBuild := func(from int) bool {
		for _, w := range words[from:] {
			switch strings.Trim(w, ".,!?") {
			case "build", "check", "gate", "typecheck", "compile":
				return true
			}
		}
		return false
	}
	switch words[0] {
	case "fix", "repair":
		if namesTests(1) {
			return recoveryFix, true
		}
	case "use", "switch", "just", "go":
		if namesBuild(1) {
			return recoveryGate, true
		}
	case "typecheck":
		// A type check is the build check by another name, and nobody asks for
		// one as a goal.
		return recoveryGate, true
	case "build":
		// "build check" and "build gate" are the choice; "build a login page"
		// is a request to build something, and the length tells them apart.
		if len(words) <= 3 && namesBuild(1) {
			return recoveryGate, true
		}
	}
	return "", false
}

// answerQuestion says what is happening, in plain words, from the live status.
// Nothing is spent: the answer is read from what the daemon already knows.
func (sw *fleet) answerQuestion(ctx context.Context, project, text string) (string, error) {
	st, err := sw.Status(ctx)
	if err != nil {
		return "", err
	}
	if asksWhy(text) {
		if line, ok := newestProblem(st, project); ok {
			return whyAnswer(line), nil
		}
		return "Nothing has gone wrong lately. " + statusSummary(st, project), nil
	}
	return statusSummary(st, project), nil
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

// newestProblem is the most recent line that went wrong, which is what a person
// asking "why did that fail?" means.
func newestProblem(st web.Status, project string) (web.ActivityView, bool) {
	// A feed line names the goal it belongs to, not the project, so the goals
	// of the project being asked about are collected first.
	mine := map[string]bool{}
	for _, t := range threadsOf(st, project) {
		mine[t.ID] = true
	}
	for _, line := range st.Activity {
		if line.Kind != "problem" {
			continue
		}
		if project != "" && line.Thread != "" && !mine[line.Thread] {
			continue
		}
		return line, true
	}
	return web.ActivityView{}, false
}

// threadsOf is the goals of one project, or every goal when project is empty.
func threadsOf(st web.Status, project string) []web.ThreadView {
	if project == "" || len(st.Projects) < 2 {
		return st.Threads
	}
	var out []web.ThreadView
	for _, t := range st.Threads {
		if t.Project == project {
			out = append(out, t)
		}
	}
	return out
}

// whyAnswer explains one failure: what happened, when, and what to do next.
func whyAnswer(line web.ActivityView) string {
	var b strings.Builder
	b.WriteString(line.Text)
	if !line.At.IsZero() {
		b.WriteString(" (" + ago(line.At) + ")")
	}
	if line.Detail != "" {
		b.WriteString("\n" + firstLines(line.Detail, 3))
	}
	b.WriteString("\nReply \"retry\" to try it again, or \"skip\" to move past it.")
	return b.String()
}

// statusSummary is the whole picture in a few lines: what is running, what is
// waiting for a person, what it has cost, and what to do next.
func statusSummary(st web.Status, project string) string {
	var b strings.Builder
	threads := threadsOf(st, project)
	running, waiting, finished := 0, 0, 0
	for _, t := range threads {
		switch t.State {
		case "working", "planning":
			running++
		case "needs you":
			waiting++
		default:
			finished++
		}
	}

	switch {
	case len(threads) == 0:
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
	for _, t := range threads {
		if shown == 4 {
			break
		}
		switch t.State {
		case "working", "planning", "needs you":
		default:
			continue
		}
		shown++
		b.WriteString("\n- \"" + t.Title + "\" ")
		switch t.State {
		case "planning":
			b.WriteString("is being planned")
		case "needs you":
			b.WriteString("is waiting for you")
		default:
			b.WriteString("is building")
		}
		if t.Progress != "" {
			b.WriteString(": " + t.Progress)
		} else if done, total := taskCounts(t); total > 0 {
			b.WriteString(fmt.Sprintf(": %d of %s merged", done, plural(total, "task")))
		}
	}

	if st.Budget.DailyBudgetUSD > 0 {
		b.WriteString(fmt.Sprintf("\nToday: $%.2f of $%.2f.", st.Budget.SpentTodayUSD, st.Budget.DailyBudgetUSD))
	} else if st.Budget.SpentTodayUSD > 0 {
		b.WriteString(fmt.Sprintf("\nToday: $%.2f.", st.Budget.SpentTodayUSD))
	}

	if waiting > 0 {
		b.WriteString("\nAsk \"why did that fail?\" for the exact reason, or reply \"retry\" or \"skip\".")
	}
	return b.String()
}

// taskCounts is how many of a goal's tasks are merged, and how many there are.
func taskCounts(t web.ThreadView) (done, total int) {
	for _, task := range t.Tasks {
		if task.State == "done" {
			done++
		}
	}
	return done, len(t.Tasks)
}

// steer carries out a steering command on the active project's goals.
func (sw *fleet) steer(ctx context.Context, project string, verb steerVerb, text string) (string, error) {
	run, err := sw.projectFor(project)
	if err != nil {
		return "", err
	}
	switch verb {
	case steerPause:
		if run.orch.pause.pause("paused by a person") {
			return "Already paused. Reply \"resume\" when you want the workers to carry on.", nil
		}
		run.orch.publish(eventGoalWaiting, "", "Paused by a person. Nothing new will start until you reply \"resume\".", nil)
		return "Paused. Tasks already running will finish; nothing new will start until you reply \"resume\".", nil
	case steerResume:
		resumed := run.orch.pause.resume()
		released := run.orch.hold.release()
		requeued := 0
		for _, t := range run.orch.ticketList() {
			if t.Thread != "" {
				requeued += run.orch.resumeGoal(t.Thread)
			}
		}
		switch {
		case resumed || released || requeued > 0:
			return fmt.Sprintf("Carrying on. %s back on the queue.", plural(requeued, "task")), nil
		}
		return "Nothing was paused, so there is nothing to resume.", nil
	case steerSkip:
		return sw.skipTask(run, text)
	case steerRetry:
		return sw.retryTask(run, text)
	}
	return "", nil
}

// skipTask takes the task a person pointed at off the queue for good, so the
// goal can move past it. The task is marked blocked with a note saying a person
// skipped it, which is what stops it being retried and lets the goal settle.
func (sw *fleet) skipTask(run *projectRun, text string) (string, error) {
	ticket, ok := pickTask(run.orch.ticketList(), text)
	if !ok {
		return "There is no task to skip right now.", nil
	}
	if err := run.orch.board.MarkStatus(ticket.ID, "blocked", "skipped by a person"); err != nil {
		return "", err
	}
	run.orch.publish(eventGoalChecklist, "", "Skipped \""+ticket.Title+"\" at your request.", map[string]any{"thread": ticket.Thread})
	return "Skipped \"" + ticket.Title + "\". The goal carries on without it.", nil
}

// retryTask puts the task a person pointed at back on the queue with a fresh
// set of attempts, and forgets the failure that stopped it.
func (sw *fleet) retryTask(run *projectRun, text string) (string, error) {
	ticket, ok := pickTask(run.orch.ticketList(), text)
	if !ok {
		return "There is no task to retry right now.", nil
	}
	run.orch.failures.forget(ticket.ID)
	if err := run.orch.board.Requeue(ticket.ID, "retried by a person", true); err != nil {
		return "", err
	}
	run.orch.publish(eventGoalChecklist, "", "Retrying \""+ticket.Title+"\" at your request.", map[string]any{"thread": ticket.Thread})
	return "Retrying \"" + ticket.Title + "\".", nil
}

// pickTask finds the task a steering line is about: the one whose title the
// line quotes, or failing that the one that is stuck, or the one being worked
// on. A person who types "skip" without naming a task means the one in their
// way, not a random one.
func pickTask(tickets []blackboard.Ticket, text string) (blackboard.Ticket, bool) {
	lower := strings.ToLower(text)
	for _, t := range tickets {
		if title := strings.ToLower(t.Title); title != "" && strings.Contains(lower, title) {
			return t, true
		}
	}
	for _, want := range []string{"blocked", "in_progress"} {
		for _, t := range tickets {
			if string(t.Status) == want {
				return t, true
			}
		}
	}
	return blackboard.Ticket{}, false
}

// ago says how long before now a moment was, in the words a person would use.
func ago(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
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
