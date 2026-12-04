package blackboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// RevertCommits undoes several commits of one branch in a single new commit.
//
// Like RevertCommit it never touches the branch until the work is finished: the
// undo is built on a temporary branch in a temporary worktree, and only a
// clean result is moved onto the real branch. If one commit cannot be undone
// (a later change builds on it, say) the whole request is refused and nothing
// changes, so a goal is never left half undone.
func (s *store) RevertCommits(ctx context.Context, req RevertRequest) (string, error) {
	if s.repo == "" {
		return "", ErrNoRepo
	}
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = s.mainBranch
	}
	if !branchName.MatchString(branch) {
		return "", fmt.Errorf("invalid branch name %q", branch)
	}
	if len(req.Commits) == 0 {
		return "", fmt.Errorf("%w: no commits were named", ErrCannotRevert)
	}
	for _, c := range req.Commits {
		if !commitHash.MatchString(c) {
			return "", fmt.Errorf("invalid commit hash %q", c)
		}
	}

	s.mergeMu.Lock()
	defer s.mergeMu.Unlock()

	if err := s.prepareTarget(ctx, branch); err != nil {
		return "", err
	}
	ordered, err := s.newestFirst(ctx, branch, req.Commits)
	if err != nil {
		return "", err
	}

	folder, err := os.MkdirTemp("", "atrui-revert-")
	if err != nil {
		return "", fmt.Errorf("create revert folder: %w", err)
	}
	worktree, temp := filepath.Join(folder, "wt"), "atrui/revert-"+ordered[0][:12]
	if _, err := git(ctx, s.repo, "worktree", "add", "-q", "-b", temp, worktree, "refs/heads/"+branch); err != nil {
		os.RemoveAll(folder)
		return "", err
	}
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		git(cleanup, s.repo, "worktree", "remove", "--force", worktree)
		git(cleanup, s.repo, "branch", "-D", temp)
		os.RemoveAll(folder)
	}()

	// Newest first, so each undo applies to the code as it was left.
	for _, sha := range ordered {
		if _, err := gitAs(ctx, worktree, "revert", "--no-commit", sha); err != nil {
			git(ctx, worktree, "revert", "--abort")
			return "", fmt.Errorf("%w: %s no longer undoes cleanly: %v", ErrCannotRevert, sha[:7], err)
		}
	}
	message := []string{"-m", revertSubject(strings.TrimPrefix(strings.TrimSpace(req.Subject), "revert: "))}
	if body := strings.TrimSpace(req.Body); body != "" {
		message = append(message, "-m", body)
	}
	message = append(message, "-m", "This reverts "+strings.Join(shortAll(ordered), ", ")+".")
	if _, err := gitAs(ctx, worktree, append([]string{"commit", "--quiet"}, message...)...); err != nil {
		return "", fmt.Errorf("%w: undoing them changes nothing (already undone?)", ErrCannotRevert)
	}
	return s.fastForward(ctx, branch, temp)
}

// newestFirst checks that every commit is part of the branch and returns them
// full-length, newest first, without repeats.
func (s *store) newestFirst(ctx context.Context, branch string, commits []string) ([]string, error) {
	want := map[string]bool{}
	for _, c := range commits {
		full, err := gitText(ctx, s.repo, "rev-parse", "--verify", c+"^{commit}")
		if err != nil {
			return nil, fmt.Errorf("%w: %s is not a commit here", ErrCannotRevert, c)
		}
		if _, err := git(ctx, s.repo, "merge-base", "--is-ancestor", full, "refs/heads/"+branch); err != nil {
			return nil, fmt.Errorf("%w: %s is not on %s", ErrCannotRevert, full[:7], branch)
		}
		want[full] = true
	}
	history, err := gitText(ctx, s.repo, "rev-list", "--topo-order", "refs/heads/"+branch)
	if err != nil {
		return nil, err
	}
	var ordered []string
	for _, sha := range strings.Fields(history) {
		if want[sha] {
			ordered = append(ordered, sha)
		}
	}
	if len(ordered) != len(want) {
		return nil, fmt.Errorf("%w: some of the commits are not on %s", ErrCannotRevert, branch)
	}
	return slices.Clone(ordered), nil
}

func shortAll(shas []string) []string {
	out := make([]string, len(shas))
	for i, sha := range shas {
		out[i] = sha[:min(7, len(sha))]
	}
	return out
}
