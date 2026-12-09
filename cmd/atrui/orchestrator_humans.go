package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
)

// replyTracker remembers which alert belongs to which blocked ticket, so a
// human's answer can be applied to the right one. It lives in memory only: after
// a restart, a blocked ticket stays blocked until someone edits TASKS.jsonl.
type replyTracker struct {
	mu              sync.Mutex
	pending         map[string]string // alert ID -> ticket ID
	milestoneAtDone int               // how many done tickets the last milestone alert covered
}

func (t *replyTracker) add(alertID, ticketID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending == nil {
		t.pending = map[string]string{}
	}
	t.pending[alertID] = ticketID
}

func (t *replyTracker) snapshot() map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]string, len(t.pending))
	for k, v := range t.pending {
		out[k] = v
	}
	return out
}

func (t *replyTracker) remove(alertID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.pending, alertID)
}

// alertTimeout bounds how long sending one alert may take.
const alertTimeout = 30 * time.Second

// askHumanAboutFailure tells a person that a ticket failed too often. Failing to
// send the alert is logged, never fatal: the ticket stays blocked on the board.
func (o *orchestrator) askHumanAboutFailure(t blackboard.Ticket, attempts int, lastError string) {
	o.alertBlocked(t, fmt.Sprintf("%q failed %d times in a row and is now blocked.\n\nLast error:\n%s", t.Title, attempts, shorten(lastError, 1200)))
}

// alertBlocked sends the alert for a blocked ticket and remembers it, so a
// reply containing "retry" puts the ticket back on the queue.
func (o *orchestrator) alertBlocked(t blackboard.Ticket, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
	defer cancel()

	// A failed run's error text is written by a provider, a shell or a proxy,
	// and any of them can quote a token back at us. This message is about to be
	// posted in a chat channel and kept there, so values that look like secrets
	// are hidden first — the same shapes that are hidden from an agent.
	message = harness.ScrubSecrets(message)

	alertID, err := o.notifier.AlertHuman(ctx, notify.Alert{Kind: notify.KindTicketFailed, TicketID: t.ID, Message: message})
	if err != nil {
		o.logf("ticket %s: could not alert a human: %v", t.ID, err)
		return
	}
	o.replies.add(alertID, t.ID)
}

// checkMilestone alerts once when every ticket on the board is done.
func (o *orchestrator) checkMilestone() {
	tickets, err := o.board.ListTickets()
	if err != nil || len(tickets) == 0 {
		return
	}
	for _, t := range tickets {
		if t.Status != blackboard.StatusDone {
			return
		}
	}
	if o.goalsOpen() {
		return // a goal that is still being audited may add a wave
	}

	o.replies.mu.Lock()
	already := o.replies.milestoneAtDone >= len(tickets)
	o.replies.milestoneAtDone = len(tickets)
	o.replies.mu.Unlock()
	if already {
		return
	}

	o.publish(bus.EventMilestoneShipped, "", fmt.Sprintf("all %d tickets are done", len(tickets)), nil)

	ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
	defer cancel()
	_, err = o.notifier.AlertHuman(ctx, notify.Alert{
		Kind:    notify.KindMilestone,
		Message: fmt.Sprintf("All %d tickets are done and merged into main.", len(tickets)),
	})
	if err != nil {
		o.logf("could not send the milestone alert: %v", err)
	}
}

// watchReplies checks for human answers until ctx ends. A reply containing the
// word "retry" puts the blocked ticket back on the queue with a fresh set of
// attempts; any other reply leaves it blocked.
func (o *orchestrator) watchReplies(ctx context.Context) {
	for {
		sleep(ctx, o.cfg.ReplyPollInterval)
		if ctx.Err() != nil {
			return
		}
		for alertID, ticketID := range o.replies.snapshot() {
			reply, err := o.notifier.PollReply(ctx, alertID)
			if err != nil {
				if ctx.Err() == nil {
					o.logf("could not check for a reply to %s: %v", alertID, err)
				}
				continue
			}
			if reply != nil {
				o.applyReply(ctx, ticketID, *reply)
				o.replies.remove(alertID)
			}
		}
	}
}

func (o *orchestrator) applyReply(ctx context.Context, ticketID string, reply notify.Reply) {
	if strings.Contains(strings.ToLower(reply.Text), "resume") {
		if o.resumePausedGoal(ticketID) {
			return
		}
		if o.hold.release() {
			o.logf("a human asked to resume; the project's workers are free to start tasks again")
			return
		}
	}
	if !strings.Contains(strings.ToLower(reply.Text), "retry") {
		// Not a retry, so it may be a question or a steering command. The
		// answer goes back to the same channel, which is what makes the chat
		// two-way: a person can ask "what's happening?" from a phone and get
		// the same plain answer the terminal gives.
		if o.answerInChat(ctx, reply.Text) {
			return
		}
		o.logf("ticket %s: a human replied %q; leaving it blocked", ticketID, shorten(reply.Text, 80))
		return
	}
	o.failures.forget(ticketID) // a person asked for a fresh start
	note := "unblocked by a human: " + shorten(reply.Text, 200)
	if err := o.board.Requeue(ticketID, note, true); err != nil {
		o.logf("ticket %s: could not unblock it: %v", ticketID, err)
		return
	}
	o.logf("ticket %s: a human asked for a retry; back on the queue", ticketID)
}

// answerInChat puts a typed line to the orchestrator and posts the answer back
// to the channel it came from. It reports whether the line was conversation at
// all: a line that is a request to build something is left alone, because a
// chat reply is not the place to start a goal by accident.
func (o *orchestrator) answerInChat(ctx context.Context, text string) bool {
	if o.chat == nil {
		return false
	}
	answer, handled, err := o.chat(ctx, text)
	if !handled {
		return false
	}
	if err != nil {
		answer = "I could not answer that: " + err.Error()
	}
	if _, err := o.notifier.AlertHuman(ctx, notify.Alert{Kind: notify.KindMilestone, Message: answer}); err != nil {
		o.logf("could not post the answer back to the channel: %v", err)
	}
	return true
}

// resumePausedGoal handles the reply "resume" to an alert about a paused goal.
// It returns false when the ticket's goal is not paused, so the reply can be
// treated as an ordinary one.
func (o *orchestrator) resumePausedGoal(ticketID string) bool {
	for _, t := range o.ticketList() {
		if t.ID != ticketID {
			continue
		}
		if t.Thread == "" {
			return false
		}
		n := o.resumeGoal(t.Thread)
		if n == 0 {
			return false
		}
		o.logf("goal %s: a human asked to resume; %d task(s) back on the queue", t.Thread, n)
		return true
	}
	return false
}

// holdProject stops the project's workers from starting new tasks and tells a
// person. Replying "resume" to the alert lets them carry on.
func (o *orchestrator) holdProject(trigger blackboard.Ticket, cause string) {
	o.logf("project held: %s failed twice in a row, so no new task will start until a person replies", cause)
	o.publish(eventProjectHeld, "", cause, map[string]any{"cause": cause})
	o.alertBlocked(trigger, fmt.Sprintf("No new tasks will start for this project.\n\nTwo tasks in a row could not run the tests on this computer: %s. Another task would only fail the same way and cost money. Fix the computer, then reply \"resume\".", cause))
}
