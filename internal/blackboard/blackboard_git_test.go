package blackboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// repoFixture is a throw-away git repository on branch main, plus a board
// stored outside it (so the board file never shows up as a change).
type repoFixture struct {
	t     *testing.T
	repo  string
	board Board
}

func newFixture(t *testing.T, tickets ...string) *repoFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("acceptance commands in these tests use sh")
	}
	isolateGit(t)
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		// Git normally starts housekeeping in the background after a commit or
		// merge. It can still be writing inside .git when the test ends and its
		// folder is deleted, which made the clean-up fail now and then.
		{"config", "gc.auto", "0"},
		{"config", "maintenance.auto", "false"},
	} {
		mustGit(t, repo, args...)
	}
	writeFile(t, filepath.Join(repo, "README.md"), "hello\n")
	mustGit(t, repo, "add", "README.md")
	mustGit(t, repo, "commit", "-q", "-m", "chore: initial commit")

	boardPath := filepath.Join(t.TempDir(), "TASKS.jsonl")
	writeFile(t, boardPath, strings.Join(tickets, "\n")+"\n")
	board, err := OpenRepo(boardPath, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	return &repoFixture{t: t, repo: repo, board: board}
}

// isolateGit makes git ignore the machine's own configuration (global hooks,
// signing, identity), so the tests behave the same everywhere.
func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitText(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// worktree creates the ticket's isolated checkout, the way the sandbox does.
func (f *repoFixture) worktree(id string) (path, branch string) {
	f.t.Helper()
	path, branch = filepath.Join(f.t.TempDir(), id), "atrui/"+id
	mustGit(f.t, f.repo, "worktree", "add", "-q", "-b", branch, path, "main")
	return path, branch
}

func (f *repoFixture) merge(id, worktree, branch string) (MergeResult, error) {
	return f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID: id, WorktreePath: worktree, Branch: branch, Message: "feat(" + strings.ToLower(id) + "): add work",
	})
}

func (f *repoFixture) mainSHA() string { return mustGit(f.t, f.repo, "rev-parse", "main") }

func ticket(id, scope, acceptance string) string {
	return fmt.Sprintf(`{"id":%q,"title":"ticket %s","role":"dev","file_scope":[%q],"acceptance_cmd":%q}`, id, id, scope, acceptance)
}

func TestMergeLandsWorkOnMainAfterAcceptancePasses(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "test -f pkg/a/new.txt"))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "new\n")

	result, err := f.merge("A", wt, branch)
	if err != nil {
		t.Fatal(err)
	}
	if result.CommitSHA != f.mainSHA() {
		t.Errorf("result sha %s, main is %s", result.CommitSHA, f.mainSHA())
	}
	if _, err := os.Stat(filepath.Join(f.repo, "pkg/a/new.txt")); err != nil {
		t.Errorf("the merged file is not in the main checkout: %v", err)
	}

	commits, err := f.board.RecentCommits(5)
	if err != nil || len(commits) != 2 {
		t.Fatalf("commits %+v, err %v; want 2", commits, err)
	}
	if commits[0].Subject != "feat(a): add work" || commits[0].TicketID != "A" || commits[0].At.IsZero() {
		t.Errorf("newest commit = %+v", commits[0])
	}
}

func TestMergeRefusesChangesOutsideTheFileScope(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/ok.txt"), "fine\n")
	writeFile(t, filepath.Join(wt, "pkg/b/sneaky.txt"), "not mine\n")
	before := f.mainSHA()

	_, err := f.merge("A", wt, branch)
	var violation *ScopeViolationError
	if !errors.As(err, &violation) || !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("err = %v, want a ScopeViolationError", err)
	}
	if len(violation.Paths) != 1 || violation.Paths[0] != "pkg/b/sneaky.txt" {
		t.Errorf("violating paths = %v", violation.Paths)
	}
	if f.mainSHA() != before {
		t.Error("main moved even though the ticket broke its scope")
	}
}

func TestMergeNeedsSomethingToCommit(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	if _, err := f.merge("A", wt, branch); !errors.Is(err, ErrNothingToCommit) {
		t.Errorf("err = %v, want ErrNothingToCommit", err)
	}
}

