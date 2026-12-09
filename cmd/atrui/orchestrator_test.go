package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

// ---- fakes ------------------------------------------------------------

// fakeAgent stands in for the Codex/Claude CLIs. The test decides, call by
// call, what the "agent" does inside its worktree.
type fakeAgent struct {
	mu    sync.Mutex
	calls []harness.Request
	// act runs on every call; n counts calls from 1.
	act func(n int, req harness.Request) (harness.Result, error)
	// ask answers questions put to the orchestrator; nil refuses them.
	ask       func(q harness.Question) (harness.Answer, error)
	questions []harness.Question
}

func (f *fakeAgent) Agents() []harness.Agent {
	return []harness.Agent{harness.AgentCodex, harness.AgentClaude}
}

func (f *fakeAgent) Ask(_ context.Context, q harness.Question) (harness.Answer, error) {
	f.mu.Lock()
	f.questions = append(f.questions, q)
	reply := f.ask
	f.mu.Unlock()
	if reply == nil {
		return harness.Answer{}, harness.ErrCannotAsk
	}
	return reply(q)
}

func (f *fakeAgent) ExecuteTicket(_ context.Context, req harness.Request) (harness.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	n := len(f.calls)
	f.mu.Unlock()
	return f.act(n, req)
}

func (f *fakeAgent) seatsUsed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, c := range f.calls {
		ids = append(ids, c.SeatID)
	}
	return ids
}

// writesFile is an agent that does its job: it creates one file.
func writesFile(name string) func(int, harness.Request) (harness.Result, error) {
	return func(_ int, req harness.Request) (harness.Result, error) {
		err := os.WriteFile(filepath.Join(req.WorkDir, name), []byte("done by "+req.SeatID+"\n"), 0o644)
		return harness.Result{Success: err == nil, Summary: "finished"}, err
	}
}

// fakeNotifier records alerts and lets the test play the human.
type fakeNotifier struct {
	mu      sync.Mutex
	alerts  []notify.Alert
	replies map[string]string
}

func (n *fakeNotifier) AlertHuman(_ context.Context, a notify.Alert) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.alerts = append(n.alerts, a)
	return fmt.Sprintf("alert-%d", len(n.alerts)), nil
}

func (n *fakeNotifier) PollReply(_ context.Context, id string) (*notify.Reply, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if text, ok := n.replies[id]; ok {
		return &notify.Reply{AlertID: id, Text: text}, nil
	}
	return nil, nil
}

func (n *fakeNotifier) reply(id, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.replies == nil {
		n.replies = map[string]string{}
	}
	n.replies[id] = text
}

