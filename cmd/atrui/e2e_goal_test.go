package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/connect"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/web"
)

// This is the whole promise in one test. A fresh project has a .env with a
// key and a SPEC.md, nothing else of Atrui's. The person types one sentence
// that mentions @SPEC.md. Atrui connects the key by itself, plans the goal into
// tasks, builds each one, runs the project's tests, commits, and describes all
// of it in plain words. Only the AgentRun service is a stand-in.
func TestAFreshProjectWithAKeyInDotEnvTurnsOneSentenceIntoACommit(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{
		"hello.go": "package hello\n\nfunc Greeting() string { return \"hello\" }\n",
	})
	service.plan = "NEW_TICKET: Add the greeting | hello.go"

	// The project: a Go module and a spec, committed. No Atrui files at all.
	f := newSwarmWith(t, agentRunRoster())
	repo := f.repo
	must(t, os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/hello\n\ngo 1.21\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(repo, "SPEC.md"), []byte("The greeting must say hello in lower case.\n"), 0o644))
	git(t, repo, "add", "go.mod", "SPEC.md")
	git(t, repo, "commit", "-q", "-m", "chore: add a module and a spec")

	// The person's only setup: a key in .env.
	must(t, os.WriteFile(filepath.Join(repo, ".env"),
		[]byte("AGENTRUN_BASE_URL="+service.srv.URL+"/v2\nAGENTRUN_KEY_1=key-1\n"), 0o600))
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	withValidator(t, func(connect.Kind, string) error { return nil })

	var out strings.Builder
	if autoConnect(context.Background(), repo, &out) != 1 {
		t.Fatalf("the key in .env was not connected:\n%s", out.String())
	}
	roster := filepath.Join(repo, "swarm", "seats.yaml")
	accounts, err := pool.Open(roster, pool.OpenOptions{DBPath: filepath.Join(t.TempDir(), "pool.db"), ResetBusy: true})
	must(t, err)
	t.Cleanup(func() { accounts.Close() })

	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })

	f.o.pool, f.o.accountMode, f.o.agents = accounts, true, harness.New()
	f.o.cfg.Bus, f.o.cfg.Project, f.o.cfg.Drain = events, "hello", false
	fl := &fleet{
		primary: &app{pool: accounts, dir: repo}, bus: events, dir: repo,
		runs: []*projectRun{{name: "hello", dir: repo, orch: f.o}},
	}

	ctx, stop := context.WithCancel(context.Background())
	fl.ctx = ctx
	finished := make(chan error, 1)
	go func() { finished <- f.o.Run(ctx) }()
	defer func() { stop(); <-finished }()

	// One typed sentence, with a file mentioned.
	answer, err := fl.Submit(ctx, "goal Add a greeting, as described in @SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "Planning") {
		t.Errorf("the screen's answer is %q", answer)
	}

	var done blackboard.Ticket
	waitFor(t, "the planned task to be built and merged", func() bool {
		for _, tk := range f.o.ticketList() {
			if tk.Status == blackboard.StatusDone {
				done = tk
				return true
			}
		}
		return false
	})

	// The plan came from the person's sentence and the attached file.
	service.mu.Lock()
	prompts := strings.Join(service.prompts, "\n")
	service.mu.Unlock()
	if !strings.Contains(prompts, "lower case") {
		t.Error("the planner never saw the contents of @SPEC.md")
	}
	if done.Title != "Add the greeting" || !strings.Contains(done.Description, "lower case") {
		t.Errorf("the task = %q with description %q; it should carry the spec", done.Title, done.Description)
	}
	if done.AcceptanceCmd != "go vet ./... && go test ./..." {
		t.Errorf("the task's check is %q, want the project's own tests", done.AcceptanceCmd)
	}

	// The work is a real commit on main.
	if got := git(t, repo, "show", "main:hello.go"); !strings.Contains(got, "Greeting") {
		t.Errorf("main does not hold the finished file:\n%s", got)
	}

	// And the screen tells the story in plain words.
	// The merge is announced a moment after the task is marked done.
	var status web.Status
	waitFor(t, "the commit to be announced", func() bool {
		status = web.Status{}
		fl.workspaceStatus(&status)
		return len(status.Threads) == 1 && len(status.Threads[0].Tasks) == 1 && status.Threads[0].Tasks[0].Commit != "" && status.Threads[0].State == "done"
	})
	if len(status.Threads) != 1 || status.Threads[0].State != "done" || len(status.Threads[0].Tasks) != 1 || status.Threads[0].Tasks[0].Commit == "" {
		t.Fatalf("threads = %+v", status.Threads)
	}
	feed := ""
	for _, line := range status.Activity {
		feed += line.Text + "\n"
	}
	for _, want := range []string{"Read SPEC.md", "Planned 1 task", "Building “Add the greeting”", "spent on “Add the greeting”", "Tests passed • Committed “Add the greeting”"} {
		if !strings.Contains(feed, want) {
			t.Errorf("the feed lacks %q:\n%s", want, feed)
		}
	}
	for _, noise := range []string{"agentrun_1", "run_1", "exit status", "TASKS.jsonl", "worktree"} {
		if strings.Contains(feed, noise) {
			t.Errorf("the feed shows internal noise %q:\n%s", noise, feed)
		}
	}
	if len(status.Providers) != 1 || status.Providers[0].Name != "AgentRun Cloud" {
		t.Errorf("providers = %+v", status.Providers)
	}
}
