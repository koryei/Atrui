package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// newRepo makes a throw-away git repository on branch main with one commit.
func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	// Ignore the machine's own git configuration (global hooks, signing,
	// identity) so these tests behave the same everywhere.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	} {
		mustGit(t, repo, args...)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repo, "add", "README.md")
	mustGit(t, repo, "commit", "-q", "-m", "chore: initial commit")
	return repo
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runGit(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newWorktreeEnv(t *testing.T, repo string) Environment {
	t.Helper()
	env, err := NewWorktree(repo, filepath.Join(t.TempDir(), "worktrees"))
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestWorktreeIsAnIsolatedCheckoutOnItsOwnBranch(t *testing.T) {
	repo := newRepo(t)
	env := newWorktreeEnv(t, repo)
	ctx := context.Background()

	created, err := env.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"docs/"}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Branch != "atrui/T-1" || !filepath.IsAbs(created.Path) {
		t.Errorf("env = %+v, want branch atrui/T-1 and an absolute path", created)
	}
	if got := mustGit(t, created.Path, "branch", "--show-current"); got != "atrui/T-1" {
		t.Errorf("worktree is on branch %q", got)
	}
	if _, err := os.Stat(filepath.Join(created.Path, "README.md")); err != nil {
		t.Errorf("worktree is missing the repository files: %v", err)
	}

	// Work inside the worktree must not leak into the main checkout.
	if _, err := env.RunCmd(ctx, created.ID, "sh", "-c", "echo new > only-here.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "only-here.txt")); !os.IsNotExist(err) {
		t.Errorf("file leaked into the main checkout: %v", err)
	}
}

func TestParallelWorktreesWithDisjointScopes(t *testing.T) {
	env := newWorktreeEnv(t, newRepo(t))
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for _, id := range []string{"T-1", "T-2", "T-3", "T-4", "T-5", "T-6"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := env.CreateEnv(ctx, Spec{TicketID: id, FileScope: []string{"pkg/" + id + "/"}})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("parallel create failed: %v", err)
		}
	}
	if got := len(env.ListEnvs()); got != 6 {
		t.Errorf("live environments = %d, want 6", got)
	}
}

func TestWorktreeRefusesOverlappingScope(t *testing.T) {
	env := newWorktreeEnv(t, newRepo(t))
	ctx := context.Background()
	if _, err := env.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"internal/pool/"}}); err != nil {
		t.Fatal(err)
	}
	_, err := env.CreateEnv(ctx, Spec{TicketID: "T-2", FileScope: []string{"internal/pool/seat.go"}})
	if !errors.Is(err, ErrScopeConflict) {
		t.Errorf("err = %v, want ErrScopeConflict", err)
	}
}

func TestDestroyEnvRemovesWorktreeAndBranch(t *testing.T) {
	repo := newRepo(t)
	env := newWorktreeEnv(t, repo)
	ctx := context.Background()
	created, _ := env.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"a/"}})

	if err := env.DestroyEnv(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(created.Path); !os.IsNotExist(err) {
		t.Errorf("folder still exists: %v", err)
	}
	if list := mustGit(t, repo, "worktree", "list"); strings.Contains(list, "T-1") {
		t.Errorf("git still lists the worktree:\n%s", list)
	}
	if branches := mustGit(t, repo, "branch", "--list", "atrui/*"); branches != "" {
		t.Errorf("branch left behind: %q", branches)
	}
}

func TestDestroyAllCleansEverythingOnExit(t *testing.T) {
	repo := newRepo(t)
	env := newWorktreeEnv(t, repo)
	ctx := context.Background()
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		if _, err := env.CreateEnv(ctx, Spec{TicketID: id, FileScope: []string{id + "/"}}); err != nil {
			t.Fatal(err)
		}
	}

	if err := env.DestroyAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(env.ListEnvs()); got != 0 {
		t.Errorf("%d environments left", got)
	}
	if list := mustGit(t, repo, "worktree", "list"); strings.Count(list, "\n") != 0 {
		t.Errorf("worktrees left behind:\n%s", list)
	}
	if got := env.CheckScope([]string{"T-1/"}); len(got) != 0 {
		t.Errorf("scope locks left behind: %v", got)
	}
}

func TestCreateEnvRecoversFromACrashedRun(t *testing.T) {
	repo := newRepo(t)
	root := filepath.Join(t.TempDir(), "worktrees")
	ctx := context.Background()

	first, _ := NewWorktree(repo, root)
	crashed, err := first.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"a/"}})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(crashed.Path, "half-done.txt"), []byte("x"), 0o644)
	// The process "dies" here: no DestroyEnv. A new daemon starts and retries the ticket.

	second, _ := NewWorktree(repo, root)
	retried, err := second.CreateEnv(ctx, Spec{TicketID: "T-1", FileScope: []string{"a/"}})
	if err != nil {
		t.Fatalf("retry after crash failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(retried.Path, "half-done.txt")); !os.IsNotExist(err) {
		t.Errorf("leftover work from the crashed run is still there: %v", err)
	}
}

func TestCreateEnvStartsFromTheRequestedBranch(t *testing.T) {
	repo := newRepo(t)
	mustGit(t, repo, "branch", "release")
	env := newWorktreeEnv(t, repo)
	ctx := context.Background()

	if _, err := env.CreateEnv(ctx, Spec{TicketID: "T-1", BaseBranch: "release", FileScope: []string{"a/"}}); err != nil {
		t.Errorf("existing base branch: %v", err)
	}
	_, err := env.CreateEnv(ctx, Spec{TicketID: "T-2", BaseBranch: "nope", FileScope: []string{"b/"}})
	if !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("missing base branch: err = %v, want ErrInvalidSpec", err)
	}
	if got := env.CheckScope([]string{"b/"}); len(got) != 0 {
		t.Errorf("a failed create must not keep its lock: %v", got)
	}
}

func TestNewWorktreeRejectsNonRepositories(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if _, err := NewWorktree(t.TempDir(), t.TempDir()); err == nil {
		t.Error("expected an error for a folder that is not a git repository")
	}
}
