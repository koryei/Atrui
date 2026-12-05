package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/pool"
)

const (
	// rescueCapUSD is the most one rescue may spend. A rescue is a single
	// question with no tools, which in practice costs a few cents.
	rescueCapUSD = 0.25
	// rescueMaxTokens keeps the answer short: a diagnosis, one task, one check.
	rescueMaxTokens = 500
	// rescueMark is written into a ticket's note once its rescue has run, so a
	// task is never rescued twice.
	rescueMark = "[rescue asked]"
	// rescueTicketPrefix names the question's ledger entry and the tasks it
	// creates, which are never rescued themselves.
	rescueTicketPrefix = "rescue-"
)

const rescueInstructions = `A coding agent stopped working on a task and will not try again. You cannot run anything; work only from the facts you are given.
Answer in exactly this shape and nothing else:
OBSTACLE: <one sentence, plain words: the real reason it could not be finished>
NEW_TICKET: <title of the smallest part that CAN be built and proven by the project's own tests here, using a local fake instead of any outside service> | <file1,file2>
PERSON_CHECK: <what only a person can check, in one sentence>
Write NEW_TICKET only if such a part really exists, and at most one. Write PERSON_CHECK only if a person must check something. OBSTACLE is always required.`

// rescue asks, once, how a stopped task could still make progress: what the
// real obstacle is, the smallest part that can be built and tested here (which
// becomes a new task), and what only a person can check (which goes on the
// goal's list). It returns the diagnosis in plain words, or "" when no rescue
// was made (it already ran, the question could not be asked, or the task is
// itself a rescue).
//
// It costs a single strong-tier answer, capped at rescueCapUSD.
func (r *ticketRun) rescue(ctx context.Context, failureText string) string {
	o, t := r.o, r.ticket
	if strings.HasPrefix(t.ID, rescueTicketPrefix) || strings.Contains(r.currentNote(), rescueMark) {
		return ""
	}
	answer, queued, err := o.ask(ctx, askSpec{
		ticketID: rescueTicketPrefix + t.ID, thread: t.Thread,
		instructions: rescueInstructions, question: rescueQuestion(t, failureText, r.agentNote),
		defaults: ticketDefaults{Description: t.Description, AcceptanceCmd: t.AcceptanceCmd},
		tier:     pool.TierBrain, maxCostUSD: rescueCapUSD, maxAnswerTokens: rescueMaxTokens, maxTickets: 1,
	})
	if err != nil {
		o.logf("ticket %s: no rescue was made: %v", t.ID, err)
		return ""
	}
	diagnosis := obstacleOf(answer)
	if diagnosis == "" {
		diagnosis = shorten(answer, 300)
	}
	note := rescueMark + " " + diagnosis
	if len(queued) > 0 {
		note += fmt.Sprintf(" Replaced by %s.", strings.Join(queued, ", "))
		o.collab(t.ID, orchestratorName, "You", "Found a smaller task that can be tested here")
	}
	if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, shorten(r.currentNote()+"\n"+note, maxNoteLength)); err != nil {
		o.logf("ticket %s: could not record the rescue: %v", t.ID, err)
	}
	r.learnFix(diagnosis)
	o.logf("ticket %s: rescue asked (%d replacement task(s)): %s", t.ID, len(queued), shorten(diagnosis, 200))
	if len(queued) > 0 {
		return diagnosis + fmt.Sprintf(" A smaller task that can be tested here was queued instead (%s).", strings.Join(queued, ", "))
	}
	return diagnosis
}

// currentNote reads the ticket's note fresh from the board.
func (r *ticketRun) currentNote() string {
	for _, t := range r.o.ticketList() {
		if t.ID == r.ticket.ID {
			return t.Note
		}
	}
	return ""
}

func rescueQuestion(t blackboard.Ticket, failureText, agentNote string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task: %s\nFiles it may change: %s\n", t.Title, strings.Join(t.FileScope, ", "))
	if t.Description != "" {
		fmt.Fprintf(&b, "\nWhat the person asked for:\n%s\n", shorten(t.Description, 1500))
	}
	fmt.Fprintf(&b, "\nWhy it stopped:\n%s\n", shorten(failureText, 1200))
	if words := plainWords(agentNote); words != "" {
		fmt.Fprintf(&b, "\nThe agent's own words:\n%s\n", shorten(words, 600))
	}
	return b.String()
}

// obstacleOf reads the OBSTACLE line of a rescue answer.
func obstacleOf(answer string) string {
	for _, line := range strings.Split(answer, "\n") {
		if text, found := strings.CutPrefix(strings.TrimSpace(line), "OBSTACLE:"); found {
			return strings.TrimSpace(text)
		}
	}
	return ""
}
