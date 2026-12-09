package main

import (
	"context"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
)

// The replay timeline: while the daemon runs, every event that belongs to a
// goal's build is also saved as a keyframe, so a finished goal can be played
// back later. The live swarm view and the replay therefore show the same story.

// timelineEvents are the bus events a replay is made of.
var timelineEvents = []string{
	bus.EventGoalPlanning, bus.EventGoalPlanned, bus.EventGoalFailed, bus.EventGoalCompleted,
	bus.EventTicketMerged, bus.EventTicketFailed,
	bus.EventAgentSpawned, bus.EventAgentCollab, bus.EventAgentStream, bus.EventAgentFinished,
}

// reindexAfter is the soonest the task list is read again after a task was
// not found in it. Reading the board for every file edit would be wasteful.
const reindexAfter = time.Second

// goalIndex answers "which goal does this task belong to?". A task knows its
// goal (its Thread), but events only carry the project and the task's id.
type goalIndex struct {
	// load returns, for a project, each task id with the goal it came from.
	load func(project string) map[string]string
	now  func() time.Time

	mu      sync.Mutex
	known   map[string]string // "project/task" -> goal
	tried   map[string]time.Time
	timeout time.Duration
}

func newGoalIndex(load func(project string) map[string]string) *goalIndex {
	return &goalIndex{load: load, now: time.Now, known: map[string]string{}, tried: map[string]time.Time{}, timeout: reindexAfter}
}

// goalOf is the goal of a task, or "" for tasks that came from no goal
// (written by hand on the board).
func (g *goalIndex) goalOf(project, ticket string) string {
	key := project + "/" + ticket
	g.mu.Lock()
	defer g.mu.Unlock()
	if goal, ok := g.known[key]; ok {
		return goal
	}
	if last, ok := g.tried[project]; ok && g.now().Sub(last) < g.timeout {
		return ""
	}
	g.tried[project] = g.now()
	for id, goal := range g.load(project) {
		if goal != "" && goal != boardThreadID {
			g.known[project+"/"+id] = goal
		}
	}
	return g.known[key]
}

// timelineRecorder saves the events of goals as keyframes.
type timelineRecorder struct {
	timeline kpi.Timeline
	goals    *goalIndex
	logf     func(format string, args ...any)
}

// start follows the bus until ctx ends. It subscribes before it returns, so
// nothing published afterwards is missed, and returns a wait function.
func (r *timelineRecorder) start(ctx context.Context, b bus.Bus) func() {
	events, cancel := b.Subscribe(512, timelineEvents...)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				r.record(ev)
			}
		}
	}()
	return func() { <-done }
}

// record saves one event under its goal, when it has one.
func (r *timelineRecorder) record(ev bus.Event) {
	frame, ok := kpi.KeyframeOf(ev)
	if !ok {
		return
	}
	goal := dataString(ev, "thread")
	if goal == "" {
		goal = r.goals.goalOf(ev.Project, ev.Ticket)
	}
	if goal == "" || goal == boardThreadID {
		return
	}
	if err := r.timeline.Record(goal, frame); err != nil && r.logf != nil {
		r.logf("could not save a replay frame for goal %s: %v", goal, err)
	}
}
