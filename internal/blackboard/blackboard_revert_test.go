package blackboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// landOnStage merges one ticket's single new file onto stage and returns its commit.
func landOnStage(t *testing.T, f *repoFixture, id, file, content string) string {
	t.Helper()
	wt, branch := f.stageWorktree(id)
	writeFile(t, filepath.Join(wt, file), content)
	res, err := f.mergeTo(id, wt, branch, "stage", "")
	if err != nil {
		t.Fatal(err)
	}
	return res.CommitSHA
}

func TestRevertCommitsUndoesAWholeGoalInOneCommitOnStage(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""), ticket("B", "pkg/b/", ""), ticket("C", "pkg/c/", ""))
	a := landOnStage(t, f, "A", "pkg/a/one.txt", "1\n")
	b := landOnStage(t, f, "B", "pkg/b/two.txt", "2\n")
	c := landOnStage(t, f, "C", "pkg/c/other.txt", "3\n") // another goal's work, which must stay
	mainBefore := f.mainSHA()

	tip, err := f.board.RevertCommits(context.Background(), RevertRequest{
		Branch: "stage", Commits: []string{a, b}, Subject: "undo the login goal", Body: "Asked for by Sam.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mustGit(t, f.repo, "rev-parse", "stage"); got != tip {
		t.Errorf("stage = %s, want the new commit %s", got, tip)
	}
	if f.mainSHA() != mainBefore {
		t.Error("main moved")
	}
	show := func(file string) bool {
		_, err := gitText(context.Background(), f.repo, "cat-file", "-e", "stage:"+file)
		return err == nil
	}
	if show("pkg/a/one.txt") || show("pkg/b/two.txt") {
		t.Error("the goal's files are still on stage")
	}
	if !show("pkg/c/other.txt") {
		t.Error("another goal's file was removed")
	}
	if n := mustGit(t, f.repo, "rev-list", "--count", c+".."+tip); n != "1" {
		t.Errorf("the undo made %s commits, want exactly one", n)
	}
	message := mustGit(t, f.repo, "log", "-1", "--format=%B", "stage")
	for _, want := range []string{"revert: undo the login goal", "Asked for by Sam.", a[:7], b[:7]} {
		if !strings.Contains(message, want) {
			t.Errorf("the commit message lacks %q:\n%s", want, message)
		}
	}
	if branches := mustGit(t, f.repo, "branch", "--list", "atrui/revert-*"); branches != "" {
		t.Errorf("temporary branches left behind: %q", branches)
	}
	if list := mustGit(t, f.repo, "worktree", "list"); strings.Count(list, "\n") != 3 { // main + the three ticket worktrees
		t.Errorf("a temporary worktree was left behind:\n%s", list)
	}
}

func TestRevertCommitsOnMainNeedsMainChecked(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""), ticket("B", "pkg/b/", ""))
	wtA, brA := f.worktree("A")
	writeFile(t, filepath.Join(wtA, "pkg/a/a.txt"), "a\n")
	a, _ := f.merge("A", wtA, brA)
	wtB, brB := f.worktree("B")
	writeFile(t, filepath.Join(wtB, "pkg/b/b.txt"), "b\n")
	b, _ := f.merge("B", wtB, brB)

	if _, err := f.board.RevertCommits(context.Background(), RevertRequest{Commits: []string{a.CommitSHA, b.CommitSHA}, Subject: "undo"}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"pkg/a/a.txt", "pkg/b/b.txt"} {
		if _, err := os.Stat(filepath.Join(f.repo, file)); !os.IsNotExist(err) {
			t.Errorf("%s is still on main", file)
		}
	}

	mustGit(t, f.repo, "switch", "-q", "-c", "elsewhere")
	if _, err := f.board.RevertCommits(context.Background(), RevertRequest{Commits: []string{a.CommitSHA}, Subject: "again"}); !errors.Is(err, ErrNotOnMain) {
		t.Errorf("err = %v, want ErrNotOnMain", err)
	}
}

// If any one commit cannot be undone, none are: a goal is never half undone.
func TestRevertCommitsIsAllOrNothing(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""), ticket("B", "pkg/a/", ""), ticket("C", "pkg/c/", ""))
	first := landOnStage(t, f, "A", "pkg/a/shared.txt", "one\n")
	// A later change edits the same file, so undoing the first commit conflicts.
	wt, branch := f.stageWorktree("B")
	writeFile(t, filepath.Join(wt, "pkg/a/shared.txt"), "one\ntwo\n")
	if _, err := f.mergeTo("B", wt, branch, "stage", ""); err != nil {
		t.Fatal(err)
	}
	fine := landOnStage(t, f, "C", "pkg/c/c.txt", "c\n")
	before := mustGit(t, f.repo, "rev-parse", "stage")

	_, err := f.board.RevertCommits(context.Background(), RevertRequest{Branch: "stage", Commits: []string{fine, first}, Subject: "undo"})
	if !errors.Is(err, ErrCannotRevert) {
		t.Fatalf("err = %v, want ErrCannotRevert", err)
	}
	if after := mustGit(t, f.repo, "rev-parse", "stage"); after != before {
		t.Error("stage changed although the undo was refused")
	}
	if _, err := gitText(context.Background(), f.repo, "cat-file", "-e", "stage:pkg/c/c.txt"); err != nil {
		t.Error("the commit that could be undone was undone on its own")
	}
	if branches := mustGit(t, f.repo, "branch", "--list", "atrui/revert-*"); branches != "" {
		t.Errorf("temporary branches left behind: %q", branches)
	}
}

func TestRevertCommitsRefusesCommitsThatAreNotOnTheBranch(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	a := landOnStage(t, f, "A", "pkg/a/a.txt", "a\n")

	// The commit is on stage, not on main.
	if _, err := f.board.RevertCommits(context.Background(), RevertRequest{Branch: "main", Commits: []string{a}, Subject: "undo"}); !errors.Is(err, ErrCannotRevert) {
		t.Errorf("err = %v, want ErrCannotRevert", err)
	}
	for name, req := range map[string]RevertRequest{
		"no commits":        {Branch: "stage"},
		"an option":         {Branch: "stage", Commits: []string{"--abort"}},
		"a bad branch name": {Branch: "-x", Commits: []string{a}},
		"unknown commit":    {Branch: "stage", Commits: []string{"deadbeefdeadbeef"}},
	} {
		if _, err := f.board.RevertCommits(context.Background(), req); err == nil {
			t.Errorf("%s: the request was accepted", name)
		}
	}
}
