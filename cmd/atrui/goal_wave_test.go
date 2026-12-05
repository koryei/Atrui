package main

import (
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

func tasks(done, working, waiting, stuck int) []web.TaskView {
	var out []web.TaskView
	add := func(n int, state string) {
		for i := 0; i < n; i++ {
			out = append(out, web.TaskView{State: state})
		}
	}
	add(done, "done")
	add(working, "working")
	add(waiting, "waiting")
	add(stuck, "stuck")
	return out
}

func TestProgressSaysTheWaveTheMergedTasksAndWhatIsHappening(t *testing.T) {
	cases := []struct {
		name  string
		goal  goalRecord
		tasks []web.TaskView
		want  []string
	}{
		{"building", goalRecord{Wave: 3, Phase: phaseBuilding}, tasks(18, 2, 4, 0), []string{"Wave 3", "18 tasks merged", "2 working", "4 waiting"}},
		{"auditing", goalRecord{Wave: 3, Phase: phaseAuditing}, tasks(18, 0, 0, 0), []string{"Wave 3 · 18 tasks merged · Auditing remaining gaps…"}},
		{"qa", goalRecord{Wave: 2, Phase: phaseQA}, tasks(7, 0, 0, 0), []string{"Wave 2", "Final quality check"}},
		{"paused", goalRecord{Wave: 2, Phase: phasePaused, PhaseNote: "today's budget is used up"}, tasks(7, 0, 0, 0), []string{"Paused: today's budget is used up", "continues by itself"}},
		{"stalled", goalRecord{Wave: 4, Phase: phaseStalled, PhaseNote: "the same gaps came back"}, tasks(9, 0, 0, 2), []string{"Stopped: the same gaps came back"}},
		{"done", goalRecord{Wave: 3, Phase: phaseVerified, Completed: time.Now()}, tasks(20, 0, 0, 0), []string{"Done after 3 waves", "20 tasks merged"}},
		{"one task", goalRecord{Wave: 1, Phase: phaseBuilding}, tasks(1, 0, 0, 0), []string{"1 task merged"}},
	}
	for _, c := range cases {
		got := goalProgress(c.goal, c.tasks)
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q does not contain %q", c.name, got, want)
			}
		}
	}
}

func TestAGoalSavedBeforeWavesHasNoProgressLine(t *testing.T) {
	if got := goalProgress(goalRecord{State: goalPlanned}, tasks(3, 0, 0, 0)); got != "" {
		t.Errorf("got %q", got)
	}
}

// Every task being done is not the end: the final check still has to pass.
func TestAWaveGoalIsOnlyDoneOncePastTheFinalCheck(t *testing.T) {
	g := goalRecord{State: goalPlanned, Wave: 2, Phase: phaseAuditing}
	if got := threadState(g, tasks(5, 0, 0, 0)); got != threadWorking {
		t.Errorf("all tasks merged but the audit has not finished: state = %q", got)
	}
	g.Phase, g.Completed = phaseVerified, time.Now()
	if got := threadState(g, tasks(5, 0, 0, 0)); got != threadDone {
		t.Errorf("verified goal: state = %q", got)
	}
}

func TestAStuckTaskDoesNotCallForAPersonWhileTheLoopWorksAroundIt(t *testing.T) {
	g := goalRecord{State: goalPlanned, Wave: 2, Phase: phaseBuilding}
	if got := threadState(g, tasks(5, 1, 0, 1)); got != threadWorking {
		t.Errorf("state = %q, want working", got)
	}
	g.Phase = phaseStalled
	if got := threadState(g, tasks(5, 0, 0, 1)); got != threadNeedsYou {
		t.Errorf("a stalled goal needs a person, got %q", got)
	}
}

func TestTheThreadViewCarriesTheProgressLine(t *testing.T) {
	g := goalRecord{ID: "g1", Title: "Add login", State: goalPlanned, Wave: 3, Phase: phaseAuditing}
	views := buildThreads("demo", []goalRecord{g}, nil, nil)
	if len(views) != 1 || views[0].Wave != 3 || !strings.Contains(views[0].Progress, "Auditing") {
		t.Errorf("views = %+v", views)
	}
}

func TestTheFeedTellsEachStepOfTheWaveLoopInPlainWords(t *testing.T) {
	cases := []struct {
		ev   bus.Event
		kind string
		want string
	}{
		{bus.Event{Type: eventGoalWave, Message: "Wave 2: 3 more tasks to close the gaps (the audit found gaps)"}, kindPlan, "Wave 2: 3 more tasks"},
		{bus.Event{Type: eventGoalAudit, Message: "Wave 2 is done: checking what is still missing"}, kindPlan, "checking what is still missing"},
		{bus.Event{Type: eventGoalWaiting, Message: "Paused: today's budget is used up. It continues by itself."}, kindPlan, "continues by itself"},
		{bus.Event{Type: eventGoalStalled, Message: "Stopped: the same tasks keep coming back"}, kindProblem, "Stopped"},
		{bus.Event{Type: bus.EventGoalCompleted, Message: "Build a shop"}, kindPlan, "Finished and checked: “Build a shop”"},
	}
	for _, c := range cases {
		line, ok := describeEvent(c.ev, func(string) string { return "" })
		if !ok || line.Kind != c.kind || !strings.Contains(line.Text, c.want) {
			t.Errorf("%s -> %+v (shown %v), want %s containing %q", c.ev.Type, line, ok, c.kind, c.want)
		}
	}
}