func (n *fakeNotifier) alertsOf(kind notify.AlertKind) []notify.Alert {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []notify.Alert
	for _, a := range n.alerts {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// ---- fixture ----------------------------------------------------------

const testRoster = `seats:
  - { id: dev-01, role: dev, provider: codex, home: "SEATS/dev-01" }
  - { id: dev-02, role: dev, provider: codex, home: "SEATS/dev-02" }
  - { id: res-01, role: reserve, provider: codex, home: "SEATS/res-01" }
`

// swarmFixture is a real throw-away git project with real pool, board and
// worktree sandbox. Only the agent and the chat are fake.
type swarmFixture struct {
	t        *testing.T
	repo     string
	pool     pool.Pool
	board    blackboard.Board
	env      sandbox.Environment
	agent    *fakeAgent
	notifier *fakeNotifier
	o        *orchestrator
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newSwarm(t *testing.T, tickets ...blackboard.Ticket) *swarmFixture {
	t.Helper()
	return newSwarmWith(t, testRoster, tickets...)
}

// newSwarmWith builds the same fixture around any roster. The text SEATS in it
// stands for the folder that holds the seats' login folders.
func newSwarmWith(t *testing.T, rosterYAML string, tickets ...blackboard.Ticket) *swarmFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("acceptance commands in these tests use sh")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	// Ignore the machine's own git setup (hooks, signing, identity).
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	repo := filepath.Join(root, "project")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "config", "user.email", "test@example.com")
	git(t, repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "README.md")
	git(t, repo, "commit", "-q", "-m", "chore: initial commit")

	// The board and the seat roster live outside the repository, so they never
	// show up as changes to merge.
	var lines []string
	for _, tk := range tickets {
		if tk.Status == "" {
			tk.Status = blackboard.StatusTodo
		}
		data, _ := json.Marshal(tk)
		lines = append(lines, string(data))
	}
	tasks := filepath.Join(root, "TASKS.jsonl")
	roster := filepath.Join(root, "seats.yaml")
	must(t, os.WriteFile(tasks, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	must(t, os.WriteFile(roster, []byte(strings.ReplaceAll(rosterYAML, "SEATS", filepath.Join(root, "seats"))), 0o644))

	seats, err := pool.Open(roster, pool.OpenOptions{DBPath: filepath.Join(root, "pool.db"), ResetBusy: true})
	must(t, err)
	t.Cleanup(func() { seats.Close() })
	board, err := blackboard.OpenRepo(tasks, repo, "main")
	must(t, err)
	env, err := sandbox.NewWorktree(repo, filepath.Join(root, "worktrees"))
	must(t, err)

	f := &swarmFixture{t: t, repo: repo, pool: seats, board: board, env: env, agent: &fakeAgent{act: writesFile("out.txt")}, notifier: &fakeNotifier{}}
	f.o = &orchestrator{
		pool: seats, board: board, env: env, agents: f.agent, notifier: f.notifier,
		repo:        repo,
		accountMode: len(seats.ListAccounts()) > 0,
		cfg: orchestratorConfig{
			Workers: 1, Drain: true,
			PollInterval: 5 * time.Millisecond, ReplyPollInterval: 5 * time.Millisecond,
			Logf: t.Logf,
		}.withDefaults(),
	}
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func devTicket(id, scope string) blackboard.Ticket {
	return blackboard.Ticket{
		ID: id, Title: "Add " + id, Role: "dev", FileScope: []string{scope},
		AcceptanceCmd: "test -f out.txt",
	}
}

// run lets the orchestrator work until it has nothing left to do.
func (f *swarmFixture) run() {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must(f.t, f.o.Run(ctx))
}

func (f *swarmFixture) ticket(id string) blackboard.Ticket {
	f.t.Helper()
	all, err := f.board.ListTickets()
	must(f.t, err)
	for _, tk := range all {
		if tk.ID == id {
			return tk
		}
	}
	f.t.Fatalf("no ticket %s", id)
	return blackboard.Ticket{}
}

func (f *swarmFixture) seat(id string) pool.Seat {
	f.t.Helper()
	for _, s := range f.pool.ListSeats() {
		if s.ID == id {
			return s
		}
	}
	f.t.Fatalf("no seat %s", id)
	return pool.Seat{}
}

// ---- scenarios --------------------------------------------------------

func TestTicketIsWorkedMergedAndCleanedUp(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "out.txt")); err != nil {
		t.Errorf("the agent's file never reached main: %v", err)
	}
	if subject := git(t, f.repo, "log", "-1", "--format=%s"); subject != "feat(out): add T-1" {
		t.Errorf("main's latest commit is %q, want %q", subject, "feat(out): add T-1")
	}
	if left := f.env.ListEnvs(); len(left) != 0 {
		t.Errorf("worktrees left behind: %+v", left)
	}
	for _, s := range f.pool.ListSeats() {
		if s.State == pool.StateBusy {
			t.Errorf("seat %s is still busy after the run", s.ID)
		}
	}
	if len(f.notifier.alertsOf(notify.KindMilestone)) != 1 {
		t.Errorf("want one milestone alert when every ticket is done, got %+v", f.notifier.alerts)
	}
}

func TestRateLimitedSeatRestsAndTheTicketContinuesOnAnotherSeat(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			return harness.Result{RateLimited: true, RetryAfter: 2 * time.Hour, Summary: "429"}, nil
		}
		return writesFile("out.txt")(n, req)
	}

	start := time.Now()
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	used := f.agent.seatsUsed()
	if len(used) != 2 || used[0] == used[1] {
		t.Fatalf("seats used = %v, want two different seats", used)
	}
	resting := f.seat(used[0])
	if resting.State != pool.StateCooldown {
		t.Errorf("rate-limited seat %s is %s, want cooldown", resting.ID, resting.State)
	}
	if resting.CooldownUntil.Before(start.Add(time.Hour)) {
		t.Errorf("seat rests until %s, want about two hours (the provider's Retry-After)", resting.CooldownUntil)
	}
	if got := f.ticket("T-1"); got.Attempts != 1 {
		t.Errorf("a rate limit cost %d attempts, want 1 (it is not the ticket's fault)", got.Attempts)
	}
}

