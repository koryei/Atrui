package kpi

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
)

func TestKeyframeOfMapsTheSwarmEvents(t *testing.T) {
	at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ev   bus.Event
		want Keyframe
	}{
		{"planning", bus.Event{Type: bus.EventGoalPlanning, Message: "Add sign-in"}, Keyframe{Kind: FramePlan, Text: "Add sign-in"}},
		{"planned", bus.Event{Type: bus.EventGoalPlanned, Data: map[string]any{"tasks": float64(5)}}, Keyframe{Kind: FramePlanned, Count: 5}},
		{"spawn", bus.Event{Type: bus.EventAgentSpawned, Ticket: "T-3", Data: map[string]any{"role": "dev", "model": "Sol"}},
			Keyframe{Kind: FrameSpawn, Ticket: "T-3", Agent: "Worker T-3", Role: "dev", Model: "Sol"}},
		{"message", bus.Event{Type: bus.EventAgentCollab, Message: "Assigned", Data: map[string]any{"from": "Orchestrator", "to": "Worker T-3"}},
			Keyframe{Kind: FrameCollab, From: "Orchestrator", To: "Worker T-3", Text: "Assigned"}},
		{"file", bus.Event{Type: bus.EventAgentStream, Ticket: "T-3", Data: map[string]any{"kind": "file", "path": "auth/s.go", "added": 12, "removed": float64(3)}},
			Keyframe{Kind: FrameFile, Ticket: "T-3", Agent: "Worker T-3", Path: "auth/s.go", Added: 12, Removed: 3}},
		{"tests start", bus.Event{Type: bus.EventAgentStream, Ticket: "T-3", Message: "Running the tests", Data: map[string]any{"kind": "check"}},
			Keyframe{Kind: FrameTestStart, Ticket: "T-3", Agent: "Worker T-3", Text: "Running the tests"}},
		{"tests pass", bus.Event{Type: bus.EventAgentStream, Ticket: "T-3", Message: "Tests passed", Data: map[string]any{"kind": "check", "done": true, "ok": true, "tail": "ok pkg"}},
			Keyframe{Kind: FrameTest, Ticket: "T-3", Agent: "Worker T-3", Text: "Tests passed", OK: true, Tail: "ok pkg"}},
		{"merged", bus.Event{Type: bus.EventTicketMerged, Ticket: "T-3", Message: "Add login", Data: map[string]any{"added": 40, "removed": 2}},
			Keyframe{Kind: FrameMerged, Ticket: "T-3", Text: "Add login", Added: 40, Removed: 2}},
		{"finished well", bus.Event{Type: bus.EventAgentFinished, Ticket: "T-3", Data: map[string]any{"outcome": "committed"}},
			Keyframe{Kind: FrameFinish, Ticket: "T-3", Agent: "Worker T-3", Text: "committed", OK: true}},
		{"completed", bus.Event{Type: bus.EventGoalCompleted, Message: "Add sign-in"}, Keyframe{Kind: FrameCompleted, Text: "Add sign-in"}},
	}
	for _, c := range cases {
		c.ev.At = at
		c.want.At = at
		got, ok := KeyframeOf(c.ev)
		if !ok || got != c.want {
			t.Errorf("%s: got %+v (ok=%v), want %+v", c.name, got, ok, c.want)
		}
	}
	if _, ok := KeyframeOf(bus.Event{Type: bus.EventRunUsage}); ok {
		t.Error("money events are not part of a replay")
	}
}

func TestLongTextAndTestOutputAreCutOnACharacterBoundary(t *testing.T) {
	long := strings.Repeat("é", 1000)
	k, _ := KeyframeOf(bus.Event{Type: bus.EventAgentStream, Data: map[string]any{"kind": "check", "done": true, "tail": long}, Message: long})
	if len(k.Text) > maxTextBytes+len("…") || len(k.Tail) > maxTailBytes+len("…") {
		t.Errorf("text %d bytes, tail %d bytes", len(k.Text), len(k.Tail))
	}
	if !strings.HasSuffix(k.Tail, "…") || strings.ContainsRune(k.Tail, '�') {
		t.Errorf("tail was cut badly: %q", k.Tail[len(k.Tail)-10:])
	}
}

