package blackboard

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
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
	if protected := protectedCommitPaths(changed); len(protected) > 0 {
		return &ScopeViolationError{Paths: protected}
	}
	if badLinks, err := outOfTreeSymlinks(ctx, req.WorktreePath, target, changed); err != nil {
		return err
	} else if len(badLinks) > 0 {
		return &ScopeViolationError{Paths: badLinks}
	}
	if outside := outsideScope(changed, t.FileScope); len(outside) > 0 {
		return &ScopeViolationError{Paths: outside}
	}
	if len(uncommitted) == 0 {
		return ensureCommitAttribution(ctx, req)
	}

	if _, err := git(ctx, req.WorktreePath, "add", "-A"); err != nil {
		return err
	}
	// Trailers tie the commit to its ticket and credit agent/model co-authors.
	trailers := formatCommitTrailers(req.TicketID, req.CoAuthors)
	_, err = gitAsAuthor(ctx, req.WorktreePath, req.AuthorName, req.AuthorEmail,
		"commit", "--quiet", "-m", req.Message, "-m", trailers)
	return err
}

// formatCommitTrailers builds the trailer paragraph appended to ticket commits:
// Atrui-Ticket followed by deduplicated Co-authored-by lines.
func formatCommitTrailers(ticketID string, coAuthors []string) string {
	lines := []string{"Atrui-Ticket: " + strings.TrimSpace(ticketID)}
	seen := make(map[string]bool, len(coAuthors))
	for _, raw := range coAuthors {
		entry := sanitizeCoAuthor(raw)
		if entry == "" || seen[entry] {
			continue
		}
		seen[entry] = true
		lines = append(lines, "Co-authored-by: "+entry)
	}
	return strings.Join(lines, "\n")
}

func sanitizeCoAuthor(raw string) string {
	s := strings.ReplaceAll(raw, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if len(s) >= len("co-authored-by:") && strings.EqualFold(s[:len("co-authored-by:")], "co-authored-by:") {
		s = strings.TrimSpace(s[len("co-authored-by:"):])
	}
	return s
}

// ensureCommitAttribution makes sure a commit created directly by an agent
// inside its worktree still carries the requested primary author and trailers.
func ensureCommitAttribution(ctx context.Context, req MergeRequest) error {
	wantName := strings.TrimSpace(req.AuthorName)
	wantEmail := strings.TrimSpace(req.AuthorEmail)
	if wantName == "" && wantEmail == "" && len(req.CoAuthors) == 0 {
		return nil
	}
	msg, err := git(ctx, req.WorktreePath, "log", "-1", "--format=%B", "HEAD")
	if err != nil {
		return err
	}
	msg = strings.TrimRight(msg, "\r\n")

	var missing []string
	ticketTrailer := "Atrui-Ticket: " + strings.TrimSpace(req.TicketID)
	if !strings.Contains(msg, ticketTrailer) {
		missing = append(missing, ticketTrailer)
	}
	seen := make(map[string]bool, len(req.CoAuthors))
	for _, raw := range req.CoAuthors {
		entry := sanitizeCoAuthor(raw)
		if entry == "" || seen[entry] {
			continue
		}
		seen[entry] = true
		line := "Co-authored-by: " + entry
		if !strings.Contains(msg, line) {
			missing = append(missing, line)
		}
	}

	authorMismatch := false
	if wantName != "" || wantEmail != "" {
		cur, err := gitText(ctx, req.WorktreePath, "log", "-1", "--format=%an\x1f%ae", "HEAD")
		if err != nil {
			return err
		}
		curName, curEmail, _ := strings.Cut(cur, "\x1f")
		if (wantName != "" && curName != wantName) || (wantEmail != "" && curEmail != wantEmail) {
			authorMismatch = true
		}
	}
	if len(missing) == 0 && !authorMismatch {
		return nil
	}

	updated := msg
	if len(missing) > 0 {
		sep := "\n\n"
		if endsWithTrailerBlock(msg) {
			sep = "\n"
		}
		updated = msg + sep + strings.Join(missing, "\n")
	}
	_, err = gitAsAuthor(ctx, req.WorktreePath, req.AuthorName, req.AuthorEmail,
		"commit", "--amend", "--quiet", "--reset-author", "-m", updated)
	return err
}

func endsWithTrailerBlock(msg string) bool {
	idx := strings.LastIndex(msg, "\n")
	last := msg
	if idx >= 0 {
		last = msg[idx+1:]
	}
	lower := strings.ToLower(strings.TrimSpace(last))
	return strings.HasPrefix(lower, "atrui-ticket:") || strings.HasPrefix(lower, "co-authored-by:")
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

// protectedCommitPaths rejects changes to git metadata, Atrui state, or .env*
// files regardless of the ticket's FileScope.
func protectedCommitPaths(paths []string) []string {
	var bad []string
	for _, p := range paths {
		if isProtectedCommitPath(p) {
			bad = append(bad, p)
		}
	}
	return bad
}

func isProtectedCommitPath(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		lower := strings.ToLower(seg)
		if lower == ".git" || lower == ".atrui" || lower == ".gitmodules" || strings.HasPrefix(lower, ".env") {
			return true
		}
	}
	return false
}

// outOfTreeSymlinks detects any changed path that is a symlink (mode 120000)
// pointing outside the worktree, using an absolute target, or dangling.
func outOfTreeSymlinks(ctx context.Context, worktree, target string, changed []string) ([]string, error) {
	realRoot, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		return nil, fmt.Errorf("resolve worktree root: %w", err)
	}
	committedLinks, err := committedSymlinkModes(ctx, worktree, target)
	if err != nil {
		return nil, err
	}
	var bad []string
	for _, p := range changed {
		slash := filepath.ToSlash(p)
		abs := filepath.Join(worktree, filepath.FromSlash(slash))
		info, lerr := os.Lstat(abs)
		if lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			linkTarget, rerr := os.Readlink(abs)
			if rerr != nil || !symlinkStaysInside(realRoot, worktree, slash, linkTarget) {
				bad = append(bad, p)
				continue
			}
		}
		if sha, ok := committedLinks[slash]; ok {
			linkTarget, cerr := git(ctx, worktree, "cat-file", "-p", sha)
			if cerr != nil || !symlinkStaysInside(realRoot, worktree, slash, strings.TrimSpace(linkTarget)) {
				bad = append(bad, p)
			}
		}
	}
	return bad, nil
}

func symlinkStaysInside(realRoot, worktree, relPath, linkTarget string) bool {
	if linkTarget == "" || filepath.IsAbs(linkTarget) || strings.HasPrefix(filepath.ToSlash(linkTarget), "/") {
		return false
	}
	cleaned := path.Clean(path.Join(path.Dir(relPath), filepath.ToSlash(linkTarget)))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return false
	}
	real, err := filepath.EvalSymlinks(filepath.Join(worktree, filepath.FromSlash(relPath)))
	if err != nil {
		return false
	}
	return real == realRoot || strings.HasPrefix(real, realRoot+string(filepath.Separator))
}

func committedSymlinkModes(ctx context.Context, worktree, target string) (map[string]string, error) {
	out, err := git(ctx, worktree, "diff", "--raw", "-z", "--no-renames", target+"...HEAD")
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	parts := strings.Split(out, "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		meta := strings.TrimPrefix(parts[i], ":")
		filePath := parts[i+1]
		fields := strings.Fields(meta)
		if len(fields) < 5 {
			continue
		}
		newMode := fields[1]
		newSHA := fields[3]
		if newMode == "120000" && filePath != "" {
			links[filepath.ToSlash(filePath)] = newSHA
		}
	}
	return links, nil
}
