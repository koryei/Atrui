package blackboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stageWorktree creates a ticket checkout that branches from stage (creating
// stage from main first), the way the sandbox does when integration is on.
func (f *repoFixture) stageWorktree(id string) (path, branch string) {
	f.t.Helper()
	if _, err := gitText(context.Background(), f.repo, "rev-parse", "--verify", "--quiet", "refs/heads/stage"); err != nil {
		mustGit(f.t, f.repo, "branch", "stage", "main")
	}
	path, branch = filepath.Join(f.t.TempDir(), id), "atrui/"+id
	mustGit(f.t, f.repo, "worktree", "add", "-q", "-b", branch, path, "stage")
	return path, branch
}

func (f *repoFixture) mergeTo(id, worktree, branch, target, failedCheck string) (MergeResult, error) {
	return f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID: id, WorktreePath: worktree, Branch: branch, Message: "feat: add " + id,
		Target: target, FailedCheck: failedCheck,
	})
}

func TestMergeToStageLeavesMainAlone(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "test -f pkg/a/x.txt"), ticket("B", "pkg/b/", ""))
	mainBefore := f.mainSHA()

	wt, branch := f.stageWorktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/x.txt"), "x\n")
	res, err := f.mergeTo("A", wt, branch, "stage", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustGit(t, f.repo, "rev-parse", "stage"); got != res.CommitSHA {
		t.Fatalf("stage = %s, result = %s", got, res.CommitSHA)
	}
	if f.mainSHA() != mainBefore {
		t.Fatal("main moved although the target was stage")
	}
	if current := mustGit(t, f.repo, "branch", "--show-current"); current != "main" {
		t.Fatalf("main checkout switched to %q", current)
	}

	// A second ticket stacks on top of the first.
	wt2, branch2 := f.stageWorktree("B")
	writeFile(t, filepath.Join(wt2, "pkg/b/y.txt"), "y\n")
	res2, err := f.mergeTo("B", wt2, branch2, "stage", "")
	if err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo, "merge-base", "--is-ancestor", res.CommitSHA, res2.CommitSHA)
}

func TestMergeCreatesMissingStageBranch(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A") // branched from main; stage does not exist yet
	writeFile(t, filepath.Join(wt, "pkg/a/x.txt"), "x\n")
	if _, err := f.mergeTo("A", wt, branch, "stage", ""); err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo, "rev-parse", "--verify", "refs/heads/stage")
}

func TestMergeRefusesStubMarkers(t *testing.T) {
	markers := []string{"// TODO: finish", `panic("not implemented")`, "unimplemented!()", "todo!()"}
	for _, marker := range markers {
		f := newFixture(t, ticket("A", "pkg/a/", ""))
		wt, branch := f.worktree("A")
		writeFile(t, filepath.Join(wt, "pkg/a/a.go"), "package a\n\nfunc F() {\n\t"+marker+"\n}\n")
		_, err := f.merge("A", wt, branch)
		var blocker *BlockerError
		if !errors.As(err, &blocker) || !errors.Is(err, ErrUnresolvedBlocker) {
			t.Fatalf("marker %q: err = %v, want a BlockerError", marker, err)
		}
		if len(blocker.Lines) != 1 || !strings.Contains(blocker.Lines[0], "pkg/a/a.go") {
			t.Errorf("marker %q: lines = %v", marker, blocker.Lines)
		}
	}
}

func TestOldStubMarkersDoNotBlock(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	writeFile(t, filepath.Join(f.repo, "pkg/a/old.go"), "package a\n// TODO: someone else's\n")
	mustGit(t, f.repo, "add", "pkg/a/old.go")
	mustGit(t, f.repo, "commit", "-q", "-m", "chore: old placeholder")

	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.go"), "package a\n\nfunc G() int { return 1 }\n")
	if _, err := f.merge("A", wt, branch); err != nil {
		t.Fatalf("an existing placeholder blocked new work: %v", err)
	}
}

func TestMergeRefusesUnfixedFailedCheck(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/x.txt"), "x\n")
	before := f.mainSHA()
	_, err := f.mergeTo("A", wt, branch, "", "go test exited with code 1")
	if !errors.Is(err, ErrUnresolvedBlocker) {
		t.Fatalf("err = %v, want ErrUnresolvedBlocker", err)
	}
	if f.mainSHA() != before {
		t.Fatal("main moved despite the blocker")
	}
}

func TestEmptyWorkIsABlocker(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	_, err := f.merge("A", wt, branch)
	if !errors.Is(err, ErrNothingToCommit) || !errors.Is(err, ErrUnresolvedBlocker) {
		t.Fatalf("err = %v, want both ErrNothingToCommit and ErrUnresolvedBlocker", err)
	}
}

func TestOutOfScopeIsABlocker(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "elsewhere.txt"), "no\n")
	if _, err := f.merge("A", wt, branch); !errors.Is(err, ErrUnresolvedBlocker) || !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("err = %v", err)
	}
}

func TestAddTicket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TASKS.jsonl")
	writeFile(t, path, ticket("A", "pkg/a/", "")+"\n")
	board, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = board.AddTicket(Ticket{ID: "B", Title: "split off", Role: "dev", FileScope: []string{"pkg/b/"},
		DependsOn: []string{"A"}, Status: StatusDone, Attempts: 4, Complex: true})
	if err != nil {
		t.Fatal(err)
	}
	tickets, _ := board.ListTickets()
	if len(tickets) != 2 || tickets[1].Status != StatusTodo || tickets[1].Attempts != 0 || !tickets[1].Complex {
		t.Fatalf("tickets = %+v", tickets)
	}

	before, _ := os.ReadFile(path)
	if err := board.AddTicket(Ticket{ID: "B", Title: "again", Role: "dev", FileScope: []string{"x"}}); err == nil {
		t.Fatal("a duplicate id was accepted")
	}
	if err := board.AddTicket(Ticket{ID: "C", Title: "c", Role: "dev", FileScope: []string{"x"}, DependsOn: []string{"Z"}}); err == nil {
		t.Fatal("a dependency on a missing ticket was accepted")
	}
	if err := board.AddTicket(Ticket{ID: "D", Title: "d", Role: "dev"}); err == nil {
		t.Fatal("a ticket without a scope was accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("a refused ticket changed the file")
	}
}
