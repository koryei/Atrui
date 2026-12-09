package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
)

// chatFleet is a daemon with one project, wired the way `atrui start` wires it,
// so the prompt bar is exercised through the same path a person's typing takes.
func chatFleet(t *testing.T, f *swarmFixture) *fleet {
	t.Helper()
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	f.o.cfg.Bus, f.o.cfg.Project = events, "hello"
	return &fleet{
		primary: &app{pool: f.pool, board: f.board, env: f.env, dir: f.repo},
		bus:     events,
		dir:     f.repo,
		runs:    []*projectRun{{name: "hello", dir: f.repo, orch: f.o}},
	}
}

// The whole promise of the prompt bar in one test: a question is answered and
// starts nothing. With only AgentRun connected the answer comes from the live
// snapshot without paying for a run, because one question there holds a dollar
// against the day's budget and answers in minutes.
//
// Only the AgentRun service is a stand-in.
func TestThePromptBarTalksInsteadOfStartingGoals(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{"out.txt": "done\n"})

	f := newSwarmWith(t, agentRunRoster())
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	f.o.agents = harness.New() // the real adapter, talking to the fake service

	fl := chatFleet(t, f)
	ctx := context.Background()

	// A question is answered, and no goal is created.
	answer, err := fl.Submit(ctx, "say what's happening?")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "Nothing is running yet") {
		t.Errorf("the answer is %q, want the snapshot's own words", answer)
	}
	if goals, _ := newGoalLog(f.repo).list(); len(goals) != 0 {
		t.Errorf("a question started %d goal(s): %+v", len(goals), goals)
	}

	// A status question is answered for free: no run was started, so nothing
	// was held against the day's budget.
	if len(service.prompts) != 0 {
		t.Errorf("a status question started %d paid run(s)", len(service.prompts))
	}
}

// A request to build something starts a goal, and the goal is the model's
// wording rather than the sentence of chat that asked for it.
func TestARequestToBuildStartsTheModelsGoal(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{"out.txt": "done\n"})
	service.chat = "ACTION: start_goal add a login page in internal/auth\nPlanning that now."
	service.plan = "NEW_TICKET: Add the login form | out.txt"

	f := newSwarmWith(t, agentRunRoster())
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	f.o.agents = harness.New()

	fl := chatFleet(t, f)
	ctx := context.Background()

	answer, err := fl.Submit(ctx, "say we need a login page")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "Planning") {
		t.Errorf("the answer is %q", answer)
	}

	goals, err := newGoalLog(f.repo).list()
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 1 {
		t.Fatalf("got %d goals, want 1", len(goals))
	}
	if goals[0].Text != "add a login page in internal/auth" {
		t.Errorf("the goal is %q, want the model's wording", goals[0].Text)
	}

	// The model was told what is happening, not just what was typed.
	if len(service.prompts) == 0 {
		t.Fatal("the model was never asked")
	}
	asked := service.prompts[len(service.prompts)-1]
	for _, want := range []string{"Where things stand", "we need a login page"} {
		if !strings.Contains(asked, want) {
			t.Errorf("the model was not told %q:\n%s", want, asked)
		}
	}
}

// With no provider connected the rules answer, so the prompt bar still works
// before anything is set up.
func TestThePromptBarWorksWithNoProvider(t *testing.T) {
	f := newSwarmWith(t, agentRunRoster())
	fl := chatFleet(t, f)

	answer, err := fl.Submit(context.Background(), "say what's happening?")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "Nothing is running") {
		t.Errorf("the offline answer is %q", answer)
	}
	if goals, _ := newGoalLog(f.repo).list(); len(goals) != 0 {
		t.Errorf("a question started %d goal(s)", len(goals))
	}
}
