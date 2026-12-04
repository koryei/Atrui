package main

import (
	"context"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/web"
)

func TestTheGoalIndexFindsATasksGoalAndReadsTheBoardRarely(t *testing.T) {
	loads := 0
	now := time.Unix(1_800_000_000, 0)
	idx := newGoalIndex(func(project string) map[string]string {
		loads++
		return map[string]string{"T-1": "g1", "T-2": boardThreadID, "T-3": ""}
	})
	idx.now = func() time.Time { return now }

	if got := idx.goalOf("shop", "T-1"); got != "g1" {
		t.Fatalf("T-1 belongs to g1, got %q", got)
	}
	for _, id := range []string{"T-2", "T-3", "T-9"} {
		if got := idx.goalOf("shop", id); got != "" {
			t.Errorf("%s has no goal, got %q", id, got)
		}
	}
	idx.goalOf("shop", "T-1")
	if loads != 1 {
		t.Errorf("the board was read %d times within a second, want 1", loads)
	}
	now = now.Add(2 * time.Second) // a new task may have been planned since
	idx.goalOf("shop", "T-9")
	if loads != 2 {
		t.Errorf("a missing task should trigger a fresh read after a second, loads = %d", loads)
	}
}

func TestTheRecorderSavesOnlyTheEventsOfGoals(t *testing.T) {
	b, _ := bus.Open(":memory:")
	defer b.Close()
	tl, _ := kpi.OpenTimeline(":memory:")
	defer tl.Close()
	rec := &timelineRecorder{timeline: tl, goals: newGoalIndex(func(string) map[string]string { return map[string]string{"T-1": "g1", "T-2": boardThreadID} })}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec.start(ctx, b)

	b.Publish(bus.Event{Type: bus.EventGoalPlanning, Project: "shop", Message: "Add sign-in", Data: map[string]any{"thread": "g1"}})
	b.Publish(bus.Event{Type: bus.EventAgentSpawned, Project: "shop", Ticket: "T-1", Data: map[string]any{"role": "dev", "model": "Sol"}})
	b.Publish(bus.Event{Type: bus.EventAgentStream, Project: "shop", Ticket: "T-1", Data: map[string]any{"kind": "file", "path": "a.go", "added": 5}})
	b.Publish(bus.Event{Type: bus.EventAgentStream, Project: "shop", Ticket: "T-2", Data: map[string]any{"kind": "file", "path": "b.go"}}) // a hand-written task
	b.Publish(bus.Event{Type: bus.EventRunUsage, Project: "shop", Ticket: "T-1"})                                                          // money is not replayed

	deadline := time.Now().Add(3 * time.Second)
	var frames []kpi.Keyframe
	for time.Now().Before(deadline) {
		frames, _ = tl.Frames("g1")
		if len(frames) == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(frames) != 3 || frames[0].Kind != kpi.FramePlan || frames[1].Kind != kpi.FrameSpawn || frames[2].Path != "a.go" {
		t.Fatalf("frames = %+v", frames)
	}
	if counts, _ := tl.Counts(); len(counts) != 1 {
		t.Errorf("only goal g1 should have frames, counts = %v", counts)
	}
}

func TestAReplayViewCarriesTheGoalTheTasksAndTheFrames(t *testing.T) {
	thread := web.ThreadView{ID: "g1", Title: "Add sign-in", Project: "shop", State: "done", Tasks: []web.TaskView{{ID: "T-1", Title: "Login form", State: "done"}}}
	t0 := time.Unix(1_800_000_000, 0)
	play := kpi.Replay([]kpi.Keyframe{
		{At: t0, Kind: kpi.FramePlan, Text: "Add sign-in"},
		{At: t0.Add(time.Hour), Kind: kpi.FrameFile, Path: "a.go", Added: 3, Removed: 1},
	}, replayMaxGap)
	view := replayViewOf(thread, play)
	if view.Goal.Title != "Add sign-in" || len(view.Tasks) != 1 || len(view.Frames) != 2 {
		t.Fatalf("view = %+v", view)
	}
	if view.DurationMS != replayMaxGap.Milliseconds() || view.Frames[1].Path != "a.go" || view.Frames[1].Added != 3 {
		t.Errorf("duration %d, frame %+v", view.DurationMS, view.Frames[1])
	}
}