func TestTicketWaitsWhenEverySeatIsRateLimited(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{RateLimited: true, Summary: "429"}, nil
	}
	f.o.cfg.Drain = false // otherwise the loop would give up before seats recover

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		cooling := 0
		for _, s := range f.pool.ListSeats() {
			if s.State == pool.StateCooldown {
				cooling++
			}
		}
		if cooling == 3 { // both dev seats and the reserve are resting
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d seats are resting", cooling)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	must(t, <-done)

	if got := f.ticket("T-1"); got.Status != blackboard.StatusTodo {
		t.Errorf("ticket is %s, want it waiting in todo", got.Status)
	}
	if len(f.notifier.alertsOf(notify.KindTicketFailed)) != 0 {
		t.Error("a rate limit must never page a human")
	}
}

func TestThreeFailuresBlockTheTicketAndAskAHuman(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: false, Summary: "agent exited with code 1", Output: "compile error"}, nil
	}
	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusBlocked || got.Attempts != blackboard.MaxAttempts {
		t.Fatalf("ticket is %s after %d attempts, want blocked after %d", got.Status, got.Attempts, blackboard.MaxAttempts)
	}
	alerts := f.notifier.alertsOf(notify.KindTicketFailed)
	if len(alerts) != 1 || alerts[0].TicketID != "T-1" || !strings.Contains(alerts[0].Message, "compile error") {
		t.Errorf("alerts = %+v, want one alert for T-1 that includes the error", alerts)
	}
	if len(f.agent.calls) != blackboard.MaxAttempts {
		t.Errorf("agent ran %d times, want %d", len(f.agent.calls), blackboard.MaxAttempts)
	}
	if f.agent.calls[2].Prompt == f.agent.calls[0].Prompt {
		t.Error("a retry should tell the agent what went wrong last time")
	}
}

func TestHumanReplyingRetryUnblocksTheTicket(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	var healed bool
	var mu sync.Mutex
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		mu.Lock()
		ok := healed
		mu.Unlock()
		if ok {
			return writesFile("out.txt")(n, req)
		}
		return harness.Result{Summary: "broken"}, nil
	}
	f.o.cfg.Drain = false

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()

	waitFor(t, "the ticket to be blocked", func() bool { return f.ticket("T-1").Status == blackboard.StatusBlocked })
	waitFor(t, "the alert", func() bool { return len(f.notifier.alertsOf(notify.KindTicketFailed)) == 1 })

	mu.Lock()
	healed = true
	mu.Unlock()
	f.notifier.reply("alert-1", "please RETRY, I fixed the config")

	waitFor(t, "the ticket to finish", func() bool { return f.ticket("T-1").Status == blackboard.StatusDone })
	cancel()
	must(t, <-done)
}

func TestOtherRepliesLeaveTheTicketBlocked(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) { return harness.Result{Summary: "broken"}, nil }
	f.o.cfg.Drain = false

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()

	waitFor(t, "the alert", func() bool { return len(f.notifier.alertsOf(notify.KindTicketFailed)) == 1 })
	f.notifier.reply("alert-1", "leave it, I will look tomorrow")
	time.Sleep(100 * time.Millisecond) // several reply checks
	cancel()
	must(t, <-done)

	if got := f.ticket("T-1"); got.Status != blackboard.StatusBlocked {
		t.Errorf("ticket is %s, want it to stay blocked", got.Status)
	}
}

func TestEditingOutsideTheFileScopeFailsTheTicket(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	f.agent.act = writesFile("sneaky.txt") // not inside the ticket's scope
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusBlocked {
		t.Fatalf("ticket is %s, want blocked", got.Status)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "sneaky.txt")); err == nil {
		t.Error("an out-of-scope change reached main")
	}
}

