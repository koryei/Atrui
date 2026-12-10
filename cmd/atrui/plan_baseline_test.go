package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/harness"
)

// planFixture is a project whose test command is made by testCmd (given the path
// of a marker file the command may create), a planner that answers with one task
// and reports what the board looked like when it was asked, and one goal already
// started.
type planFixture struct {
	f      *swarmFixture
	marker string
	asked  chan plannerCall
}

// plannerCall is what the fixture saw at the moment the planner was asked.
type plannerCall struct {
	testsDone bool // had the project's tests finished?
	queued    int  // how many tasks were on the board?
}

// planRoster has an account whose cheap tier is a "particle" model, which is
// what the planner asks for.
const planRoster = `
accounts:
  - id: plan_1
    provider_type: openai_compatible
    base_url: https://plan.example.test/v1
    api_key_env: PLAN_KEY
    tiers:
      tier1_particle: { model: particle-1, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:  { model: brain-1,  prices: { input_per_mtok: 5, output_per_mtok: 10 } }
    priority: 1
    max_concurrent: 2
    daily_budget_usd: 1
    total_budget_usd: 10
`

// plannerAsked waits for the planner's question, or fails the test: a plan that
// never asks would otherwise leave the test hanging.
func (p *planFixture) plannerAsked(t *testing.T) plannerCall {
	t.Helper()
	select {
	case call := <-p.asked:
		return call
	case <-time.After(10 * time.Second):
		t.Fatal("the planner was never asked")
		return plannerCall{}
	}
}

func startPlan(t *testing.T, testCmd func(marker string) string) *planFixture {
	t.Helper()
	t.Setenv("PLAN_KEY", "key-plan")
	p := &planFixture{f: newSwarmWith(t, planRoster), marker: filepath.Join(t.TempDir(), "tests-finished"), asked: make(chan plannerCall, 1)}
	must(t, os.MkdirAll(filepath.Join(p.f.repo, ".atrui"), 0o755))
	must(t, os.WriteFile(filepath.Join(p.f.repo, ".atrui", "test-cmd"), []byte(testCmd(p.marker)), 0o644))

	p.f.agent.ask = func(harness.Question) (harness.Answer, error) {
		_, err := os.Stat(p.marker)
		p.asked <- plannerCall{testsDone: err == nil, queued: len(p.f.o.ticketList())}
		return harness.Answer{Text: "NEW_TICKET: Add the report | report.txt"}, nil
	}
	fl := &fleet{primary: &app{pool: p.f.pool, dir: p.f.repo}, dir: p.f.repo,
		runs: []*projectRun{{name: "demo", dir: p.f.repo, orch: p.f.o}}}
	fl.ctx = context.Background()
	if _, err := fl.startGoal("", "Add a report", ""); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *planFixture) goalState(t *testing.T) string {
	t.Helper()
	list, err := newGoalLog(p.f.repo).list()
	must(t, err)
	if len(list) == 0 {
		return ""
	}
	return list[0].State
}

// The planner is a paid run, so it is asked only once the project's own tests
// have passed, and no task reaches the board before the plan that names it.
func TestTheGoalIsPlannedOnlyAfterTheTestsPass(t *testing.T) {
	p := startPlan(t, func(marker string) string { return "sleep 1; touch " + marker })

	call := p.plannerAsked(t)
	if !call.testsDone {
		t.Error("the planner was asked before the project's tests had passed")
	}
	if call.queued != 0 {
		t.Errorf("%d task(s) were on the board before the goal was planned", call.queued)
	}

	waitFor(t, "the goal to be planned", func() bool { return p.goalState(t) == goalPlanned })
	if _, err := os.Stat(p.marker); err != nil {
		t.Error("the goal was called planned before the tests finished")
	}
	if n := len(p.f.o.ticketList()); n != 1 {
		t.Errorf("%d task(s) queued after the tests passed, want 1", n)
	}
}
