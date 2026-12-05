package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

// recordingRunner runs git for real but pretends to be the gh program,
// remembering what it was asked, so no pull request is ever opened.
type recordingRunner struct {
	mu  sync.Mutex
	gh  [][]string
	dir string
}

func (r *recordingRunner) run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if name == "gh" {
		r.mu.Lock()
		r.gh = append(r.gh, args)
		r.mu.Unlock()
		return "https://example.invalid/pull/1\n", nil
	}
	return execRunner(ctx, dir, name, args...)
}

// ownFileTicket is a ticket whose agent writes a file named after the ticket.
func ownFileTicket(id string) blackboard.Ticket {
	return blackboard.Ticket{ID: id, Title: "Add " + id, Role: "dev", FileScope: []string{id + ".txt"}, AcceptanceCmd: "test -f " + id + ".txt"}
}

// writesOwnFile is the agent that does that job.
func writesOwnFile(_ int, req harness.Request) (harness.Result, error) {
	err := os.WriteFile(filepath.Join(req.WorkDir, req.TicketID+".txt"), []byte("done\n"), 0o644)
	return harness.Result{Success: err == nil}, err
}

func twoTickets() []blackboard.Ticket {
	return []blackboard.Ticket{ownFileTicket("T-1"), ownFileTicket("T-2")}
}

func TestTicketsLandOnStagePushAndPromoteByPullRequest(t *testing.T) {
	f := newSwarm(t, twoTickets()...)
	f.agent.act = writesOwnFile
	remote := filepath.Join(t.TempDir(), "origin.git")
	git(t, f.repo, "init", "-q", "--bare", "-b", "main", remote)
	git(t, f.repo, "remote", "add", "origin", remote)
	mainBefore := git(t, f.repo, "rev-parse", "main")

	gh := &recordingRunner{}
	f.o.repo = f.repo
	f.o.cfg.Run = gh.run
	f.o.cfg.Stage, f.o.cfg.Remote, f.o.cfg.PromoteEvery = "stage", "origin", 2
	f.run()

	if got := git(t, f.repo, "rev-parse", "main"); got != mainBefore {
		t.Error("main moved; finished work must only land on stage")
	}
	if n := git(t, f.repo, "rev-list", "--count", "main..stage"); n != "2" {
		t.Errorf("stage is %s commits ahead of main, want 2", n)
	}
	if got := git(t, remote, "rev-parse", "stage"); got != git(t, f.repo, "rev-parse", "stage") {
		t.Error("stage was not pushed to the remote")
	}
	if len(gh.gh) != 1 || gh.gh[0][0] != "pr" || gh.gh[0][1] != "create" {
		t.Fatalf("gh calls = %v, want exactly one pr create", gh.gh)
	}
	for _, args := range gh.gh {
		if strings.Contains(strings.Join(args, " "), "merge") {
			t.Error("a pull request was merged although promote mode is pr")
		}
	}
}

func TestPromoteModeMergeMergesThePullRequest(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	remote := filepath.Join(t.TempDir(), "origin.git")
	git(t, f.repo, "init", "-q", "--bare", "-b", "main", remote)
	git(t, f.repo, "remote", "add", "origin", remote)
	gh := &recordingRunner{}
	f.o.repo, f.o.cfg.Run = f.repo, gh.run
	f.o.cfg.Stage, f.o.cfg.Remote, f.o.cfg.PromoteEvery, f.o.cfg.PromoteMode = "stage", "origin", 1, "merge"
	f.run()
	if len(gh.gh) != 2 || gh.gh[1][1] != "merge" {
		t.Fatalf("gh calls = %v, want pr create then pr merge", gh.gh)
	}
}

func TestStubbedWorkNeverReachesTheBoardAsDone(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = func(_ int, req harness.Request) (harness.Result, error) {
		err := os.WriteFile(filepath.Join(req.WorkDir, "T-1.txt"), []byte("// TODO finish this\n"), 0o644)
		return harness.Result{Success: err == nil}, err
	}
	f.run()
	got := f.ticket("T-1")
	if got.Status == blackboard.StatusDone || !strings.Contains(got.Note, "blocker") {
		t.Fatalf("a stub must be refused as an unresolved blocker: %+v", got)
	}
}

