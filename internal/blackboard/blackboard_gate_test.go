package blackboard

import (
	"context"
	"errors"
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