func TestATimelineKeepsEachGoalsFramesInOrderAcrossReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timeline.db")
	tl, err := OpenTimeline(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1_800_000_000, 0)
	for i, kind := range []string{FramePlan, FrameSpawn, FrameFile} {
		if err := tl.Record("g1", Keyframe{At: t0.Add(time.Duration(i) * time.Second), Kind: kind, Path: "a.go", Added: i}); err != nil {
			t.Fatal(err)
		}
	}
	tl.Record("g2", Keyframe{At: t0, Kind: FramePlan})
	tl.Close()

	tl, err = OpenTimeline(path)
	if err != nil {
		t.Fatal(err)
	}
	defer tl.Close()
	frames, err := tl.Frames("g1")
	if err != nil || len(frames) != 3 || frames[0].Kind != FramePlan || frames[2].Kind != FrameFile || frames[2].Added != 2 {
		t.Fatalf("frames after a restart: %+v (%v)", frames, err)
	}
	counts, _ := tl.Counts()
	if counts["g1"] != 3 || counts["g2"] != 1 {
		t.Errorf("counts = %v", counts)
	}
	if err := tl.Record("", Keyframe{Kind: FramePlan}); err == nil {
		t.Error("a frame with no goal should be refused")
	}
}

func TestAVeryLongBuildKeepsItsMilestonesOnly(t *testing.T) {
	tl, _ := OpenTimeline(":memory:")
	defer tl.Close()
	for i := 0; i < MaxFramesPerGoal; i++ {
		tl.Record("g", Keyframe{Kind: FrameFile})
	}
	tl.Record("g", Keyframe{Kind: FrameFile}) // over the limit: dropped
	tl.Record("g", Keyframe{Kind: FrameMerged})
	frames, _ := tl.Frames("g")
	if len(frames) != MaxFramesPerGoal+1 || frames[len(frames)-1].Kind != FrameMerged {
		t.Errorf("%d frames, last %q", len(frames), frames[len(frames)-1].Kind)
	}
}

func TestReplayShortensLongPausesButKeepsTheOrder(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	frames := []Keyframe{
		{At: t0, Kind: FramePlan},
		{At: t0.Add(2 * time.Second), Kind: FrameSpawn},
		{At: t0.Add(10 * time.Minute), Kind: FrameMerged}, // a long wait for a slow model
	}
	p := Replay(frames, 5*time.Second)
	if got := []int64{p.Frames[0].AtMS, p.Frames[1].AtMS, p.Frames[2].AtMS}; got[0] != 0 || got[1] != 2000 || got[2] != 7000 {
		t.Errorf("times = %v", got)
	}
	if p.DurationMS != 7000 || p.Frames[2].Kind != FrameMerged {
		t.Errorf("duration %d, last %q", p.DurationMS, p.Frames[2].Kind)
	}
	if empty := Replay(nil, time.Second); empty.DurationMS != 0 || len(empty.Frames) != 0 {
		t.Errorf("an empty goal replays as nothing: %+v", empty)
	}
}

func TestTimelineSizesEvictsCompletedAndBoundsCache(t *testing.T) {
	raw, err := OpenTimeline(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tl := raw.(*timeline)

	if err := tl.Record("g-done", Keyframe{Kind: FramePlan}); err != nil {
		t.Fatal(err)
	}
	if _, ok := tl.sizes["g-done"]; !ok {
		t.Fatal("expected g-done in sizes before completion")
	}
	if err := tl.Record("g-done", Keyframe{Kind: FrameCompleted}); err != nil {
		t.Fatal(err)
	}
	if _, ok := tl.sizes["g-done"]; ok {
		t.Error("expected g-done to be evicted from sizes on FrameCompleted")
	}

	for i := 0; i < maxTimelineSizeCache+50; i++ {
		if err := tl.Record(fmt.Sprintf("g-%d", i), Keyframe{Kind: FramePlan}); err != nil {
			t.Fatal(err)
		}
	}
	if len(tl.sizes) > maxTimelineSizeCache {
		t.Errorf("len(sizes) = %d, want <= %d", len(tl.sizes), maxTimelineSizeCache)
	}
}