func TestFailingAcceptanceCommandKeepsBrokenWorkOffMain(t *testing.T) {
	tk := devTicket("T-1", "out.txt")
	tk.AcceptanceCmd = "false"
	f := newSwarm(t, tk)
	before := git(t, f.repo, "rev-parse", "main")
	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusBlocked {
		t.Fatalf("ticket is %s, want blocked", got.Status)
	}
	if after := git(t, f.repo, "rev-parse", "main"); after != before {
		t.Errorf("main moved from %s to %s although the acceptance command failed", before, after)
	}
}

func TestTicketsRunInDependencyOrder(t *testing.T) {
	first := devTicket("T-1", "a.txt")
	first.AcceptanceCmd = "test -f a.txt"
	second := devTicket("T-2", "b.txt")
	second.AcceptanceCmd = "test -f b.txt"
	second.DependsOn = []string{"T-1"}

	f := newSwarm(t, second, first) // listed in the "wrong" order on purpose
	f.agent.act = func(_ int, req harness.Request) (harness.Result, error) {
		name := "a.txt"
		if req.TicketID == "T-2" {
			name = "b.txt"
		}
		return writesFile(name)(0, req)
	}
	f.run()

	var order []string
	for _, c := range f.agent.calls {
		order = append(order, c.TicketID)
	}
	if strings.Join(order, ",") != "T-1,T-2" {
		t.Errorf("tickets ran in order %v, want T-1 then T-2", order)
	}
}

func TestInterruptedTicketsReturnToTheQueueAndWorktreesAreRemoved(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "out.txt"))
	started := make(chan struct{})
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		close(started)
		time.Sleep(50 * time.Millisecond)
		return harness.Result{Summary: "killed"}, context.Canceled
	}
	f.o.cfg.Drain = false

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()
	<-started
	cancel() // like Ctrl-C while the agent is working
	must(t, <-done)

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusTodo {
		t.Errorf("ticket is %s, want it back in todo", got.Status)
	}
	if got.Attempts != 0 {
		t.Errorf("an interrupted run cost %d attempts, want 0", got.Attempts)
	}
	if left := f.env.ListEnvs(); len(left) != 0 {
		t.Errorf("worktrees left behind: %+v", left)
	}
	if s := f.seat("dev-01"); s.State == pool.StateBusy {
		t.Error("the seat was never released")
	}
}

func TestTicketsLeftInProgressByADeadRunAreRecovered(t *testing.T) {
	tk := devTicket("T-1", "out.txt")
	tk.Status = blackboard.StatusInProgress
	tk.Attempts = 1
	f := newSwarm(t, tk)
	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	if got.Attempts != 1 {
		t.Errorf("attempts = %d, want 1 (the dead run's attempt must not be counted twice)", got.Attempts)
	}
}

type destroyCheckEnv struct {
	sandbox.Environment
	onDestroyAll func()
}

func (e *destroyCheckEnv) DestroyAll(ctx context.Context) error {
	if e.onDestroyAll != nil {
		e.onDestroyAll()
	}
	return e.Environment.DestroyAll(ctx)
}

func TestShutdownWaitsForBackgroundBeforeDestroyAll(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	f.o.cfg.Drain = false
	f.o.cfg.Stage = "stage"
	f.o.cfg.FullCheck = "true"

	verifyStarted := make(chan struct{})
	var verifyOnce sync.Once
	var verifyDone atomic.Bool
	var destroyStarted atomic.Bool

	f.o.cfg.FullSuite = func(context.Context, string) (string, error) {
		verifyOnce.Do(func() { close(verifyStarted) })
		time.Sleep(40 * time.Millisecond)
		if destroyStarted.Load() {
			t.Error("background verifier was still running when DestroyAll started")
		}
		verifyDone.Store(true)
		return "", nil
	}
	f.o.env = &destroyCheckEnv{
		Environment: f.env,
		onDestroyAll: func() {
			destroyStarted.Store(true)
			if !verifyDone.Load() {
				t.Error("DestroyAll ran before background verifier finished")
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()

	<-verifyStarted
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !verifyDone.Load() || !destroyStarted.Load() {
		t.Fatalf("verifyDone=%v destroyStarted=%v, want both true", verifyDone.Load(), destroyStarted.Load())
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
