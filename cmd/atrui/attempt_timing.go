package main

import (
	"time"

	"github.com/koryei/atrui/internal/bus"
)

// How an attempt at a ticket ended, as reported with its timings.
const (
	outcomeMerged   = "merged"
	outcomeFailed   = "failed"
	outcomeRequeued = "requeued"
	outcomeBlocked  = "blocked"
)

// attemptTiming is a stopwatch for the three stages of one attempt: making the
// workspace, the agent writing the change, and the commit, tests and merge.
// Measuring them is what tells us which stage is worth speeding up.
type attemptTiming struct {
	started                time.Time
	workspace, agent, gate time.Duration
}

func (t *attemptTiming) begin() { t.started = time.Now() }

// stage starts timing one stage and returns the function that stops it, which
// adds the elapsed time to *into (a stage may run more than once).
func (t *attemptTiming) stage(into *time.Duration) (stop func()) {
	from := time.Now()
	return func() { *into += time.Since(from) }
}

func (t *attemptTiming) total() time.Duration {
	if t.started.IsZero() {
		return 0
	}
	return time.Since(t.started)
}

// publishTiming reports how long this attempt took, however it ended.
func (r *ticketRun) publishTiming() {
	outcome := r.outcome
	if outcome == "" {
		outcome = outcomeRequeued // ended without a verdict, for instance on shutdown
	}
	defer r.o.checkWaste(time.Now()) // after this attempt's events are recorded
	r.o.publish(bus.EventAttemptTimed, r.ticket.ID, outcome, map[string]any{
		"attempt":      r.o.attemptsOf(r.ticket.ID),
		"outcome":      outcome,
		"workspace_ms": r.timing.workspace.Milliseconds(),
		"agent_ms":     r.timing.agent.Milliseconds(),
		"gate_ms":      r.timing.gate.Milliseconds(),
		"total_ms":     r.timing.total().Milliseconds(),
	})
}
