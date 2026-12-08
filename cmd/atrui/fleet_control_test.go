package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/web"
)

// controlFleet is a daemon with one project whose board and goal log are real,
// so the app's actions are exercised through the same path a button press
// takes.
func controlFleet(t *testing.T, tickets ...blackboard.Ticket) (*fleet, *swarmFixture) {
	t.Helper()
	f := newSwarmWith(t, agentRunRoster(), tickets...)
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	f.o.cfg.Bus, f.o.cfg.Project = events, "hello"
	fl := &fleet{
		primary: &app{pool: f.pool, board: f.board, env: f.env, dir: f.repo},
		bus:     events,
		dir:     f.repo,
		runs:    []*projectRun{{name: "hello", dir: f.repo, orch: f.o}},
	}
	return fl, f
}

// A question is answered and starts nothing: the app's prompt bar must never
// turn "what is happening?" into a goal.
func TestSayReportsNoGoalForAQuestion(t *testing.T) {
	fl, f := controlFleet(t)

	result, err := fl.Say(context.Background(), "hello", "what's happening?", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Handled || result.GoalID != "" {
		t.Errorf("result = %+v, want handled with no goal", result)
	}
	if result.Answer == "" {
		t.Error("a question was answered with nothing")
	}
	if goals, _ := newGoalLog(f.repo).list(); len(goals) != 0 {
		t.Errorf("a question started %d goal(s): %+v", len(goals), goals)
	}
}

// A request starts a goal, and the app is told which one so it can show it.
func TestSayStartsAGoalForARequest(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{"out.txt": "done\n"})
	service.chat = "ACTION: start_goal add a login page in internal/auth\nPlanning that now."
	service.plan = "NEW_TICKET: Add the login form | out.txt"

	f := newSwarmWith(t, agentRunRoster())
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	f.o.agents = harness.New()

	fl := chatFleet(t, f)
	result, err := fl.Say(context.Background(), "hello", "we need a login page", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	if result.GoalID == "" || !strings.Contains(result.Answer, "Planning") {
		t.Errorf("result = %+v, want a started goal id and a planning answer", result)
	}
	goals, err := newGoalLog(f.repo).list()
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 1 || goals[0].ID != result.GoalID {
		t.Fatalf("goals = %+v, want the one the app was told about (%s)", goals, result.GoalID)
	}
	if goals[0].Text != "add a login page in internal/auth" {
		t.Errorf("goal text = %q, want the model's wording", goals[0].Text)
	}
}

// The three choices reach the board, and an action on a goal that no longer
// needs a person is refused instead of being applied to something else.
func TestAnswerRetrySkipCancelReachTheBoard(t *testing.T) {
	ticket := blackboard.Ticket{ID: "T-001", Title: "Add the cart", Role: "dev", Thread: "g1", Status: blackboard.StatusBlocked, Note: "the build failed", FileScope: []string{"out.txt"}}
	fl, f := controlFleet(t, ticket)
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "billing", State: goalPlanned, Phase: phaseBuilding}))
	ctx := context.Background()

	msg, err := fl.Answer(ctx, "g1", "retry", "Owner")
	if err != nil || !strings.Contains(msg, "Retrying") {
		t.Fatalf("retry: %q %v", msg, err)
	}
	if got := ticketStatus(t, f.board, "T-001"); got != blackboard.StatusTodo {
		t.Errorf("after retry the task is %q, want todo", got)
	}
	// The card is stale now: a second press must say so, not retry something
	// else that happens to be stuck in the same project.
	if _, err := fl.Answer(ctx, "g1", "retry", "Owner"); !errors.Is(err, web.ErrGoalMovedOn) {
		t.Errorf("a second retry: %v, want ErrGoalMovedOn", err)
	}

	must(t, f.board.MarkStatus("T-001", blackboard.StatusBlocked, "the build failed"))
	msg, err = fl.Answer(ctx, "g1", "skip", "Owner")
	if err != nil || !strings.Contains(msg, "Skipped") {
		t.Fatalf("skip: %q %v", msg, err)
	}
	if got := ticketStatus(t, f.board, "T-001"); got != blackboard.StatusBlocked {
		t.Errorf("after skip the task is %q, want blocked", got)
	}

	msg, err = fl.Answer(ctx, "g1", "cancel", "Owner")
	if err != nil || !strings.Contains(msg, "Cancelled") {
		t.Fatalf("cancel: %q %v", msg, err)
	}
	rec, ok := newGoalLog(f.repo).find("g1")
	if !ok || rec.Phase != phaseCancelled {
		t.Errorf("goal phase = %q (found %v), want %q", rec.Phase, ok, phaseCancelled)
	}
}

// Pause stops new work and resume lets it carry on, through the same steering
// the terminal uses.
func TestSteerPauseStopsNewWork(t *testing.T) {
	fl, f := controlFleet(t)
	ctx := context.Background()

	if _, err := fl.Steer(ctx, "hello", "pause", "", "Owner"); err != nil {
		t.Fatal(err)
	}
	if f.o.pause.paused() == "" {
		t.Fatal("pause did not stop the project")
	}
	if _, err := fl.Steer(ctx, "hello", "resume", "", "Owner"); err != nil {
		t.Fatal(err)
	}
	if f.o.pause.paused() != "" {
		t.Error("resume did not let the project carry on")
	}
}

