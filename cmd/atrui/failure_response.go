package main

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
)

// failureMemory remembers, per ticket, what its last failed attempt looked
// like, so a second identical failure is recognised and not retried again.
// It is only a cache: after a restart the ticket's note says the same thing.
type failureMemory struct {
	mu   sync.Mutex
	last map[string]string
}

func (m *failureMemory) previous(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last[id]
}

func (m *failureMemory) remember(id, signature string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last == nil {
		m.last = map[string]string{}
	}
	m.last[id] = signature
}

func (m *failureMemory) forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.last, id)
}

// previousSignature is what the ticket's last failed attempt looked like: from
// memory, or else from the ticket's note when the program has restarted since.
func (o *orchestrator) previousSignature(t blackboard.Ticket, attempts int) string {
	if sig := o.failures.previous(t.ID); sig != "" {
		return sig
	}
	if attempts > 1 {
		return blackboard.SignatureOfNote(t.Note)
	}
	return ""
}

// stopRetrying blocks a ticket right now, without spending another attempt,
// because trying again cannot change the outcome. A person is told why and can
// reply "retry" if they disagree.
// ctx is the attempt's own context, cancelled on shutdown: the rescue costs
// money, so it must not outlive the daemon the way cleanup may.
func (r *ticketRun) stopRetrying(ctx context.Context, kind blackboard.FailureKind, text string) {
	o, t := r.o, r.ticket
	text = shorten(text, maxNoteLength)
	r.outcome = outcomeBlocked
	o.publish(bus.EventTicketFailed, t.ID, firstLine(text), map[string]any{"attempt": o.attemptsOf(t.ID), "kind": string(kind), "stopped": true})
	o.collab(t.ID, orchestratorName, "You", stopMessage(kind))
	o.logf("ticket %s: stopped without more tries (%s): %s", t.ID, kind, firstLine(text))
	if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, "blocked: "+text); err != nil {
		o.logf("ticket %s: could not block it: %v", t.ID, err)
	}
	if !o.cfg.NoBreakers {
		if (kind == blackboard.FailureImpossible || kind == blackboard.FailureTestRepeat) && ctx.Err() == nil {
			// One question, once, about how the task could still make progress.
			if found := r.rescue(ctx, text); found != "" {
				text = shorten(text+"\n\nWhat Atrui found: "+found, maxNoteLength)
			}
		}
		o.alertBlocked(t, fmt.Sprintf("%q is blocked.\n\n%s", t.Title, text))
	}
}

func stopMessage(kind blackboard.FailureKind) string {
	switch kind {
	case blackboard.FailureImpossible:
		return "Stopped: the agent says this cannot be done here"
	case blackboard.FailureTestRepeat:
		return "Stopped: the same failure came back, so another try would not help"
	}
	return "Stopped without more tries"
}

// explainStop writes, in plain words, why a ticket will not be tried again.
func explainStop(kind blackboard.FailureKind, failure error, agentWords string) string {
	switch kind {
	case blackboard.FailureImpossible:
		return fmt.Sprintf("The agent wrote no files and said it cannot do this task here: %q. Trying again would only repeat that and cost money, so no more tries were spent. Reply \"retry\" to try anyway, or send a smaller goal (for example one that can be tested without a real outside service).",
			shorten(plainWords(agentWords), 400))
	case blackboard.FailureTestRepeat:
		return fmt.Sprintf("The same check failed in two tries in a row (%s), so a third try without a new idea would fail the same way. No more tries were spent. Reply \"retry\" to try again, or rewrite the task.",
			shorten(firstLine(failure.Error()), 300))
	}
	return failure.Error()
}

// plainWords keeps what the agent itself said: the run's bookkeeping prefix
// ("AgentRun finished the ticket: 0 file(s) written.") and the charge note
// at the end are removed.
func plainWords(agentNote string) string {
	words := agentNote
	if i := strings.Index(words, "[charge not settled"); i >= 0 {
		words = words[:i]
	}
	words = strings.TrimSpace(words)
	if after, ok := strings.CutPrefix(words, "AgentRun finished the ticket:"); ok {
		words = strings.TrimSpace(after)
	}
	words = strings.TrimSpace(strings.TrimPrefix(words, "0 file(s) written."))
	return words
}
