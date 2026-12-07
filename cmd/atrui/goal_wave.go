package main

import (
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/web"
)

// A goal is no longer planned once and forgotten. It is built in waves: plan,
// build, then an audit that compares what exists with what was asked for. If
// anything is missing the audit plans the next wave, and the loop goes on until
// the goal is complete and has passed a final quality check. See goal_loop.go.

// Events of the wave loop. Each one's message says what happened in plain words
// and its "thread" data names the goal.
const (
	// eventGoalWave: the audit found gaps and a new wave of tasks was queued.
	eventGoalWave = "goal.wave"
	// eventGoalAudit: a wave finished and the goal is being audited.
	eventGoalAudit = "goal.audit"
	// eventGoalQA: the audit found nothing missing and the final check started.
	eventGoalQA = "goal.qa"
	// eventGoalWaiting: the loop paused because no provider could answer.
	eventGoalWaiting = "goal.waiting"
	// eventGoalStalled: the loop stopped because it needs a person.
	eventGoalStalled = "goal.stalled"
	// eventGoalCancelled: a person stopped the goal from the prompt bar.
	eventGoalCancelled = "goal.cancelled"
)

// managed is true for goals that are built in waves (every goal planned since
// they were introduced). Older goals finish when their last task merges.
func (g goalRecord) managed() bool { return g.Phase != "" }

// open is true while a wave-managed goal still has work or checks ahead of it.
func (g goalRecord) open() bool {
	return g.managed() && g.State == goalPlanned && g.Completed.IsZero() &&
		g.Phase != phaseStalled && g.Phase != phaseCancelled
}

// goalProgress is the one line that says where a goal is: its wave, how many
// tasks have merged, and what is happening now. It is empty for goals that are
// not built in waves.
func goalProgress(g goalRecord, tasks []web.TaskView) string {
	if !g.managed() {
		return ""
	}
	merged, working, waiting, stuck := 0, 0, 0, 0
	for _, t := range tasks {
		switch t.State {
		case "done":
			merged++
		case "working":
			working++
		case "waiting":
			waiting++
		case "stuck":
			stuck++
		}
	}
	wave := max(g.Wave, 1)
	head := fmt.Sprintf("Wave %d · %s merged", wave, plural(merged, "task"))
	switch g.Phase {
	case phaseBuilding:
		parts := []string{head}
		if working > 0 {
			parts = append(parts, fmt.Sprintf("%d working", working))
		}
		if waiting > 0 {
			parts = append(parts, fmt.Sprintf("%d waiting", waiting))
		}
		if stuck > 0 {
			parts = append(parts, fmt.Sprintf("%d stuck", stuck))
		}
		return strings.Join(parts, " · ")
	case phaseAuditing:
		return head + " · Auditing remaining gaps…"
	case phaseQA:
		return head + " · Final quality check: build, tests, leftovers…"
	case phasePaused:
		return head + " · Paused: " + ifEmptyString(g.PhaseNote, "waiting for a provider") + ". It continues by itself."
	case phaseStalled:
		return head + " · Stopped: " + ifEmptyString(g.PhaseNote, "it needs you")
	case phaseCancelled:
		return head + " · Cancelled: " + ifEmptyString(g.PhaseNote, "you stopped it")
	case phaseVerified:
		return fmt.Sprintf("Done after %s · %s merged · checked: build, tests, no leftovers", plural(wave, "wave"), plural(merged, "task"))
	}
	return head
}