func TestAnUnfixedFailedCheckBlocksTheMerge(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = func(_ int, req harness.Request) (harness.Result, error) {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "T-1.txt"), []byte("x\n"), 0o644)
		return harness.Result{Success: true, FailedCheck: "go test failed with exit 1"}, nil
	}
	f.run()
	got := f.ticket("T-1")
	if got.Status == blackboard.StatusDone || !strings.Contains(got.Note, "blocker") {
		t.Fatalf("work with an unfixed failed check must be refused: %+v", got)
	}
}

func TestAgentsLearnWhoTheyAreFromTheirEnvironment(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	f.o.cfg.Project, f.o.cfg.SocketPath = "demo", "/tmp/x.sock"
	f.run()
	env := strings.Join(f.agent.calls[0].Env, " ")
	for _, want := range []string{"ATRUI_TICKET=T-1", "ATRUI_PROJECT=demo", "ATRUI_SOCK=/tmp/x.sock"} {
		if !strings.Contains(env, want) {
			t.Errorf("agent environment %q lacks %s", env, want)
		}
	}
}

// Normal first-try tickets (build, ui, docs, test) go to Particle-1. Complex
// and architecture tickets, and any ticket whose first try failed, go to GPT-6.2
// Sol. GPT-6.2 Astra is kept for moonshot projects and third tries.
func TestRoutingStartsOnParticleAndEscalatesToSolThenAstra(t *testing.T) {
	o := &orchestrator{cfg: orchestratorConfig{pass7: pass7{Project: "demo", Tiered: true}}}
	tierOf := func(ticket blackboard.Ticket) pool.Tier { return o.routeFor(ticket).Tier() }

	for _, role := range []string{"dev", "build", "ui", "design", "docs", "test", "qa"} {
		if got := tierOf(blackboard.Ticket{ID: "T-1", Role: role}); got != pool.TierVolume {
			t.Errorf("a first-try %q ticket goes to %s, want %s (Particle-1)", role, got, pool.TierVolume)
		}
	}
	if r := o.routeFor(blackboard.Ticket{ID: "T-1", Role: "dev"}); r.TicketID != "demo/T-1" {
		t.Errorf("ledger ticket id = %q, want demo/T-1", r.TicketID)
	}

	escalations := []struct {
		name   string
		ticket blackboard.Ticket
		want   pool.Tier
	}{
		{"a complex ticket", blackboard.Ticket{Role: "dev", Complex: true}, pool.TierBrain},
		{"an architecture ticket", blackboard.Ticket{Role: "arch"}, pool.TierBrain},
		{"a ticket on its second try", blackboard.Ticket{Role: "dev", Attempts: 1}, pool.TierBrain},
		{"a ticket on its third try", blackboard.Ticket{Role: "dev", Attempts: 2}, pool.TierAstra},
	}
	for _, c := range escalations {
		if got := tierOf(c.ticket); got != c.want {
			t.Errorf("%s goes to %s, want %s", c.name, got, c.want)
		}
	}

	// Moonshot projects get Astra for their complex work, never for simple work.
	o.cfg.Moonshot = true
	if got := tierOf(blackboard.Ticket{Role: "dev", Complex: true}); got != pool.TierAstra {
		t.Errorf("moonshot complex work goes to %s, want %s", got, pool.TierAstra)
	}
	if got := tierOf(blackboard.Ticket{Role: "dev"}); got != pool.TierVolume {
		t.Errorf("moonshot simple work goes to %s, want %s", got, pool.TierVolume)
	}
}

func TestReasoningRisesWithComplexityAndRetries(t *testing.T) {
	o := &orchestrator{cfg: orchestratorConfig{pass7: pass7{Project: "demo", Tiered: true}}}
	if got := o.reasoningFor(blackboard.Ticket{Role: "dev", Complex: true}); got != "high" {
		t.Errorf("complex reasoning = %q", got)
	}
	if got := o.reasoningFor(blackboard.Ticket{Role: "dev"}); got != "medium" {
		t.Errorf("simple reasoning = %q", got)
	}
	if got := o.reasoningFor(blackboard.Ticket{Role: "dev", Attempts: 1}); got != "high" {
		t.Errorf("retry reasoning = %q", got)
	}
}

