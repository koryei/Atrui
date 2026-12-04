package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/connect"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// A dispatched goal comes back with the id that the goal is saved under, so a
// caller (Remy.plus) can ask about it later.
func TestDispatchedGoalsReturnTheIdTheyAreSavedUnder(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{"hello.go": "package hello\n"})
	service.plan = "NEW_TICKET: Add the greeting | hello.go"
	f := newSwarmWith(t, agentRunRoster())
	repo := f.repo
	must(t, os.WriteFile(filepath.Join(repo, ".env"), []byte("AGENTRUN_BASE_URL="+service.srv.URL+"/v2\nAGENTRUN_KEY_1=key-1\n"), 0o600))
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	withValidator(t, func(connect.Kind, string) error { return nil })
	var out strings.Builder
	if autoConnect(context.Background(), repo, &out) != 1 {
		t.Fatalf("the key was not connected:\n%s", out.String())
	}
	accounts, err := pool.Open(filepath.Join(repo, "swarm", "seats.yaml"), pool.OpenOptions{DBPath: filepath.Join(t.TempDir(), "pool.db"), ResetBusy: true})
	must(t, err)
	t.Cleanup(func() { accounts.Close() })
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	f.o.pool, f.o.accountMode, f.o.agents = accounts, true, harness.New()
	f.o.cfg.Bus, f.o.cfg.Project = events, "hello"
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	fl := &fleet{primary: &app{pool: accounts, dir: repo}, bus: events, dir: repo, ctx: ctx,
		runs: []*projectRun{{name: "hello", dir: repo, orch: f.o}}}

	got, err := fl.DispatchGoal(ctx, "@hello Add a greeting", "Remy")
	if err != nil {
		t.Fatal(err)
	}
	if got.Project != "hello" || got.Title != "Add a greeting" || got.ID == "" {
		t.Fatalf("dispatched = %+v", got)
	}
	rec, ok := newGoalLog(repo).find(got.ID)
	if !ok || rec.By != "Remy" {
		t.Fatalf("the goal %q is not saved as Remy's: %+v", got.ID, rec)
	}
	// Let planning finish so nothing is still writing when the test ends.
	waitFor(t, "planning to finish", func() bool {
		rec, _ := newGoalLog(repo).find(got.ID)
		return rec.State != goalPlanning
	})

	if _, err := fl.DispatchGoal(ctx, "   ", "Remy"); err == nil {
		t.Error("an empty request was accepted")
	}
}
