package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/lessons"
)

// verifyFixture is a project with a bare remote and a stage branch that already
// holds one commit per name in files, each tied to the task of the same name
// the way Atrui's own merges are (an Atrui-Ticket line in the message).
type verifyFixture struct {
	f      *swarmFixture
	remote string
	shas   []string

	mu    sync.Mutex
	calls []string // the commits the fake full suite was run on
	// pushedBefore notes every run that happened after stage already existed on
	// the remote, which would mean something was pushed before it was verified.
	pushedBefore int
}

func newVerifyFixture(t *testing.T, files ...string) *verifyFixture {
	t.Helper()
	tickets := make([]blackboard.Ticket, len(files))
	for i, name := range files {
		tickets[i] = ownFileTicket(strings.TrimSuffix(name, ".txt"))
	}
	f := newSwarm(t, tickets...)
	v := &verifyFixture{f: f, remote: filepath.Join(t.TempDir(), "origin.git")}
	git(t, f.repo, "init", "-q", "--bare", "-b", "main", v.remote)
	git(t, f.repo, "remote", "add", "origin", v.remote)

	git(t, f.repo, "switch", "-q", "-c", "stage")
	for _, name := range files {
		id := strings.TrimSuffix(name, ".txt")
		must(t, os.WriteFile(filepath.Join(f.repo, name), []byte("work\n"), 0o644))
		git(t, f.repo, "add", name)
		git(t, f.repo, "commit", "-q", "-m", "feat: add "+id, "-m", "Atrui-Ticket: "+id)
		v.shas = append(v.shas, git(t, f.repo, "rev-parse", "HEAD"))
		must(t, f.board.MarkStatus(id, blackboard.StatusDone, "merged"))
	}
	git(t, f.repo, "switch", "-q", "main")

	f.o.repo = f.repo
	f.o.cfg.Stage, f.o.cfg.Remote, f.o.cfg.FullCheck = "stage", "origin", "full tests"
	// A run that undoes a commit asks for another one in the background. The test
	// must not end while it is still going, or it would write to a finished test.
	t.Cleanup(func() {
		waitFor(t, "the background verification to finish", func() bool {
			f.o.verifier.mu.Lock()
			defer f.o.verifier.mu.Unlock()
			return !f.o.verifier.running
		})
	})
	return v
}

// suite makes the fake full test run: it fails on any commit whose files include badFile.
func (v *verifyFixture) suite(badFile string) {
	v.f.o.cfg.FullSuite = func(_ context.Context, sha string) (string, error) {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.calls = append(v.calls, sha)
		if exec := git(v.f.t, v.remote, "branch", "--list", "stage"); strings.TrimSpace(exec) != "" {
			// stage reached the remote before this run ended; the last passing run is the push itself
			v.pushedBefore++
		}
		if badFile != "" && strings.Contains(git(v.f.t, v.f.repo, "ls-tree", "-r", "--name-only", sha), badFile) {
			return "--- FAIL: TestSomethingElse\n    expected 1, got 2\nFAIL", fmt.Errorf("exit status 1")
		}
		return "", nil
	}
}

