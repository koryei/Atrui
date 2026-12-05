package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/lessons"
)

// lessonStore is the project's memory of past trouble, or nil for an
// orchestrator with no project folder (some tests), so nothing is ever written
// into the wrong place.
func (o *orchestrator) lessonStore() lessons.Store {
	if o.repo == "" {
		return nil
	}
	return lessons.Open(o.repo)
}

// lessonsFor writes out the lessons that fit the work described in text, ready
// to add to an agent's instructions. It is empty when nothing fits.
func (o *orchestrator) lessonsFor(text string) string {
	store := o.lessonStore()
	if store == nil {
		return ""
	}
	picked, err := store.Relevant(text, lessons.MaxSectionBytes)
	if err != nil {
		o.logf("could not read the project's lessons: %v", err)
		return ""
	}
	return lessons.Section(picked)
}

// taskPrompt is what a worker is told to do: the task itself, then whatever the
// project has already learned about similar tasks.
func (r *ticketRun) taskPrompt() string {
	t := r.ticket
	prompt := buildPrompt(t)
	about := t.Title + " " + strings.Join(t.FileScope, " ") + " " + shorten(t.Description, 400)
	if section := r.o.lessonsFor(about); section != "" {
		prompt += "\n" + section
	}
	return prompt
}

// longToken matches the long unbroken strings that keys and tokens are made of.
var longToken = regexp.MustCompile(`[A-Za-z0-9_\-]{32,}`)

// lessonText turns a failure into one plain sentence for the project's memory.
// Long token-like strings are hidden first, so a key printed in a test's
// output is never stored.
func lessonText(t blackboard.Ticket, failure blackboard.Failure, reason error, agentWords string) string {
	var what string
	switch failure.Kind {
	case blackboard.FailureImpossible:
		what = fmt.Sprintf("A task like %q could not be done here; the agent said: %s", t.Title, plainWords(agentWords))
	case blackboard.FailureEnvironment:
		what = fmt.Sprintf("The project's tests could not run on this computer: %s", firstLine(reason.Error()))
	default:
		what = fmt.Sprintf("A task like %q failed: %s", t.Title, firstLine(reason.Error()))
	}
	return shorten(longToken.ReplaceAllString(what, "[hidden]"), 300)
}

// lessonSignature is what makes two failures the same lesson. A failure with no
// signature of its own (a computer problem) is told apart by its first line.
func lessonSignature(failure blackboard.Failure, reason error) string {
	if failure.Signature != "" {
		return failure.Signature
	}
	return string(failure.Kind) + ": " + blackboard.SignatureOfNote(reason.Error())
}

// learn writes a failure into the project's memory. Failures that come and go
// by themselves (a network blip) teach nothing and are not kept.
func (r *ticketRun) learn(failure blackboard.Failure, reason error) {
	o, t := r.o, r.ticket
	store := o.lessonStore()
	if store == nil || failure.Kind == blackboard.FailureTransient {
		return
	}
	r.lessonSig = lessonSignature(failure, reason)
	err := store.Record(lessons.Lesson{
		Kind: string(failure.Kind), Signature: r.lessonSig, Task: t.Title,
		What: lessonText(t, failure, reason, r.agentNote), CostUSD: o.ticketSpend(t.ID),
	})
	if err != nil {
		o.logf("ticket %s: could not save a lesson: %v", t.ID, err)
	}
}

// learnFix writes down what helped with the failure this run last met.
func (r *ticketRun) learnFix(fix string) {
	store := r.o.lessonStore()
	if store == nil || r.lessonSig == "" {
		return
	}
	if err := store.Resolve(r.lessonSig, shorten(longToken.ReplaceAllString(fix, "[hidden]"), 300)); err != nil {
		r.o.logf("ticket %s: could not save what helped: %v", r.ticket.ID, err)
	}
}

// learnFromRecovery notes that a task which had failed went on to merge, which
// shows the failure could be overcome by showing the agent what went wrong.
func (o *orchestrator) learnFromRecovery(ticketID string, attempts int) {
	store := o.lessonStore()
	sig := o.failures.previous(ticketID)
	if store == nil || sig == "" || attempts < 2 {
		return
	}
	fix := fmt.Sprintf("It passed on try %d, after the agent was shown the failure and corrected it.", attempts)
	if err := store.Resolve(sig, fix); err != nil {
		o.logf("ticket %s: could not save what helped: %v", ticketID, err)
	}
}
