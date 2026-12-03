package blackboard

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/koryei/atrui/internal/sandbox"
)

// commitTicketWork turns what the agent left in its worktree into one commit,
// after checking that every changed file is inside the ticket's file scope.
//
// The scope check is what makes parallel work safe: two tickets can only be
// running together if their scopes do not overlap, and this check guarantees
// each one really stayed inside its own. Their branches can then always merge.
//
// Work the agent already committed itself is accepted too, as long as it is in
// scope; only uncommitted changes need a commit made here.
func (s *store) commitTicketWork(ctx context.Context, t Ticket, req MergeRequest, target string) error {
	branch, err := gitText(ctx, req.WorktreePath, "branch", "--show-current")
	if err != nil {
		return err
	}
	if branch != req.Branch {
		return fmt.Errorf("worktree %s is on branch %q, expected %q", req.WorktreePath, branch, req.Branch)
	}

	uncommitted, err := uncommittedPaths(ctx, req.WorktreePath)
	if err != nil {
		return err
	}
	committed, err := branchPaths(ctx, req.WorktreePath, target)
	if err != nil {
		return err
	}

	changed := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(uncommitted), committed...))))
	if len(changed) == 0 {
		// Matches both ErrNothingToCommit and ErrUnresolvedBlocker.
		return fmt.Errorf("%w: %w", ErrUnresolvedBlocker, ErrNothingToCommit)
	}
	if outside := outsideScope(changed, t.FileScope); len(outside) > 0 {
		return &ScopeViolationError{Paths: outside}
	}
	if len(uncommitted) == 0 {
		return nil
	}

	if _, err := git(ctx, req.WorktreePath, "add", "-A"); err != nil {
		return err
	}
	// The trailer ties the commit back to its ticket, so the dashboard can show it.
	_, err = gitAs(ctx, req.WorktreePath, "commit", "--quiet", "-m", req.Message, "-m", "Atrui-Ticket: "+req.TicketID)
	return err
}

// uncommittedPaths lists every file with changes that are not committed yet,
// including brand-new files. Files ignored by .gitignore are not listed.
func uncommittedPaths(ctx context.Context, dir string) ([]string, error) {
	out, err := git(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	return parseStatusZ(out), nil
}

// parseStatusZ reads `git status --porcelain=v1 -z` output: entries of the form
// "XY path", NUL-separated. A rename or copy is followed by one extra entry
// holding the original path, and both paths count as changed.
func parseStatusZ(out string) []string {
	var paths []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		paths = append(paths, entry[3:])
		if entry[0] == 'R' || entry[0] == 'C' {
			i++
			if i < len(entries) && entries[i] != "" {
				paths = append(paths, entries[i])
			}
		}
	}
	return paths
}

// branchPaths lists the files changed on the current branch since it left base.
func branchPaths(ctx context.Context, dir, base string) ([]string, error) {
	out, err := git(ctx, dir, "diff", "--name-only", "-z", base+"...HEAD")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// outsideScope returns the paths that are not inside any entry of the scope.
func outsideScope(paths, scope []string) []string {
	var outside []string
	for _, p := range paths {
		if !sandbox.ScopesOverlap([]string{p}, scope) {
			outside = append(outside, p)
		}
	}
	return outside
}
