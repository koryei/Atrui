package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/koryei/atrui/internal/blackboard"
)

const (
	// breakerWindow is how many of a goal's tasks are watched: the first ones
	// to reach a final result.
	breakerWindow = 3
	// breakerThreshold is how many of them must fail in the same way to pause
	// the rest of the goal.
	breakerThreshold = 2
	// pausedNote starts the note of a task held back by the breaker.
	pausedNote = "paused"
)

// goalBreaker pauses a goal whose first tasks keep failing in the same way.
// When two of the first three tasks hit the same wall, the others would only
// run into it too, so they wait for a person instead of spending money.
type goalBreaker struct {
	mu    sync.Mutex
	goals map[string]*watchedGoal
}

type watchedGoal struct {
	results []string // one per task, in order: "" for merged, else how it failed
	seen    map[string]bool
	tripped bool
}

// failureWay names how a task failed, so two failures can be compared. Ways
// that carry no information (a one-off glitch) are "" and never match.
func failureWay(f blackboard.Failure) string {
	switch f.Kind {
	case blackboard.FailureTransient:
		return ""
	case blackboard.FailureOther:
		return "other: " + f.Signature
	}
	return string(f.Kind)
}

// record notes a task's final result ("" way means it merged) and reports
// whether the goal should now be paused, and the way that tripped it.
func (b *goalBreaker) record(thread, ticket, way string) (trip bool, tripped string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.goals == nil {
		b.goals = map[string]*watchedGoal{}
	}
	g := b.goals[thread]
	if g == nil {
		g = &watchedGoal{seen: map[string]bool{}}
		b.goals[thread] = g
	}
	if g.tripped || g.seen[ticket] || len(g.results) >= breakerWindow {
		return false, ""
	}
	g.seen[ticket] = true
	g.results = append(g.results, way)
	if way == "" || strings.HasSuffix(way, ": ") {
		return false, ""
	}
	same := 0
	for _, r := range g.results {
		if r == way {
			same++
		}
	}
	if same >= breakerThreshold {
		g.tripped = true
		return true, way
	}
	return false, ""
}

// reset forgets a goal, so that resuming it starts the count afresh.
func (b *goalBreaker) reset(thread string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.goals, thread)
}

// noteResult reports a task's final result to the goal's breaker and pauses
// the goal if that trips it. way is "" for a merged task.
func (o *orchestrator) noteResult(t blackboard.Ticket, way string) {
	if o.cfg.NoBreakers || t.Thread == "" || t.Thread == boardThreadID {
		return
	}
	if trip, tripped := o.breaker.record(t.Thread, t.ID, way); trip {
		o.pauseGoal(t, tripped)
	}
}

// pauseGoal holds back every task of the goal that has not started and tells a
// person why. Replying "resume" to the alert puts them back on the queue.
func (o *orchestrator) pauseGoal(trigger blackboard.Ticket, way string) {
	reason := describeWay(way)
	note := fmt.Sprintf("%s: %s. Reply \"resume\" to continue.", pausedNote, reason)
	held := 0
	for _, t := range o.ticketList() {
		if t.Thread != trigger.Thread || t.Status != blackboard.StatusTodo {
			continue
		}
		if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, note); err != nil {
			o.logf("ticket %s: could not pause it: %v", t.ID, err)
			continue
		}
		held++
	}
	o.logf("goal %s: paused, %d task(s) held back: %s", trigger.Thread, held, reason)
	o.publish(eventGoalPaused, "", reason, map[string]any{"thread": trigger.Thread, "held": held})
	o.alertBlocked(trigger, fmt.Sprintf("The rest of this goal is paused (%d tasks held back).\n\nTwo of its first %d tasks failed the same way: %s. More tasks would probably hit the same problem and cost money, so they wait for you. Fix the cause, then reply \"resume\".", held, breakerWindow, reason))
}

// resumeGoal puts the tasks a pause held back on the queue again.
func (o *orchestrator) resumeGoal(thread string) int {
	o.breaker.reset(thread)
	resumed := 0
	for _, t := range o.ticketList() {
		if t.Thread != thread || t.Status != blackboard.StatusBlocked || !strings.HasPrefix(t.Note, pausedNote) {
			continue
		}
		if err := o.board.Requeue(t.ID, "resumed by a person", true); err != nil {
			o.logf("ticket %s: could not resume it: %v", t.ID, err)
			continue
		}
		resumed++
	}
	return resumed
}

// describeWay says in plain words what a failure way means.
func describeWay(way string) string {
	switch way {
	case string(blackboard.FailureImpossible):
		return "the agents say the task cannot be done here"
	case string(blackboard.FailureTestRepeat):
		return "the same test keeps failing"
	case string(blackboard.FailureEnvironment):
		return "this computer cannot run the tests"
	}
	return "the same problem came up: " + shorten(strings.TrimPrefix(way, "other: "), 200)
}