func TestCacheKeyIsStablePerPackage(t *testing.T) {
	o := &orchestrator{cfg: orchestratorConfig{pass7: pass7{Project: "demo", SystemPrefix: "x"}}}
	a := o.cacheKeyFor(blackboard.Ticket{FileScope: []string{"internal/pool/impl_a.go", "internal/pool/impl_b.go"}})
	b := o.cacheKeyFor(blackboard.Ticket{FileScope: []string{"internal/pool/other.go"}})
	if a != "atrui/demo/internal/pool" || a != b {
		t.Errorf("keys %q and %q should both name the package", a, b)
	}
	o.cfg.SystemPrefix = ""
	if got := o.cacheKeyFor(blackboard.Ticket{}); got != "" {
		t.Errorf("no prefix, no cache key; got %q", got)
	}
}

func TestMilestoneWritesAPortfolio(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	f.o.repo = f.repo
	f.run()
	must(t, f.o.writePortfolio(time.Now()))
	data, err := os.ReadFile(filepath.Join(f.repo, portfolioFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "T-1: Add T-1 (passed `test -f T-1.txt`)") {
		t.Errorf("portfolio:\n%s", data)
	}
}

// ---- the daemon over a real socket -------------------------------------

func startDaemon(t *testing.T, f *swarmFixture) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ab")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	events, err := bus.Open(filepath.Join(dir, "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	f.o.cfg.Bus = events

	d := newDaemon(events)
	d.add(&projectRun{name: "demo", dir: f.repo, orch: f.o})
	srv, err := bus.Listen(filepath.Join(dir, "run.sock"))
	must(t, err)
	d.register(srv)
	ctx, cancel := context.WithCancel(context.Background())
	go srv.Serve(ctx)
	t.Cleanup(func() { cancel(); srv.Close() })
	return srv.Path()
}

func call(t *testing.T, sock string, req bus.Request) bus.Reply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	reply, err := bus.Call(ctx, sock, req)
	must(t, err)
	return reply
}

func TestDaemonAnswersEmitAndLockAndDone(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "a.txt"), devTicket("T-2", "b.txt"))
	f.o.repo = f.repo
	sock := startDaemon(t, f)

	if r := call(t, sock, bus.Request{Op: "emit", Project: "demo", Args: []string{"note", "hello"}}); !r.OK {
		t.Fatalf("emit: %s", r.Error)
	}
	evs, _ := f.o.cfg.Bus.Query(bus.Filter{Types: []string{"note"}})
	if len(evs) != 1 || evs[0].Message != "hello" {
		t.Errorf("events = %+v", evs)
	}

	// Give T-1 a workspace, as a running ticket would have.
	if _, err := f.env.CreateEnv(context.Background(), sandboxSpec("T-1", "a.txt")); err != nil {
		t.Fatal(err)
	}
	if r := call(t, sock, bus.Request{Op: "lock", Project: "demo", Ticket: "T-2", Args: []string{"a.txt"}}); r.OK || !strings.Contains(r.Error, "T-1") {
		t.Errorf("lock on a held file = %+v, want an error naming T-1", r)
	}
	if r := call(t, sock, bus.Request{Op: "lock", Project: "demo", Ticket: "T-1", Args: []string{"a.txt"}}); !r.OK {
		t.Errorf("your own file is not a conflict: %s", r.Error)
	}
	if r := call(t, sock, bus.Request{Op: "lock", Project: "demo", Args: []string{"free.txt"}}); !r.OK {
		t.Errorf("a free file: %s", r.Error)
	}

	long := strings.Repeat("word ", 13)
	if r := call(t, sock, bus.Request{Op: "done", Project: "demo", Ticket: "T-1", Params: map[string]string{"msg": long}}); r.OK {
		t.Error("a 13-word summary should be refused")
	}
	// The acceptance command (test -f out.txt) fails until the file exists.
	if r := call(t, sock, bus.Request{Op: "done", Project: "demo", Ticket: "T-1", Params: map[string]string{"msg": "add a"}}); r.OK {
		t.Error("done should fail while the acceptance command fails")
	}
	env := f.o.env.ListEnvs()[0]
	must(t, os.WriteFile(filepath.Join(env.Path, "out.txt"), nil, 0o644))
	if r := call(t, sock, bus.Request{Op: "done", Project: "demo", Ticket: "T-1", Params: map[string]string{"msg": "add a"}}); !r.OK {
		t.Fatalf("done: %s", r.Error)
	}
	if got := f.o.messageFor(blackboard.Ticket{ID: "T-1"}); got != "add a" {
		t.Errorf("commit message = %q, want the agent's own", got)
	}
}

