package blackboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// recordingGate notes when places are taken and given back.
type recordingGate struct {
	acquired, released int
	failWith           error
}

func (g *recordingGate) Acquire(context.Context) (func(), error) {
	if g.failWith != nil {
		return nil, g.failWith
	}
	g.acquired++
	return func() { g.released++ }, nil
}

func mergeWithGate(f *repoFixture, id string, gate Gate) (MergeResult, error) {
	wt, branch := f.worktree(id)
	writeFile(f.t, filepath.Join(wt, "pkg/a/new.txt"), "new\n")
	return f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID: id, WorktreePath: wt, Branch: branch, Message: "feat(a): add work", TestGate: gate,
	})
}

func TestAcceptanceRunsInsideAGatePlace(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "test -f pkg/a/new.txt"))
	gate := &recordingGate{}

	if _, err := mergeWithGate(f, "A", gate); err != nil {
		t.Fatal(err)
	}
	if gate.acquired != 1 || gate.released != 1 {
		t.Errorf("gate: acquired %d, released %d; want 1 and 1", gate.acquired, gate.released)
	}
}

func TestFailingAcceptanceStillGivesTheGatePlaceBack(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "exit 1"))
	gate := &recordingGate{}
	before := f.mainSHA()

	if _, err := mergeWithGate(f, "A", gate); !errors.Is(err, ErrAcceptanceFailed) {
		t.Fatalf("err = %v, want ErrAcceptanceFailed", err)
	}
	if gate.released != 1 {
		t.Errorf("released %d places, want 1", gate.released)
	}
	if f.mainSHA() != before {
		t.Error("main moved although the acceptance command failed")
	}
}

func TestNoGatePlaceMeansNoMergeAndNoChangeToMain(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "test -f pkg/a/new.txt"))
	gate := &recordingGate{failWith: errors.New("shutting down")}
	before := f.mainSHA()

	if _, err := mergeWithGate(f, "A", gate); err == nil {
		t.Fatal("the merge should fail when no test place can be had")
	}
	if f.mainSHA() != before {
		t.Error("main moved although the acceptance command never ran")
	}
}

func TestMergeWithoutAGateStillWorks(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "test -f pkg/a/new.txt"))
	if _, err := mergeWithGate(f, "A", nil); err != nil {
		t.Fatal(err)
	}
}

// mergeWithSetup merges a ticket whose worktree needs preparing first.
func mergeWithSetup(f *repoFixture, id, setup string) (MergeResult, error) {
	wt, branch := f.worktree(id)
	writeFile(f.t, filepath.Join(wt, "pkg/a/new.txt"), "new\n")
	return f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID: id, WorktreePath: wt, Branch: branch, Message: "feat(a): add work", Setup: setup,
	})
}

func TestSetupRunsInTheWorktreeBeforeTheTests(t *testing.T) {
	// The tests only pass because setup created the file they look for.
	f := newFixture(t, ticket("A", "pkg/a/", "test -f prepared.txt"))

	if _, err := mergeWithSetup(f, "A", "touch prepared.txt"); err != nil {
		t.Fatalf("merge failed although setup prepares what the tests need: %v", err)
	}
}

func TestFailedSetupStopsTheMergeAndIsNamedAsSetup(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "true"))
	before := f.mainSHA()

	_, err := mergeWithSetup(f, "A", "echo lockfile is out of date >&2; exit 1")

	var failure *AcceptanceError
	if !errors.As(err, &failure) || !failure.Setup {
		t.Fatalf("err = %v, want an AcceptanceError for the setup step", err)
	}
	if failure.Environment() {
		t.Error("an ordinary setup failure must not be called a problem with this computer")
	}
	if f.mainSHA() != before {
		t.Error("main moved although setup failed")
	}
}

func TestACommandThatIsNotInstalledIsAProblemWithThisComputer(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "atrui-no-such-program-installed"))

	_, err := mergeWithSetup(f, "A", "")

	var failure *AcceptanceError
	if !errors.As(err, &failure) {
		t.Fatalf("err = %v, want an AcceptanceError", err)
	}
	if !failure.Environment() || failure.ExitCode != 127 {
		t.Errorf("exit code %d, environment %v; want 127 and true", failure.ExitCode, failure.Environment())
	}
	if failure.Output == "" {
		t.Error("the shell's own 'not found' message should be kept")
	}
}

