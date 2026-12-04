package main

import (
	"context"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/web"
)

// replayMaxGap is the longest pause a replay keeps between two moments. A
// real build waits minutes for a model to answer; the replay should not.
const replayMaxGap = 4 * time.Second

// timelineFileName is the SQLite file of replay keyframes, kept beside the
// event log.
const timelineFileName = "timeline.db"

// Replay makes the fleet a web.ReplayFeed.
func (sw *fleet) Replay(_ context.Context, goal string) (web.ReplayView, error) {
	if sw.timeline == nil {
		return web.ReplayView{}, web.ErrNotFound
	}
	frames, err := sw.timeline.Frames(goal)
	if err != nil {
		return web.ReplayView{}, err
	}
	if len(frames) == 0 {
		return web.ReplayView{}, web.ErrNotFound
	}
	thread := web.ThreadView{ID: goal, Title: "Goal", State: threadDone}
	for _, t := range sw.allThreads() {
		if t.ID == goal {
			thread = t
		}
	}
	return replayViewOf(thread, kpi.Replay(frames, replayMaxGap)), nil
}

// replayViewOf puts a goal's playback together with what the page needs to
// draw it: the goal's title and the task list.
func replayViewOf(thread web.ThreadView, play kpi.Playback) web.ReplayView {
	view := web.ReplayView{
		Goal:       web.ReplayGoal{ID: thread.ID, Title: thread.Title, Project: thread.Project, State: thread.State},
		Tasks:      thread.Tasks,
		DurationMS: play.DurationMS,
		Frames:     make([]web.ReplayFrame, 0, len(play.Frames)),
	}
	for _, f := range play.Frames {
		view.Frames = append(view.Frames, web.ReplayFrame{
			AtMS: f.AtMS, Kind: f.Kind, Project: f.Project, Ticket: f.Ticket, Agent: f.Agent, Role: f.Role, Model: f.Model,
			From: f.From, To: f.To, Text: f.Text, Path: f.Path, Added: f.Added, Removed: f.Removed, Count: f.Count, OK: f.OK, Tail: f.Tail,
		})
	}
	return view
}

// allThreads is every goal of every project, as the workspace shows them.
func (sw *fleet) allThreads() []web.ThreadView {
	var out []web.ThreadView
	for _, r := range sw.runs {
		goals, _ := newGoalLog(r.dir).list()
		out = append(out, buildThreads(r.name, goals, r.orch.ticketList(), sw.mergedCommits(r.name))...)
	}
	return out
}

// markReplayable tells each thread how many moments of its build were saved.
func (sw *fleet) markReplayable(threads []web.ThreadView) {
	if sw.timeline == nil {
		return
	}
	counts, err := sw.timeline.Counts()
	if err != nil {
		return
	}
	for i := range threads {
		threads[i].Frames = counts[threads[i].ID]
	}
}

// ticketGoals maps each task of a project to the goal it came from.
func ticketGoals(tickets []blackboard.Ticket) map[string]string {
	out := make(map[string]string, len(tickets))
	for _, t := range tickets {
		out[t.ID] = t.Thread
	}
	return out
}

// goalLookup builds the index the recorder uses to find a task's goal.
func (sw *fleet) goalLookup() *goalIndex {
	return newGoalIndex(func(project string) map[string]string {
		run, err := sw.runByName(project)
		if err != nil {
			return nil
		}
		return ticketGoals(run.orch.ticketList())
	})
}
