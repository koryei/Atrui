package main

import (
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/web"
)

// Thread states, in the words the screens show.
const (
	threadPlanning = "planning"
	threadWorking  = "working"
	threadDone     = "done"
	threadNeedsYou = "needs you"
)

// boardThreadID is the thread for tasks that were written by hand and belong to
// no goal.
const boardThreadID = "board"

// buildThreads groups a project's tasks under the goals they came from. commits
// maps a task id to the short commit id its finished work made.
func buildThreads(project string, goals []goalRecord, tickets []blackboard.Ticket, commits map[string]string) []web.ThreadView {
	byThread := map[string][]web.TaskView{}
	for _, t := range tickets {
		id := t.Thread
		if id == "" {
			id = boardThreadID
		}
		byThread[id] = append(byThread[id], web.TaskView{
			ID: t.ID, Title: t.Title, State: taskState(t.Status), Commit: commits[t.ID],
			Note: taskNote(t),
		})
	}

	var out []web.ThreadView
	for _, g := range goals {
		tasks := byThread[g.ID]
		delete(byThread, g.ID)
		out = append(out, web.ThreadView{
			ID: g.ID, Title: g.Title, Project: project, Created: g.Created, Author: authorOf(g.By),
			State: threadState(g, tasks), Tasks: tasks,
			Progress: goalProgress(g, tasks), Wave: g.Wave,
			NeedsYou: needsYouReason(g, tasks), Checks: g.Checks,
			PreviewURL: g.Preview, RolledBack: !g.RolledBack.IsZero(),
			Shipped: !g.Shipped.IsZero(), ShipURL: g.ShipURL,
		})
	}
	if tasks := byThread[boardThreadID]; len(tasks) > 0 {
		out = append(out, web.ThreadView{ID: boardThreadID, Title: "Tasks already on the board", Project: project, State: threadState(goalRecord{State: goalPlanned}, tasks), Tasks: tasks})
	}
	// Tasks whose goal is not in the log (the log was deleted) still show up.
	for id, tasks := range byThread {
		if id != boardThreadID {
			out = append(out, web.ThreadView{ID: id, Title: "Earlier goal", Project: project, State: threadState(goalRecord{State: goalPlanned}, tasks), Tasks: tasks})
		}
	}
	return out
}

// applyAutonomousMode keeps unattended (--no-breakers) runs from flipping the
// dashboard to "needs you" when individual batch tickets are skipped or blocked
// while the swarm continues working.
func applyAutonomousMode(threads []web.ThreadView) {
	for i := range threads {
		t := &threads[i]
		t.NeedsYou = ""
		if t.State != threadNeedsYou {
			continue
		}
		active := false
		for _, task := range t.Tasks {
			if task.State == "working" || task.State == "waiting" {
				active = true
				break
			}
		}
		if active {
			t.State = threadWorking
		} else {
			t.State = threadDone
		}
	}
}

// markControls says which one-tap controls make sense for each finished goal.
// Undoing needs the goal to be finished and not already undone or sent on.
// Shipping needs a stage branch (without one, work already lands on main).
func markControls(threads []web.ThreadView, stage bool) {
	for i := range threads {
		t := &threads[i]
		open := t.State == threadDone && !t.RolledBack && !t.Shipped && t.ID != boardThreadID
		t.CanRollback = open
		t.CanShip = open && stage
	}
}

func taskState(s blackboard.Status) string {
	switch s {
	case blackboard.StatusDone:
		return "done"
	case blackboard.StatusInProgress:
		return "working"
	case blackboard.StatusBlocked:
		return "stuck"
	}
	return "waiting"
}

// taskNote is why a task is where it is, in the words the daemon wrote when it
// stopped trying. A task that is not stuck has nothing to explain, so its note
// is left out: a note on a finished task is bookkeeping, not a question.
func taskNote(t blackboard.Ticket) string {
	if t.Status != blackboard.StatusBlocked {
		return ""
	}
	return strings.TrimSpace(t.Note)
}

// needsYouReason is why a goal is waiting for a person, in plain words, or
// empty when it is not waiting.
//
// The daemon already writes this sentence: a stalled goal keeps it in its
// phase note, a goal that could not be planned keeps it in its error, and a
// stuck task keeps it in its note. Until now all three were written and then
// dropped, so the screen could say "needs you" and nothing else. This is the
// one place that decides which of them a person is actually being asked about.
func needsYouReason(g goalRecord, tasks []web.TaskView) string {
	switch {
	case g.State == goalFailed:
		return strings.TrimSpace(g.Error)
	case g.Phase == phaseStalled:
		return strings.TrimSpace(g.PhaseNote)
	}
	// A goal that is still running can also be waiting on one task that will
	// not go through. The task's own note is the specific answer, so it wins
	// over the goal's general one.
	for _, t := range tasks {
		if t.State == "stuck" && t.Note != "" {
			return t.Note
		}
	}
	return ""
}

func threadState(g goalRecord, tasks []web.TaskView) string {
	switch {
	case g.State == goalPlanning:
		return threadPlanning
	case g.State == goalFailed:
		return threadNeedsYou
	case g.managed():
		return waveThreadState(g, tasks)
	}
	done, working := 0, 0
	for _, t := range tasks {
		switch t.State {
		case "stuck":
			return threadNeedsYou
		case "done":
			done++
		case "working":
			working++
		}
	}
	if len(tasks) > 0 && done == len(tasks) {
		return threadDone
	}
	if len(tasks) == 0 {
		return threadNeedsYou // planned, but the planner gave nothing to do
	}
	return threadWorking
}

// authorOf is the name to show for a goal's author. Goals saved by earlier
// versions only said "owner" or a role, which tells a reader nothing.
func authorOf(by string) string {
	switch strings.ToLower(strings.TrimSpace(by)) {
	case "", "owner", "collaborator", "viewer":
		return ""
	}
	return strings.TrimSpace(by)
}

// shortSHA is the 7-character form of a commit id.
func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// waveThreadState is the state of a goal built in waves. Its tasks being done
// is not enough: it is done only once it passed the final quality check, and a
// task that got stuck does not call for a person while the loop is still
// planning around it.
func waveThreadState(g goalRecord, tasks []web.TaskView) string {
	switch {
	case !g.Completed.IsZero():
		return threadDone
	case g.Phase == phaseStalled:
		return threadNeedsYou
	case g.Phase == phaseCancelled:
		// A cancelled goal is finished, not waiting: nothing more will happen
		// to it, and the progress line says a person stopped it.
		return threadDone
	}
	return threadWorking
}