func TestFailingAcceptanceKeepsMainUntouched(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", "echo tests are red; exit 3"))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "new\n")
	before := f.mainSHA()

	_, err := f.merge("A", wt, branch)
	var failure *AcceptanceError
	if !errors.As(err, &failure) || !errors.Is(err, ErrAcceptanceFailed) {
		t.Fatalf("err = %v, want an AcceptanceError", err)
	}
	if failure.ExitCode != 3 || !strings.Contains(failure.Output, "tests are red") {
		t.Errorf("failure = %+v, want exit 3 with the command's output", failure)
	}
	if f.mainSHA() != before {
		t.Error("main moved even though acceptance failed")
	}
	if _, statErr := os.Stat(filepath.Join(f.repo, "pkg/a/new.txt")); !os.IsNotExist(statErr) {
		t.Error("failed work leaked into the main checkout")
	}
}

func TestAcceptanceSeesTheRebasedTree(t *testing.T) {
	// Another ticket lands first. This ticket's acceptance command checks for
	// that file, so it only passes if the branch was rebased before testing.
	f := newFixture(t, ticket("A", "pkg/a/", ""), ticket("B", "pkg/b/", "test -f pkg/a/new.txt"))
	wtA, branchA := f.worktree("A")
	wtB, branchB := f.worktree("B")
	writeFile(t, filepath.Join(wtA, "pkg/a/new.txt"), "a\n")
	writeFile(t, filepath.Join(wtB, "pkg/b/new.txt"), "b\n")

	if _, err := f.merge("A", wtA, branchA); err != nil {
		t.Fatal(err)
	}
	if _, err := f.merge("B", wtB, branchB); err != nil {
		t.Fatalf("B should be rebased onto A before its acceptance runs: %v", err)
	}
	if got := mustGit(t, f.repo, "rev-list", "--count", "main"); got != "3" {
		t.Errorf("main has %s commits, want 3 in a straight line", got)
	}
}

func TestParallelMergesAllLand(t *testing.T) {
	var tickets []string
	for i := 0; i < 5; i++ {
		tickets = append(tickets, ticket(fmt.Sprintf("T%d", i), fmt.Sprintf("pkg/t%d/", i), ""))
	}
	f := newFixture(t, tickets...)

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("T%d", i)
		wt, branch := f.worktree(id)
		writeFile(t, filepath.Join(wt, fmt.Sprintf("pkg/t%d/file.txt", i)), id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.merge(id, wt, branch); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}()
	}
	wg.Wait()

	if got := mustGit(t, f.repo, "rev-list", "--count", "main"); got != "6" {
		t.Errorf("main has %s commits, want 6", got)
	}
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(f.repo, fmt.Sprintf("pkg/t%d/file.txt", i))); err != nil {
			t.Errorf("ticket %d's file is missing from main: %v", i, err)
		}
	}
}

func TestRebaseConflictIsReportedAndCleanedUp(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/shared.txt"), "from the ticket\n")

	// Meanwhile someone commits a different version of the same file to main.
	writeFile(t, filepath.Join(f.repo, "pkg/shared.txt"), "from main\n")
	mustGit(t, f.repo, "add", "pkg/shared.txt")
	mustGit(t, f.repo, "commit", "-q", "-m", "feat: add shared file")
	before := f.mainSHA()

	_, err := f.merge("A", wt, branch)
	if !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("err = %v, want ErrMergeConflict", err)
	}
	if f.mainSHA() != before {
		t.Error("main moved despite the conflict")
	}
	if status := mustGit(t, wt, "status", "--porcelain"); status != "" {
		t.Errorf("worktree was left mid-rebase:\n%s", status)
	}
}

func TestMergeRequiresTheMainCheckoutOnMain(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "new\n")
	mustGit(t, f.repo, "switch", "-q", "-c", "elsewhere")

	if _, err := f.merge("A", wt, branch); !errors.Is(err, ErrNotOnMain) {
		t.Errorf("err = %v, want ErrNotOnMain", err)
	}
}