// ticketStatus reads one task's state from the board.
func ticketStatus(t *testing.T, board blackboard.Board, id string) blackboard.Status {
	t.Helper()
	tickets, err := board.ListTickets()
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range tickets {
		if tk.ID == id {
			return tk.Status
		}
	}
	t.Fatalf("no ticket %s on the board", id)
	return ""
}

// The app's @ completion lists the project it names, and refuses one that is
// not running.
func TestProjectFilesListsTheNamedProject(t *testing.T) {
	fl, _ := controlFleet(t)

	files, err := fl.ProjectFiles(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, name := range files {
		if name == "README.md" {
			found = true
		}
	}
	if !found {
		t.Errorf("files = %v, want the project's README.md", files)
	}
	if _, err := fl.ProjectFiles(context.Background(), "ghost"); err == nil {
		t.Error("an unknown project was accepted")
	}
}

// A pass that was still running when a person cancelled must not bring the
// goal back to life: cancelled is final, whatever the pass wants to save.
func TestACancelledGoalCannotComeBackToLife(t *testing.T) {
	fl, f := controlFleet(t)
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "Build the shop", State: goalPlanned, Phase: phaseCancelled}))

	got := fl.runs[0].orch.setPhase(goalRecord{ID: "g1"}, phaseBuilding, "")

	if got.Phase != phaseCancelled {
		t.Errorf("phase = %q after a cancelled goal was set to building", got.Phase)
	}
	if rec, _ := newGoalLog(f.repo).find("g1"); rec.Phase != phaseCancelled {
		t.Errorf("saved phase = %q, want cancelled", rec.Phase)
	}
}

// A steer line names a goal by its own title. The match used task titles, so
// it fell through to the first goal on the board - the wrong one.
func TestPickGoalMatchesTheGoalTitle(t *testing.T) {
	fl, f := controlFleet(t,
		blackboard.Ticket{ID: "T-001", Title: "Add the cart", Role: "dev", Thread: "g1", Status: blackboard.StatusTodo, FileScope: []string{"cart.go"}},
		blackboard.Ticket{ID: "T-002", Title: "Fix the checkout", Role: "dev", Thread: "g2", Status: blackboard.StatusTodo, FileScope: []string{"checkout.go"}},
	)
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "Build the shop", State: goalPlanned, Phase: phaseBuilding}))
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g2", Title: "Repair the checkout", State: goalPlanned, Phase: phaseBuilding}))

	thread, title, ok := pickGoal(fl.runs[0].orch, "Repair the checkout", "cancel")
	if !ok || thread != "g2" || title != "Repair the checkout" {
		t.Errorf("picked %q (%q, found %v), want g2", thread, title, ok)
	}
}

// Skip and retry must refuse a task a worker is running: the worker's own
// write would undo them, and a retry would reset attempts mid-run.
func TestSkipAndRetryRefuseARunningTask(t *testing.T) {
	ticket := blackboard.Ticket{ID: "T-001", Title: "Add the cart", Role: "dev", Thread: "g1", Status: blackboard.StatusInProgress, FileScope: []string{"out.txt"}}
	fl, f := controlFleet(t, ticket)
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "billing", State: goalPlanned, Phase: phaseBuilding}))
	ctx := context.Background()

	for _, action := range []string{"skip", "retry"} {
		msg, err := fl.Steer(ctx, "hello", action, "T-001", "Owner")
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if !strings.Contains(msg, "running right now") {
			t.Errorf("%s said %q, want a refusal", action, msg)
		}
		if got := ticketStatus(t, f.board, "T-001"); got != blackboard.StatusInProgress {
			t.Errorf("after %s the task is %q, want it untouched", action, got)
		}
	}
}

// Talk never starts a goal, even when the model reads the line as a request
// for code: it says how to start it instead.
func TestTalkNeverStartsAGoal(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{"out.txt": "done\n"})
	service.chat = "ACTION: start_goal add a login page in internal/auth\nPlanning that now."

	f := newSwarmWith(t, agentRunRoster())
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	f.o.agents = harness.New()

	fl := chatFleet(t, f)
	result, err := fl.Talk(context.Background(), "hello", "we need a login page", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Handled || result.GoalID != "" || !strings.Contains(result.Answer, "Build") {
		t.Errorf("result = %+v, want handled, no goal, and a pointer to Build", result)
	}
	if goals, _ := newGoalLog(f.repo).list(); len(goals) != 0 {
		t.Errorf("talk started %d goal(s): %+v", len(goals), goals)
	}
}

// Build starts the goal exactly as typed, with no model deciding.
func TestBuildStartsTheGoalAsTyped(t *testing.T) {
	fl, f := controlFleet(t)

	result, err := fl.Build(context.Background(), "hello", "what if the footer had a link?", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	goals, _ := newGoalLog(f.repo).list()
	if result.GoalID == "" || len(goals) != 1 || goals[0].Text != "what if the footer had a link?" {
		t.Errorf("result = %+v goals = %+v, want one goal with the typed text", result, goals)
	}
}
