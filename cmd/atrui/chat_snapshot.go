package main

import (
	"context"
	"fmt"
	"time"

	"github.com/koryei/atrui/internal/chat"
	"github.com/koryei/atrui/internal/web"
)

// chatSnapshot turns the daemon's live status into the picture the orchestrator
// reads when it answers.
//
// Only what a person would want to know is kept, because every line of it is
// paid for on every question. The full status is far too big to send: it has
// every seat, every account, every commit and every worktree, and a model given
// all of that answers about the wrong part of it.
func (sw *fleet) chatSnapshot(ctx context.Context, project string, logf func(format string, args ...any)) chat.Snapshot {
	st, err := sw.Status(ctx)
	if err != nil {
		// A conversation with less context beats no conversation, so the
		// answer still happens and the reason is logged.
		logf("could not read the workspace for the orchestrator: %v", err)
		return chat.Snapshot{Project: project}
	}
	return snapshotOf(st, project)
}

// snapshotOf is chatSnapshot without the daemon, so it can be tested.
func snapshotOf(st web.Status, project string) chat.Snapshot {
	snap := chat.Snapshot{
		Project:        project,
		SpentTodayUSD:  st.Budget.SpentTodayUSD,
		DailyBudgetUSD: st.Budget.DailyBudgetUSD,
	}

	for _, p := range st.Projects {
		snap.Projects = append(snap.Projects, chat.Project{Name: p.Name, Doing: doingOf(st, p.Name)})
	}

	for _, t := range threadsOf(st, project) {
		done, total := taskCounts(t)
		snap.Goals = append(snap.Goals, chat.Goal{
			Title:    t.Title,
			State:    t.State,
			Progress: t.Progress,
			Done:     done,
			Total:    total,
		})
	}

	// The feed is newest first, so the first few problems are the recent ones.
	for _, line := range st.Activity {
		if line.Kind != "problem" || len(snap.Problems) == maxChatProblems {
			continue
		}
		if project != "" && line.Thread != "" && !belongsTo(st, line.Thread, project) {
			continue
		}
		snap.Problems = append(snap.Problems, chat.Problem{
			Text:   line.Text,
			Detail: line.Detail,
			Ago:    ago(line.At),
		})
	}

	if r := st.Recovery; r != nil {
		snap.Recovery = &chat.Recovery{Goal: r.Goal, Message: r.Message, BuildCmd: r.BuildCmd}
	}
	return snap
}

// maxChatProblems is how many recent failures the orchestrator is told about.
// More than a few is noise: a person asking "why did that fail?" means the last
// one.
const maxChatProblems = 3

// belongsTo says whether a goal is one of the project's.
func belongsTo(st web.Status, thread, project string) bool {
	for _, t := range st.Threads {
		if t.ID == thread {
			return t.Project == project
		}
	}
	return false
}

// doingOf is one line saying what a project is working on, which is what a
// person means by "what is that project doing". It is the newest goal that is
// still moving, and empty when the project is idle.
func doingOf(st web.Status, project string) string {
	for _, t := range st.Threads {
		if t.Project != project {
			continue
		}
		switch t.State {
		case "working", "planning":
			return t.Title
		}
	}
	return ""
}

// threadsOf is the goals of one project, or every goal when project is empty.
func threadsOf(st web.Status, project string) []web.ThreadView {
	if project == "" || len(st.Projects) < 2 {
		return st.Threads
	}
	var out []web.ThreadView
	for _, t := range st.Threads {
		if t.Project == project {
			out = append(out, t)
		}
	}
	return out
}

// taskCounts is how many of a goal's tasks are merged, and how many there are.
func taskCounts(t web.ThreadView) (done, total int) {
	for _, task := range t.Tasks {
		if task.State == "done" {
			done++
		}
	}
	return done, len(t.Tasks)
}

// ago says how long before now a moment was, in the words a person would use.
func ago(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