func TestRevertCommitUndoesAMergedTicket(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "new\n")
	merged, err := f.merge("A", wt, branch)
	if err != nil {
		t.Fatal(err)
	}

	if err := f.board.RevertCommit(context.Background(), merged.CommitSHA); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "pkg/a/new.txt")); !os.IsNotExist(err) {
		t.Errorf("the reverted file is still there: %v", err)
	}
	if subject := mustGit(t, f.repo, "log", "-1", "--format=%s"); subject != "revert: feat(a): add work" {
		t.Errorf("newest commit = %q, want a conventional revert commit", subject)
	}
	if branches := mustGit(t, f.repo, "branch", "--list", "atrui/revert-*"); branches != "" {
		t.Errorf("temporary revert branch left behind: %q", branches)
	}
	if list := mustGit(t, f.repo, "worktree", "list"); strings.Count(list, "\n") != 1 {
		t.Errorf("temporary worktrees left behind:\n%s", list)
	}
	if err := f.board.RevertCommit(context.Background(), "--abort"); err == nil {
		t.Error("an option-looking hash must be rejected")
	}
}

func TestBadMergeRequestsAreRejected(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, _ := f.worktree("A")
	ctx := context.Background()

	cases := map[string]MergeRequest{
		"option as branch":  {TicketID: "A", WorktreePath: wt, Branch: "--evil", Message: "m"},
		"no message":        {TicketID: "A", WorktreePath: wt, Branch: "atrui/A"},
		"no worktree":       {TicketID: "A", Branch: "atrui/A", Message: "m"},
		"wrong branch name": {TicketID: "A", WorktreePath: wt, Branch: "atrui/other", Message: "m"},
	}
	for name, req := range cases {
		writeFile(t, filepath.Join(wt, "pkg/a/x.txt"), "x")
		if _, err := f.board.CommitAndMerge(ctx, req); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := f.board.CommitAndMerge(ctx, MergeRequest{TicketID: "nope", WorktreePath: wt, Branch: "atrui/A", Message: "m"}); !errors.Is(err, ErrUnknownTicket) {
		t.Errorf("unknown ticket: err = %v", err)
	}
}

func TestBoardWithoutRepoCannotMerge(t *testing.T) {
	board, _ := writeBoard(t, poolTicket)
	if _, err := board.CommitAndMerge(context.Background(), MergeRequest{TicketID: "A"}); !errors.Is(err, ErrNoRepo) {
		t.Errorf("CommitAndMerge err = %v, want ErrNoRepo", err)
	}
	if err := board.RevertCommit(context.Background(), "abc1234"); !errors.Is(err, ErrNoRepo) {
		t.Errorf("RevertCommit err = %v, want ErrNoRepo", err)
	}
	if commits, err := board.RecentCommits(5); err != nil || len(commits) != 0 {
		t.Errorf("RecentCommits = %v, %v; want empty", commits, err)
	}
}

func TestRecentCommitsOfAnEmptyRepository(t *testing.T) {
	isolateGit(t)
	repo := t.TempDir()
	mustGit(t, repo, "init", "-q", "-b", "main")
	path := filepath.Join(t.TempDir(), "TASKS.jsonl")
	writeFile(t, path, poolTicket+"\n")
	board, err := OpenRepo(path, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if commits, err := board.RecentCommits(5); err != nil || len(commits) != 0 {
		t.Errorf("RecentCommits = %v, %v; want an empty history, not an error", commits, err)
	}
}

func TestMergeRejectsProtectedPathsAndOutOfTreeSymlinks(t *testing.T) {
	cases := map[string]struct {
		scope string
		file  string
		body  string
	}{
		"gitmodules": {scope: ".gitmodules", file: ".gitmodules", body: "[submodule \"x\"]\n"},
		"atrui":      {scope: ".atrui/", file: ".atrui/passcode", body: "000000\n"},
		"env":        {scope: ".env.local", file: ".env.local", body: "KEY=1\n"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			f := newFixture(t, ticket("A", tc.scope, ""))
			wt, branch := f.worktree("A")
			writeFile(t, filepath.Join(wt, tc.file), tc.body)
			_, err := f.merge("A", wt, branch)
			if !errors.Is(err, ErrOutOfScope) {
				t.Errorf("%s err = %v, want ErrOutOfScope", name, err)
			}
		})
	}

	if runtime.GOOS != "windows" {
		t.Run("escaping symlink", func(t *testing.T) {
			outside := t.TempDir()
			writeFile(t, filepath.Join(outside, "secret.txt"), "top secret\n")
			f := newFixture(t, ticket("A", "pkg/", ""))
			wt, branch := f.worktree("A")
			if err := os.MkdirAll(filepath.Join(wt, "pkg"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(wt, "pkg", "leak.txt")); err != nil {
				t.Fatal(err)
			}
			_, err := f.merge("A", wt, branch)
			if !errors.Is(err, ErrOutOfScope) {
				t.Errorf("escaping symlink err = %v, want ErrOutOfScope", err)
			}
		})
	}
}

func TestMergeSetsPrimaryAuthorAndCoAuthorTrailers(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "hello\n")

	res, err := f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID:     "A",
		WorktreePath: wt,
		Branch:       branch,
		Message:      "feat(a): add package",
		AuthorName:   "Koryei",
		AuthorEmail:  "owner@example.com",
		CoAuthors: []string{
			"Orchid Builder 07 <builder-07@atrui.tech>",
			"Co-authored-by: SubQ Savant 1.4 <savant-1.4@subq.ai>",
			"Orchid Builder 07 <builder-07@atrui.tech>",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	gotAuthor := mustGit(t, f.repo, "log", "-1", "--format=%an <%ae>", res.CommitSHA)
	if gotAuthor != "Koryei <owner@example.com>" {
		t.Errorf("author = %q, want Koryei <owner@example.com>", gotAuthor)
	}
	body := mustGit(t, f.repo, "log", "-1", "--format=%B", res.CommitSHA)
	for _, want := range []string{
		"Atrui-Ticket: A",
		"Co-authored-by: Orchid Builder 07 <builder-07@atrui.tech>",
		"Co-authored-by: SubQ Savant 1.4 <savant-1.4@subq.ai>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("commit body missing %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "Orchid Builder 07") != 1 {
		t.Errorf("expected deduplicated co-author trailer:\n%s", body)
	}
	commits, err := f.board.RecentCommits(1)
	if err != nil || len(commits) != 1 || commits[0].TicketID != "A" {
		t.Errorf("RecentCommits = %+v, err=%v; want TicketID=A", commits, err)
	}
}

func TestMergeAmendsPreCommittedWorkWithAuthorAndCoAuthors(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "hello\n")
	mustGit(t, wt, "add", "pkg/a/new.txt")
	mustGit(t, wt, "-c", "user.name=Bot", "-c", "user.email=bot@local", "commit", "-q", "-m", "feat(a): precommitted")

	res, err := f.board.CommitAndMerge(context.Background(), MergeRequest{
		TicketID:     "A",
		WorktreePath: wt,
		Branch:       branch,
		Message:      "feat(a): ignored",
		AuthorName:   "Koryei",
		AuthorEmail:  "owner@example.com",
		CoAuthors: []string{
			"Orchid Builder 02 <builder-02@atrui.tech>",
			"SubQ Savant 1.4 <savant-1.4@subq.ai>",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	gotAuthor := mustGit(t, f.repo, "log", "-1", "--format=%an <%ae>", res.CommitSHA)
	if gotAuthor != "Koryei <owner@example.com>" {
		t.Errorf("author = %q, want Koryei <owner@example.com>", gotAuthor)
	}
	body := mustGit(t, f.repo, "log", "-1", "--format=%B", res.CommitSHA)
	for _, want := range []string{
		"Atrui-Ticket: A",
		"Co-authored-by: Orchid Builder 02 <builder-02@atrui.tech>",
		"Co-authored-by: SubQ Savant 1.4 <savant-1.4@subq.ai>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("amended commit body missing %q:\n%s", want, body)
		}
	}
}

func TestMergeUsesEnvGitAuthorWhenRequestAuthorEmpty(t *testing.T) {
	f := newFixture(t, ticket("A", "pkg/a/", ""))
	t.Setenv("GIT_AUTHOR_NAME", "Env Owner")
	t.Setenv("GIT_AUTHOR_EMAIL", "env@example.com")
	wt, branch := f.worktree("A")
	writeFile(t, filepath.Join(wt, "pkg/a/new.txt"), "hello\n")

	res, err := f.merge("A", wt, branch)
	if err != nil {
		t.Fatal(err)
	}
	gotAuthor := mustGit(t, f.repo, "log", "-1", "--format=%an <%ae>", res.CommitSHA)
	if gotAuthor != "Env Owner <env@example.com>" {
		t.Errorf("author = %q, want Env Owner <env@example.com>", gotAuthor)
	}
}