func TestAFailingTestIsNotAProblemWithThisComputer(t *testing.T) {
	failure := &AcceptanceError{Cmd: "go test ./...", ExitCode: 1}
	if failure.Environment() {
		t.Error("exit code 1 is a failing test, not a missing program")
	}
}
func TestAcceptanceRunsOutsideMergeLock(t *testing.T) {
	// Ticket A blocks inside its acceptance command until released. Ticket B
	// must be able to run its acceptance command AND land on main while A is
	// still executing tests — proving mergeMu is not held during acceptance.
	f := newFixture(t,
		ticket("A", "pkg/a/", "true"),
		ticket("B", "pkg/b/", "test -f pkg/b/new.txt"),
	)
	wtA, branchA := f.worktree("A")
	wtB, branchB := f.worktree("B")
	writeFile(t, filepath.Join(wtA, "pkg/a/new.txt"), "a\n")
	writeFile(t, filepath.Join(wtB, "pkg/b/new.txt"), "b\n")

	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	gateA := &blockingGate{entered: enteredA, release: releaseA}

	errA := make(chan error, 1)
	go func() {
		_, err := f.board.CommitAndMerge(context.Background(), MergeRequest{
			TicketID: "A", WorktreePath: wtA, Branch: branchA, Message: "feat(a): slow test", TestGate: gateA,
		})
		errA <- err
	}()

	<-enteredA // A is now inside runGatedAcceptance, outside mergeMu.

	// B must land on main without waiting for A to release.
	if _, err := f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID: "B", WorktreePath: wtB, Branch: branchB, Message: "feat(b): fast test",
	}); err != nil {
		close(releaseA)
		t.Fatalf("B failed while A was in acceptance: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "pkg/b/new.txt")); err != nil {
		close(releaseA)
		t.Fatalf("B's file did not land on main while A was testing: %v", err)
	}

	close(releaseA)
	if err := <-errA; err != nil {
		t.Fatalf("A failed after rebase onto B: %v", err)
	}
	if got := mustGit(t, f.repo, "rev-list", "--count", "main"); got != "3" {
		t.Errorf("main has %s commits, want 3", got)
	}
}

func TestMovedMainRunsRebaseCheckInsideMergeLock(t *testing.T) {
	f := newFixture(t,
		ticket("A", "pkg/a/", "test -f pkg/a/new.txt"),
		ticket("B", "pkg/b/", "test -f pkg/b/new.txt"),
	)
	wtA, branchA := f.worktree("A")
	wtB, branchB := f.worktree("B")
	writeFile(t, filepath.Join(wtA, "pkg/a/new.txt"), "a\n")
	writeFile(t, filepath.Join(wtB, "pkg/b/new.txt"), "b\n")

	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	gateA := &blockingGate{entered: enteredA, release: releaseA}

	marker := filepath.Join(t.TempDir(), "rebase-checked")
	errA := make(chan error, 1)
	go func() {
		_, err := f.board.CommitAndMerge(context.Background(), MergeRequest{
			TicketID: "A", WorktreePath: wtA, Branch: branchA, Message: "feat(a): add a",
			TestGate: gateA, RebaseCheck: "test -f pkg/b/new.txt && touch '" + marker + "'",
		})
		errA <- err
	}()

	<-enteredA
	if _, err := f.merge("B", wtB, branchB); err != nil {
		close(releaseA)
		t.Fatalf("B merge failed: %v", err)
	}
	close(releaseA)

	if err := <-errA; err != nil {
		t.Fatalf("A merge after main moved failed: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("expected RebaseCheck to run when main moved while testing: %v", err)
	}
}

type blockingGate struct {
	entered chan struct{}
	release chan struct{}
}

func (g *blockingGate) Acquire(ctx context.Context) (func(), error) {
	close(g.entered)
	select {
	case <-g.release:
		return func() {}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
