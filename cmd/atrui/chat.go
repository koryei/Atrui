package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/chat"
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
//	a steer      pause, resume, skip, retry, cancel; it changes what the
//	             workers are doing, and nothing is started
//
// The decision is made by internal/chat, which asks a cheap model with the live
// workspace in front of it and falls back to reading the words when no provider
// is connected. This file is the doing: it builds the picture the model reads
// and carries out whatever the reply asks for.

// chatOutcome is what the orchestrator decided to do with a typed line.
type chatOutcome struct {
	// Answer is what to show the person.
	Answer string
	// Goal is the goal to start, when the line asked for work. It is the
	// model's own wording when it reformulated the request, and empty when the
	// caller should use what the person typed.
	Goal string
	// Handled is true when the line was answered or steered, so no goal starts.
	Handled bool
}

// converse answers a typed line. When the line is a request to build something
// it comes back with Handled false and the goal to start, so the caller starts
// it exactly as it would have before.
func (sw *fleet) converse(ctx context.Context, project, text string) (chatOutcome, error) {
	// A goal that could not start because the tests already fail is waiting for
	// a choice, and the two choices are the most useful thing a person can say
	// next. This is checked before the model so "fix the tests" is never read
	// as a request to build something called "fix the tests": the choice is
	// narrow, high-stakes and already known, so a model adds nothing but risk.
	if choice, ok := recoveryChoice(text); ok {
		if offer := sw.recoveries.newest(); offer != nil {
			answer, err := sw.recoverCommand(ctx, offer.Goal+" "+choice)
			return chatOutcome{Answer: answer, Handled: true}, err
		}
	}

	run, err := sw.projectFor(project)
	if err != nil {
		return chatOutcome{}, err
	}
	conv := chat.New(chat.Options{
		Asker:      chatAsker{orch: run.orch},
		Logf:       run.orch.logf,
		RulesFirst: agentRunOnlyChat(run.orch.pool.ListAccounts()),
	})
	reply := conv.Reply(ctx, text, sw.chatSnapshot(ctx, project, run.orch.logf))

	switch reply.Intent {
	case chat.IntentStartGoal:
		return chatOutcome{Goal: reply.Goal}, nil
	case chat.IntentSteer:
		answer, err := sw.steer(ctx, project, reply.Steer, reply.Task, text)
		return chatOutcome{Answer: answer, Handled: true}, err
	}
	return chatOutcome{Answer: reply.Text, Handled: true}, nil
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

// steer carries out a steering command on the active project's goals.
//
// task is the task the person named, when they named one; text is the whole
// line, which is also searched for a task's title.
func (sw *fleet) steer(ctx context.Context, project string, verb chat.Steer, task, text string) (string, error) {
	run, err := sw.projectFor(project)
	if err != nil {
		return "", err
	}
	switch verb {
	case chat.SteerPause:
		if run.orch.pause.pause("paused by a person") {
			return "Already paused. Reply \"resume\" when you want the workers to carry on.", nil
		}
		run.orch.publish(eventGoalWaiting, "", "Paused by a person. Nothing new will start until you reply \"resume\".", nil)
		return "Paused. Tasks already running will finish; nothing new will start until you reply \"resume\".", nil
	case chat.SteerResume:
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
	case chat.SteerSkip:
		return sw.skipTask(run, task, text)
	case chat.SteerRetry:
		return sw.retryTask(run, task, text)
	case chat.SteerCancelGoal:
		return sw.cancelGoal(run, task, text)
	}
	return "", nil
}

// skipTask takes the task a person pointed at off the queue for good, so the
// goal can move past it. The task is marked blocked with a note saying a person
// skipped it, which is what stops it being retried and lets the goal settle.
func (sw *fleet) skipTask(run *projectRun, task, text string) (string, error) {
	ticket, ok := pickTask(run.orch.ticketList(), task, text)
	if !ok {
		return "There is no task to skip right now.", nil
	}
	if ticket.Status == blackboard.StatusInProgress {
		// A worker is running it: the skip would be overwritten when the
		// worker finishes, and the person would believe it had taken.
		return "That task is running right now. Pause the goal first, then skip it.", nil
	}
	if err := run.orch.board.MarkStatus(ticket.ID, blackboard.StatusBlocked, "skipped by a person"); err != nil {
		return "", err
	}
	run.orch.publish(eventGoalChecklist, "", "Skipped \""+ticket.Title+"\" at your request.", map[string]any{"thread": ticket.Thread})
	return "Skipped \"" + ticket.Title + "\". The goal carries on without it.", nil
}

// retryTask puts the task a person pointed at back on the queue with a fresh
// set of attempts, and forgets the failure that stopped it.
func (sw *fleet) retryTask(run *projectRun, task, text string) (string, error) {
	ticket, ok := pickTask(run.orch.ticketList(), task, text)
	if !ok {
		return "There is no task to retry right now.", nil
	}
	if ticket.Status == blackboard.StatusInProgress {
		// Resetting attempts of the run that is going on would hand it a
		// second set while the first is still running.
		return "That task is running right now. Pause the goal first, then retry it.", nil
	}
	run.orch.failures.forget(ticket.ID)
	if err := run.orch.board.Requeue(ticket.ID, "retried by a person", true); err != nil {
		return "", err
	}
	run.orch.publish(eventGoalChecklist, "", "Retrying \""+ticket.Title+"\" at your request.", map[string]any{"thread": ticket.Thread})
	return "Retrying \"" + ticket.Title + "\".", nil
}

// cancelGoal stops a whole goal: its unfinished tasks come off the queue and
// the goal is marked cancelled, so the wave loop leaves it alone.
//
// It is not a rollback. Work already committed stays committed, because
// throwing away a commit is a separate decision a person makes on purpose.
func (sw *fleet) cancelGoal(run *projectRun, task, text string) (string, error) {
	thread, title, ok := pickGoal(run.orch, task, text)
	if !ok {
		return "There is no goal to cancel right now.", nil
	}
	stopped, err := run.orch.cancelGoal(thread)
	if err != nil {
		return "", err
	}
	answer := "Cancelled \"" + title + "\"."
	if stopped > 0 {
		answer += fmt.Sprintf(" %s came off the queue.", plural(stopped, "task"))
	}
	return answer + " Work already committed stays.", nil
}

// pickGoal finds the goal a steering line is about: the one whose title the
// line quotes, or failing that the one that is running. A person who says
// "cancel that goal" means the one in front of them.
func pickGoal(o *orchestrator, task, text string) (thread, title string, ok bool) {
	wanted := strings.ToLower(strings.TrimSpace(task + " " + text))
	// The goals come from the board, so a goal with no tasks left is not
	// offered: there is nothing to cancel.
	seen := map[string]bool{}
	var running []struct{ thread, title string }
	for _, t := range o.ticketList() {
		if t.Thread == "" || seen[t.Thread] {
			continue
		}
		seen[t.Thread] = true
		running = append(running, struct{ thread, title string }{thread: t.Thread})
	}
	// A goal's own title is what a person quotes, and only the goal log has
	// it: a task's title would almost never match, and the match then fell
	// through to the first goal on the board - the wrong one.
	if goals, err := newGoalLog(o.repo).list(); err == nil {
		titles := map[string]string{}
		for _, g := range goals {
			titles[g.ID] = g.Title
		}
		for i := range running {
			running[i].title = titles[running[i].thread]
		}
	}
	for _, g := range running {
		if g.title != "" && strings.Contains(wanted, strings.ToLower(g.title)) {
			return g.thread, g.title, true
		}
	}
	if len(running) > 0 {
		return running[0].thread, running[0].title, true
	}
	return "", "", false
}

// pickTask finds the task a steering line is about: the one the model named,
// then the one whose title the line quotes, then the one that is stuck, then
// the one being worked on. A person who types "skip" without naming a task
// means the one in their way, not a random one.
func pickTask(tickets []blackboard.Ticket, task, text string) (blackboard.Ticket, bool) {
	if named := strings.ToLower(strings.TrimSpace(task)); named != "" {
		for _, t := range tickets {
			// An exact id is the least ambiguous way to name a task, and it is
			// what a button on the screen sends.
			if strings.EqualFold(t.ID, named) {
				return t, true
			}
			if title := strings.ToLower(t.Title); title != "" && (title == named || strings.Contains(title, named) || strings.Contains(named, title)) {
				return t, true
			}
		}
	}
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