func TestDaemonRefusesAnUnknownProject(t *testing.T) {
	f := newSwarm(t)
	sock := startDaemon(t, f)
	if r := call(t, sock, bus.Request{Op: "emit", Project: "nope", Args: []string{"note"}}); !r.OK {
		// emit does not need a project; this documents that.
		t.Logf("emit: %s", r.Error)
	}
	if r := call(t, sock, bus.Request{Op: "lock", Project: "nope", Args: []string{"x"}}); r.OK {
		t.Error("lock for an unknown project must fail")
	}
}

func TestPingWithoutAnAccountSaysSoAtOnce(t *testing.T) {
	f := newSwarm(t) // seats only: no API account can answer
	sock := startDaemon(t, f)
	r := call(t, sock, bus.Request{Op: "ping", Project: "demo", Ticket: "T-1", Params: map[string]string{"ask": "which name?"}})
	if r.OK || !strings.Contains(r.Error, "best guess") {
		t.Errorf("ping = %+v, want an immediate clear refusal", r)
	}
}

func TestAnswerLinesAskingForTicketsAreQueued(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "a.txt"))
	out, queued := f.o.applyAnswer("T-1", "", ticketDefaults{}, "Use the shared type.\nNEW_TICKET: Define Store | internal/x/interface.go, internal/x/types.go")
	if !strings.Contains(out, "queued prerequisite ticket") || strings.Contains(out, "NEW_TICKET") || len(queued) != 1 {
		t.Errorf("answer = %q, queued = %v", out, queued)
	}
	var added *blackboard.Ticket
	for _, tk := range f.o.ticketList() {
		if strings.HasPrefix(tk.ID, "T-1-") {
			added = &tk
		}
	}
	if added == nil || len(added.FileScope) != 2 || added.Title != "Define Store" {
		t.Fatalf("queued ticket = %+v", added)
	}
}

func TestCommandLineWithoutADaemonExplainsItself(t *testing.T) {
	t.Setenv("ATRUI_SOCK", "/tmp/atrui-no-such-daemon.sock")
	var out, errOut strings.Builder
	if code := run([]string{"lock", "x.go"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "not running") {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
	if code := run([]string{"ping", "--ask", "q"}, &out, &errOut); code != 1 {
		t.Errorf("ping without a daemon: code %d", code)
	}
}

func TestContractFallsBackToReadingFilesWithoutADaemon(t *testing.T) {
	t.Setenv("ATRUI_SOCK", "/tmp/atrui-no-such-daemon.sock")
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "internal", "pool"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "internal", "pool", "interface.go"),
		[]byte("package pool\n\n// Seat is a seat.\ntype Seat struct{}\n\nfunc hidden() {}\n"), 0o644))
	var out, errOut strings.Builder
	if code := run([]string{"contract", "--dir", dir, "pool"}, &out, &errOut); code != 0 {
		t.Fatalf("code %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "type Seat struct") || strings.Contains(out.String(), "hidden") {
		t.Errorf("contract output:\n%s", out.String())
	}
}

func TestProjectCommandsUseTheRegistry(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	proj := t.TempDir()
	var out, errOut strings.Builder
	if code := run([]string{"project", "add", proj, "--daily-budget", "20", "--mode", "moonshot", "--name", "demo"}, &out, &errOut); code != 0 {
		t.Fatalf("add: %d %s", code, errOut.String())
	}
	out.Reset()
	run([]string{"project", "list"}, &out, &errOut)
	if !strings.Contains(out.String(), "demo") || !strings.Contains(out.String(), "moonshot") || !strings.Contains(out.String(), "20.00") {
		t.Errorf("list:\n%s", out.String())
	}
	if code := run([]string{"project", "remove", "demo"}, &out, &errOut); code != 0 {
		t.Fatalf("remove: %d", code)
	}
	if code := run([]string{"project", "remove", "demo"}, &out, &errOut); code != 1 {
		t.Errorf("removing twice: code %d, want 1", code)
	}
}

func TestBareAtruiOffATerminalStillPrintsUsage(t *testing.T) {
	var out, errOut strings.Builder
	if code := run(nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "Usage") {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

func sandboxSpec(id string, scope ...string) sandbox.Spec {
	return sandbox.Spec{TicketID: id, FileScope: scope}
}
