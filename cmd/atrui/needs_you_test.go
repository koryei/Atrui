package main

import (
	"context"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/web"
)

// A goal that stopped says why. The reason is already written by the daemon;
// the only thing that was ever missing was carrying it to the screen.
func TestNeedsYouReasonIsTheWordsTheDaemonAlreadyWrote(t *testing.T) {
	cases := []struct {
		name  string
		goal  goalRecord
		tasks []web.TaskView
		want  string
	}{
		{
			name: "a stalled goal says why it stopped",
			goal: goalRecord{Phase: phaseStalled, PhaseNote: "wave 3 built nothing; every task of it got stuck"},
			want: "wave 3 built nothing; every task of it got stuck",
		},
		{
			name: "a goal that could not be planned says why",
			goal: goalRecord{State: goalFailed, Error: "no provider could answer"},
			want: "no provider could answer",
		},
		{
			name:  "a stuck task says why it is stuck",
			goal:  goalRecord{Phase: phaseBuilding},
			tasks: []web.TaskView{{State: "stuck", Note: "the same check failed twice in a row"}},
			want:  "the same check failed twice in a row",
		},
		{
			name:  "a goal that is merely working is not waiting for anyone",
			goal:  goalRecord{Phase: phaseBuilding},
			tasks: []web.TaskView{{State: "working"}, {State: "done"}},
			want:  "",
		},
		{
			name: "a paused goal is not waiting for a person",
			goal: goalRecord{Phase: phasePaused, PhaseNote: "today's budget is used up"},
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := needsYouReason(c.goal, c.tasks); got != c.want {
				t.Fatalf("needsYouReason = %q, want %q", got, c.want)
			}
		})
	}
}

// A finished task's note is bookkeeping, not a question, so it is never shown
// as one.
func TestTaskNoteOnlyExplainsAStuckTask(t *testing.T) {
	stuck := blackboard.Ticket{Status: blackboard.StatusBlocked, Note: "the build failed"}
	if got := taskNote(stuck); got != "the build failed" {
		t.Fatalf("a stuck task's note = %q, want it kept", got)
	}
	done := blackboard.Ticket{Status: blackboard.StatusDone, Note: "merged as abc1234"}
	if got := taskNote(done); got != "" {
		t.Fatalf("a finished task's note = %q, want it left out", got)
	}
}

// The whole point of the change: a goal the screen calls "needs you" always
// carries a sentence saying what it needs. A goal with no reason is a bug, not
// a state, so this walks every goal state and checks the two agree.
func TestEveryGoalThatNeedsAPersonSaysWhy(t *testing.T) {
	goals := []goalRecord{
		{ID: "g1", Title: "stalled", Phase: phaseStalled, PhaseNote: "the same gaps came back"},
		{ID: "g2", Title: "unplannable", State: goalFailed, Error: "no provider could answer"},
	}
	for _, g := range goals {
		threads := buildThreads("remy", []goalRecord{g}, nil, nil)
		if len(threads) != 1 {
			t.Fatalf("goal %s produced %d threads, want 1", g.ID, len(threads))
		}
		if threads[0].State != threadNeedsYou {
			t.Fatalf("goal %s state = %q, want %q", g.ID, threads[0].State, threadNeedsYou)
		}
		if strings.TrimSpace(threads[0].NeedsYou) == "" {
			t.Fatalf("goal %s is shown as %q but says nothing about why", g.ID, threadNeedsYou)
		}
	}
}

// The checks a goal carries are the things only a person can do, so they are
// carried through to the screen rather than left in the log.
func TestChecksReachTheScreen(t *testing.T) {
	g := goalRecord{ID: "g1", Title: "billing", Phase: phaseBuilding, Checks: []string{"pay with a real card"}}
	threads := buildThreads("remy", []goalRecord{g}, nil, nil)
	if len(threads) != 1 || len(threads[0].Checks) != 1 || threads[0].Checks[0] != "pay with a real card" {
		t.Fatalf("checks = %v, want the goal's own list", threads)
	}
}

// The screen answers a goal by id, so the daemon never has to guess which goal
// was meant. A goal that is not there is refused in plain words rather than
// silently doing nothing.
func TestAnsweringAGoalThatIsNotThereSaysSo(t *testing.T) {
	f := &fleet{runs: []*projectRun{{name: "shop", dir: t.TempDir()}}}
	_, err := f.Submit(context.Background(), "answer g404 retry")
	if err == nil || !strings.Contains(err.Error(), "g404") {
		t.Fatalf("err = %v, want one that names the goal", err)
	}
}

// A choice that is not one of the three is refused, and the refusal names the
// three, so a typo does not look like a broken button.
func TestAnsweringWithAnUnknownChoiceNamesTheThree(t *testing.T) {
	dir := t.TempDir()
	log := newGoalLog(dir)
	if err := log.append(goalRecord{ID: "g1", Title: "billing", State: goalPlanned, Phase: phaseStalled}); err != nil {
		t.Fatal(err)
	}
	f := &fleet{runs: []*projectRun{{name: "shop", dir: dir}}}
	_, err := f.Submit(context.Background(), "answer g1 maybe")
	if err == nil {
		t.Fatal("an unknown choice was accepted")
	}
	for _, want := range []string{"retry", "skip", "cancel"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
}

// A goal is found by its id across every project, because the screen does not
// know which project a goal belongs to and should not have to.
func TestAGoalIsFoundByItsIDAcrossProjects(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	if err := newGoalLog(second).append(goalRecord{ID: "g2", Title: "search", State: goalPlanned}); err != nil {
		t.Fatal(err)
	}
	f := &fleet{runs: []*projectRun{{name: "shop", dir: first}, {name: "blog", dir: second}}}
	run, rec, ok := f.goalByID("g2")
	if !ok || run.name != "blog" || rec.Title != "search" {
		t.Fatalf("goalByID = %v %v %v, want the blog project's goal", run, rec, ok)
	}
}

func TestAutonomousModeNeverReportsNeedsYou(t *testing.T) {
	threads := []web.ThreadView{
		{
			ID:       boardThreadID,
			State:    threadNeedsYou,
			NeedsYou: "blocked after 3 attempts",
			Tasks: []web.TaskView{
				{ID: "T-1", State: "stuck", Note: "failed"},
				{ID: "T-2", State: "working"},
			},
		},
		{
			ID:       "g1",
			State:    threadNeedsYou,
			NeedsYou: "stalled",
			Tasks: []web.TaskView{
				{ID: "T-3", State: "done"},
				{ID: "T-4", State: "stuck"},
			},
		},
	}
	applyAutonomousMode(threads)
	if threads[0].State != threadWorking || threads[0].NeedsYou != "" {
		t.Fatalf("active board thread = %+v, want state=%q and empty NeedsYou", threads[0], threadWorking)
	}
	if threads[1].State != threadDone || threads[1].NeedsYou != "" {
		t.Fatalf("finished goal thread = %+v, want state=%q and empty NeedsYou", threads[1], threadDone)
	}
}
