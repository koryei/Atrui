package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// worktreeProvisioner gives each ticket its own `git worktree`: a separate
// checkout of the repository on its own branch (atrui/<ticket>). Agents can edit
// files there freely without touching the main checkout or each other.
type worktreeProvisioner struct {
	repo string // absolute path of the main repository
}

// NewWorktree returns an Environment that creates one git worktree per ticket
// under root (for example ".atrui/worktrees"), branching from the repository
// at repo. The file-scope locks guarantee two live worktrees never claim
// overlapping files, so their branches can always be merged cleanly.
func NewWorktree(repo, root string) (Environment, error) {
	if err := ensureGit(); err != nil {
		return nil, err
	}
	absRepo, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("resolve repository: %w", err)
	}
	if _, err := runGit(context.Background(), absRepo, "rev-parse", "--git-dir"); err != nil {
		return nil, fmt.Errorf("%s is not a git repository: %w", absRepo, err)
	}
	return newLocalEnvironment(root, worktreeProvisioner{repo: absRepo})
}

func (w worktreeProvisioner) create(ctx context.Context, spec Spec, path string) (string, error) {
	base := spec.BaseBranch
	if base == "" {
		base = defaultBaseBranch
	}
	branch := branchFor(spec.TicketID)

	if !gitSucceeds(ctx, w.repo, "rev-parse", "--verify", "--quiet", base+"^{commit}") {
		return "", fmt.Errorf("%w: base branch %q does not exist", ErrInvalidSpec, base)
	}
	if err := w.clearLeftovers(ctx, branch, path); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create worktree parent folder: %w", err)
	}
	if _, err := runGit(ctx, w.repo, "worktree", "add", "-b", branch, path, base); err != nil {
		return "", err
	}
	return branch, nil
}

// clearLeftovers removes the folder and branch of an earlier run of the same
// ticket, for example after the daemon crashed. Starting over from the base
// branch is exactly what a retried ticket needs. Only atrui's own branch names
// are ever touched.
func (w worktreeProvisioner) clearLeftovers(ctx context.Context, branch, path string) error {
	if _, err := os.Stat(path); err == nil {
		runGit(ctx, w.repo, "worktree", "remove", "--force", path) // may fail if git lost track of it
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("remove leftover worktree folder: %w", err)
		}
	}
	runGit(ctx, w.repo, "worktree", "prune")
	if gitSucceeds(ctx, w.repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch) {
		if _, err := runGit(ctx, w.repo, "branch", "-D", branch); err != nil {
			return fmt.Errorf("remove leftover branch: %w", err)
		}
	}
	return nil
}

func (w worktreeProvisioner) remove(ctx context.Context, env Env) error {
	_, removeErr := runGit(ctx, w.repo, "worktree", "remove", "--force", env.Path)
	if removeErr != nil {
		// git may already have forgotten the worktree; make sure the folder is gone anyway.
		if err := os.RemoveAll(env.Path); err != nil {
			return errors.Join(removeErr, err)
		}
		runGit(ctx, w.repo, "worktree", "prune")
	}
	// A leftover branch is harmless (it is cleared on the next create), so a
	// failure to delete it does not fail the cleanup.
	runGit(ctx, w.repo, "branch", "-D", env.Branch)
	return nil
}

// defaultBaseBranch is where a ticket's work starts from when the spec does not say.
const defaultBaseBranch = "main"
