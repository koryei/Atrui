package blackboard

import (
	"context"
	"fmt"
)

// The git side of the board is a Pass 1 stub. The planned behaviour:
//   - CommitAndMerge: run the ticket's test gate inside its worktree, commit,
//     then fast-forward merge the branch.
//   - RevertCommit:   run `git revert` for the given commit.
//   - RecentCommits:  read `git log` for the dashboard.

func (s *store) CommitAndMerge(_ context.Context, req MergeRequest) (MergeResult, error) {
	return MergeResult{}, fmt.Errorf("commit and merge %s: %w", req.TicketID, ErrNotImplemented)
}

func (s *store) RevertCommit(_ context.Context, sha string) error {
	return fmt.Errorf("revert %s: %w", sha, ErrNotImplemented)
}

// RecentCommits returns an empty history until git log is wired in, so the
// dashboard works today instead of failing.
func (s *store) RecentCommits(int) ([]Commit, error) { return nil, nil }