func (v *verifyFixture) remoteStage() string {
	out, err := execRunner(context.Background(), v.remote, "git", "rev-parse", "--verify", "--quiet", "refs/heads/stage")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func TestStageIsPushedOnlyAfterTheFullSuitePasses(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt", "T-2.txt")
	v.suite("")

	v.f.o.verifyOnce(context.Background())

	if got, want := v.remoteStage(), v.shas[1]; got != want {
		t.Errorf("remote stage = %q, want the verified tip %q", got, want)
	}
	if len(v.calls) != 1 || v.calls[0] != v.shas[1] || v.pushedBefore != 0 {
		t.Errorf("the suite ran on %v (pushed before it ran: %d), want one run on the tip", v.calls, v.pushedBefore)
	}
}

// One bad commit among several: it is found by halving, undone alone, its task
// goes back on the queue, nothing bad is pushed, and the rest is verified and pushed.
func TestACommitThatBreaksTheFullSuiteIsUndoneAndItsTaskSentBack(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt", "T-2.txt", "T-3.txt", "T-4.txt")
	v.suite("T-3.txt")

	v.f.o.verifyOnce(context.Background())

	waitFor(t, "the remaining work to be verified and pushed", func() bool { return v.remoteStage() != "" })
	files := git(t, v.f.repo, "ls-tree", "-r", "--name-only", "stage")
	for _, want := range []string{"T-1.txt", "T-2.txt", "T-4.txt"} {
		if !strings.Contains(files, want) {
			t.Errorf("good work %s was lost from stage:\n%s", want, files)
		}
	}
	if strings.Contains(files, "T-3.txt") {
		t.Errorf("the bad commit was not undone:\n%s", files)
	}
	if strings.Contains(git(t, v.remote, "ls-tree", "-r", "--name-only", "stage"), "T-3.txt") {
		t.Error("the bad commit reached the remote")
	}
	if got := v.f.ticket("T-3"); got.Status != blackboard.StatusTodo || !strings.Contains(got.Note, "full tests fail") {
		t.Errorf("T-3 is %s with note %q, want it back on the queue with the reason", got.Status, got.Note)
	}
	if got := v.f.ticket("T-2"); got.Status != blackboard.StatusDone {
		t.Errorf("T-2 is %s, but only T-3 was at fault", got.Status)
	}
	if v.pushedBefore != 0 {
		t.Errorf("stage was pushed before the suite passed (%d runs saw it on the remote)", v.pushedBefore)
	}
	if len(v.f.notifier.alerts) == 0 {
		t.Error("a person should be told a commit was undone")
	}
	list, _ := lessonsOf(v.f)
	if len(list) != 1 || !strings.Contains(list[0].What, "TestSomethingElse") || list[0].Task != "Add T-3" {
		t.Errorf("lessons = %+v, want one about the failing test", list)
	}
}

// A task that keeps breaking the suite does not loop: its tries are used up.
func TestATaskThatKeepsBreakingTheSuiteIsBlockedAfterItsLastTry(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt")
	v.suite("T-1.txt")
	for i := 0; i < blackboard.MaxAttempts; i++ { // each claim counts a try
		must(t, v.f.board.MarkStatus("T-1", blackboard.StatusInProgress, "started"))
	}

	v.f.o.verifyOnce(context.Background())

	if got := v.f.ticket("T-1"); got.Status != blackboard.StatusBlocked {
		t.Errorf("T-1 is %s, want blocked after its last try", got.Status)
	}
}

func TestACommitThatCannotBeUndoneIsReportedAndNothingIsPushed(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt", "T-2.txt")
	v.suite("T-1.txt")
	// A later commit that changes the same file, so undoing T-1 cannot be clean.
	git(t, v.f.repo, "switch", "-q", "stage")
	must(t, os.WriteFile(filepath.Join(v.f.repo, "T-1.txt"), []byte("changed again\n"), 0o644))
	git(t, v.f.repo, "commit", "-q", "-am", "feat: build on T-1", "-m", "Atrui-Ticket: T-2")
	git(t, v.f.repo, "switch", "-q", "main")

	v.f.o.verifyOnce(context.Background())

	if v.remoteStage() != "" {
		t.Error("work that fails the full suite was pushed")
	}
	if len(v.f.notifier.alerts) == 0 {
		t.Error("a person should be told the failure could not be undone")
	}
}

func lessonsOf(f *swarmFixture) ([]lessons.Lesson, error) { return lessons.Open(f.repo).List() }

// The real run: a checkout of the project at the commit, kept between runs, with
// the project's own command run inside it.
func TestTheRealSuiteRunsInAKeptCheckoutOfTheCommit(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt", "T-2.txt")
	v.f.o.cfg.FullSetup = "echo setup > setup-ran.txt"
	v.f.o.cfg.FullCheck = "test -f T-2.txt"

	v.f.o.verifyOnce(context.Background())

	if got := v.remoteStage(); got != v.shas[1] {
		t.Fatalf("the project's own check passed on the tip, but stage on the remote is %q, want %q", got, v.shas[1])
	}
	checkout := filepath.Join(v.f.repo, ".atrui", "verify")
	if _, err := os.Stat(filepath.Join(checkout, "setup-ran.txt")); err != nil {
		t.Errorf("the setup step did not run in the checkout: %v", err)
	}

	// An earlier commit lacks T-2.txt, so the same command must fail there, in the same checkout.
	if _, err := v.f.o.fullSuiteAt(context.Background(), v.shas[0]); err == nil {
		t.Error("the check passed on a commit that lacks the file it looks for")
	}
	if head := git(t, checkout, "rev-parse", "HEAD"); head != v.shas[0] {
		t.Errorf("the kept checkout is on %s, want the commit just checked, %s", head, v.shas[0])
	}
}

func TestTheRealSuiteFailingKeepsStageOffTheRemote(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt")
	v.f.o.cfg.FullCheck = "echo 'FAIL: it broke' >&2; exit 1"

	v.f.o.verifyOnce(context.Background())

	if v.remoteStage() != "" {
		t.Error("work that fails the project's own suite was pushed")
	}
}

func TestFullSuiteAndQAChecksSerializeVerifyCheckout(t *testing.T) {
	v := newVerifyFixture(t, "T-1.txt", "T-2.txt")
	v.f.o.cfg.FullCheck = `head1=$(git rev-parse HEAD); sleep 0.05; head2=$(git rev-parse HEAD); test "$head1" = "$head2"`

	// Seed .atrui/verify once or let concurrent callers race on creation + checkout.
	const workers = 4
	errs := make(chan error, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if out, err := v.f.o.fullSuiteAt(context.Background(), v.shas[0]); err != nil {
				errs <- fmt.Errorf("fullSuiteAt(%s): %v\n%s", v.shas[0], err, out)
			}
		}()
		go func() {
			defer wg.Done()
			checks, err := v.f.o.runQAChecks(context.Background(), v.shas[1])
			if err != nil {
				errs <- fmt.Errorf("runQAChecks(%s): %v", v.shas[1], err)
				return
			}
			if !checks.TestsOK {
				errs <- fmt.Errorf("runQAChecks(%s) failed: %s", v.shas[1], checks.TestOutput)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
