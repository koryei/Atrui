package main

import (
	"fmt"

	"github.com/koryei/atrui/internal/blackboard"
)

// cancelGoal stops a goal for good: its unfinished tasks come off the queue and
// the goal is marked cancelled, so the wave loop leaves it alone.
//
// It is not a rollback. Work already committed stays committed, because
// throwing away a commit is a separate decision a person makes on purpose, and
// a cancel that quietly undid work would be a trap.
//
// It returns how many tasks were taken off the queue.
func (o *orchestrator) cancelGoal(thread string) (int, error) {
	rec, ok := newGoalLog(o.repo).find(thread)
	if !ok {
		return 0, fmt.Errorf("no goal %s", thread)
	}

	stopped := 0
	for _, t := range o.ticketList() {
		if t.Thread != thread || t.Status == blackboard.StatusDone {
			continue
		}
		if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, cancelledNote); err != nil {
			o.logf("goal %s: could not stop task %s: %v", thread, t.ID, err)
			continue
		}
		stopped++
	}

	o.loop.clear(thread)
	o.setPhase(rec, phaseCancelled, "cancelled by a person")
	o.publish(eventGoalCancelled, "", fmt.Sprintf("Cancelled \"%s\" at your request. %s came off the queue.",
		rec.Title, plural(stopped, "task")), map[string]any{"thread": thread})
	o.logf("goal %s: cancelled by a person; %d task(s) came off the queue", thread, stopped)
	return stopped, nil
}

// cancelledNote marks a task a person cancelled. It is separate from the notes
// Atrui writes for its own decisions, so the feed can say which one happened.
const cancelledNote = "cancelled by a person"
