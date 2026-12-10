package blackboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	commitHash = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
)

// CommitAndMerge lands one finished ticket on its target branch (main unless
// the request names another, such as "stage"), or lands nothing.
//
// Steps, split into a lock-free verification phase and a short merge phase:
//  1. Snapshot the target ref SHA under a brief lock (creating stage if needed).
//  2. Outside mergeMu (in parallel across workers): commit the agent's work,
//     run blocker checks, rebase onto the snapshot, and run acceptance_cmd
//     under req.TestGate.
//  3. Inside mergeMu (<0.5s): verify the target ref. If target moved while
//     acceptance ran, rebase onto the new target and run only a quick compile
//     check (req.RebaseCheck or auto-detected compiler check) before
//     fast-forwarding the target ref.
//
// A failing acceptance or compile check never touches the target branch, while
// keeping mergeMu free during long test runs so parallel workers do not queue.
func (s *store) CommitAndMerge(ctx context.Context, req MergeRequest) (MergeResult, error) {
	if s.repo == "" {
		return MergeResult{}, ErrNoRepo
	}
	if err := validateMergeRequest(req); err != nil {
		return MergeResult{}, err
	}
	ticket, err := s.find(req.TicketID)
	if err != nil {
		return MergeResult{}, err
	}
	target := s.targetOf(req)

	baseSHA, err := s.snapshotTarget(ctx, target)
	if err != nil {
		return MergeResult{}, err
	}

	// Phase 1 (lock-free): commit, check blockers, rebase onto snapshot, and
	// run the full acceptance suite in this worker's isolated worktree.
	if err := s.commitTicketWork(ctx, ticket, req, baseSHA); err != nil {
		return MergeResult{}, err
	}
	if err := checkBlockers(ctx, req, baseSHA); err != nil {
		return MergeResult{}, err
	}
	if err := rebaseOnto(ctx, req.WorktreePath, baseSHA, req.AuthorName, req.AuthorEmail); err != nil {
		return MergeResult{}, err
	}
	if ticket.AcceptanceCmd != "" {
		if err := runGatedAcceptance(ctx, req, ticket.AcceptanceCmd); err != nil {
			return MergeResult{}, err
		}
	}

	// Phase 2 (locked, fast): rebase only if target moved, run a quick compile
	// check if applicable, and fast-forward target.
	s.mergeMu.Lock()
	defer s.mergeMu.Unlock()

	if err := s.prepareTarget(ctx, target); err != nil {
		return MergeResult{}, err
	}
	nowSHA, err := gitText(ctx, s.repo, "rev-parse", "refs/heads/"+target)
	if err != nil {
		return MergeResult{}, err
	}
	if nowSHA != baseSHA {
		if err := rebaseOnto(ctx, req.WorktreePath, target, req.AuthorName, req.AuthorEmail); err != nil {
			return MergeResult{}, err
		}
		if ticket.AcceptanceCmd != "" {
			if quick := rebaseCheckCommand(req, ticket.FileScope); quick != "" {
				if err := runAcceptance(ctx, req.WorktreePath, quick); err != nil {
					return MergeResult{}, err
				}
			}
		}
	}
	sha, err := s.fastForward(ctx, target, req.Branch)
	if err != nil {
		return MergeResult{}, err
	}
	return MergeResult{CommitSHA: sha, MergedAt: time.Now()}, nil
}

// snapshotTarget briefly locks mergeMu to prepare target and read its current
// commit SHA so Phase 1 can commit, rebase, and test without holding the lock.
func (s *store) snapshotTarget(ctx context.Context, target string) (string, error) {
	s.mergeMu.Lock()
	defer s.mergeMu.Unlock()
	if err := s.prepareTarget(ctx, target); err != nil {
		return "", err
	}
	return gitText(ctx, s.repo, "rev-parse", "refs/heads/"+target)
}

// rebaseCheckCommand chooses the fast compile check to run inside mergeMu when
// the target branch moved while Phase 1 tests were running. Explicit
// req.RebaseCheck wins; otherwise a fast project compiler check is inferred
// when available.
func rebaseCheckCommand(req MergeRequest, scope []string) string {
	if cmd := strings.TrimSpace(req.RebaseCheck); cmd != "" {
		return cmd
	}
	// Prefer a package-scoped tsconfig.json when the ticket touched one package.
	if tsc := findTSC(req.WorktreePath); tsc != "" {
		for _, entry := range scope {
			dir := strings.TrimSuffix(filepath.ToSlash(entry), "/")
			cfg := filepath.Join(req.WorktreePath, filepath.FromSlash(dir), "tsconfig.json")
			if info, err := os.Stat(cfg); err == nil && !info.IsDir() {
				return fmt.Sprintf("%q --noEmit -p %q", tsc, filepath.Join(dir, "tsconfig.json"))
			}
		}
		if info, err := os.Stat(filepath.Join(req.WorktreePath, "tsconfig.json")); err == nil && !info.IsDir() {
			return fmt.Sprintf("%q --noEmit", tsc)
		}
	}
	if _, err := os.Stat(filepath.Join(req.WorktreePath, "go.mod")); err == nil {
		if _, err := exec.LookPath("go"); err == nil {
			return "go build ./..."
		}
	}
	if _, err := os.Stat(filepath.Join(req.WorktreePath, "Cargo.toml")); err == nil {
		if _, err := exec.LookPath("cargo"); err == nil {
			return "cargo check"
		}
	}
	return ""
}

func findTSC(worktree string) string {
	local := filepath.Join(worktree, "node_modules", ".bin", "tsc")
	if info, err := os.Stat(local); err == nil && !info.IsDir() {
		return local
	}
	if p, err := exec.LookPath("tsc"); err == nil {
		return p
	}
	return ""
}

// targetOf returns the branch a request lands on.
func (s *store) targetOf(req MergeRequest) string {
	if t := strings.TrimSpace(req.Target); t != "" {
		return t
	}
	return s.mainBranch
}

// prepareTarget makes sure the target can be landed on. Main must be the
// branch checked out in the main checkout, because a fast-forward merge
// changes whatever is checked out. Any other target is created from main the
// first time it is needed.
func (s *store) prepareTarget(ctx context.Context, target string) error {
	if target == s.mainBranch {
		return s.requireOnMain(ctx)
	}
	if !branchName.MatchString(target) {
		return fmt.Errorf("invalid target branch %q", target)
	}
	if _, err := git(ctx, s.repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+target); err == nil {
		return nil
	}
	if _, err := git(ctx, s.repo, "branch", target, s.mainBranch); err != nil {
		return fmt.Errorf("create the %s branch from %s: %w", target, s.mainBranch, err)
	}
	return nil
}

// fastForward moves the target branch to the ticket branch, refusing anything
// that is not a pure fast-forward. It returns the new commit.
func (s *store) fastForward(ctx context.Context, target, branch string) (string, error) {
	if target == s.mainBranch {
		if _, err := git(ctx, s.repo, "merge", "--ff-only", "--quiet", branch); err != nil {
			return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
		}
		return gitText(ctx, s.repo, "rev-parse", "HEAD")
	}
	// The target is not checked out, so its ref is moved directly. update-ref
	// with the old value only succeeds if nobody moved the branch meanwhile.
	old, err := gitText(ctx, s.repo, "rev-parse", "refs/heads/"+target)
	if err != nil {
		return "", err
	}
	next, err := gitText(ctx, s.repo, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, s.repo, "merge-base", "--is-ancestor", old, next); err != nil {
		return "", fmt.Errorf("%w: %s is not a fast-forward of %s", ErrMergeConflict, branch, target)
	}
	if _, err := git(ctx, s.repo, "update-ref", "refs/heads/"+target, next, old); err != nil {
		return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	return next, nil
}

func validateMergeRequest(req MergeRequest) error {
	switch {
	case req.TicketID == "" || req.WorktreePath == "" || strings.TrimSpace(req.Message) == "":
		return errors.New("merge request needs a ticket id, a worktree path and a commit message")
	case !branchName.MatchString(req.Branch):
		return fmt.Errorf("invalid branch name %q", req.Branch)
	}
	return nil
}

// find loads one ticket fresh from the file.
func (s *store) find(id string) (Ticket, error) {
	tickets, err := s.ListTickets()
	if err != nil {
		return Ticket{}, err
	}
	index := slices.IndexFunc(tickets, func(t Ticket) bool { return t.ID == id })
	if index < 0 {
		return Ticket{}, fmt.Errorf("%w: %q", ErrUnknownTicket, id)
	}
	return tickets[index], nil
}

// requireOnMain checks the main checkout is on the main branch. A fast-forward
// merge changes whatever branch is checked out, so landing on the wrong one
// would be a quiet disaster.
func (s *store) requireOnMain(ctx context.Context) error {
	current, err := gitText(ctx, s.repo, "branch", "--show-current")
	if err != nil {
		return err
	}
	if current != s.mainBranch {
		return fmt.Errorf("%w: %s is on %q, expected %q", ErrNotOnMain, s.repo, current, s.mainBranch)
	}
	return nil
}

// rebaseOnto replays the ticket's commits on top of the latest target. Scope
// locks keep tickets apart, so this normally succeeds without conflicts. If it
// does not, the rebase is aborted and the branch is left as it was.
func rebaseOnto(ctx context.Context, worktree, target, authorName, authorEmail string) error {
	if _, err := gitAsAuthor(ctx, worktree, authorName, authorEmail, "rebase", target); err != nil {
		git(ctx, worktree, "rebase", "--abort")
		return fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	return nil
}

// RevertCommit undoes a commit on main with `git revert`, which adds a new
// commit rather than rewriting history.
//
// Like every other change, the revert is made on a temporary branch in its own
// worktree and then fast-forwarded onto main. Nothing is ever committed
// straight onto main, which keeps it compatible with repositories that forbid
// that, and the main checkout is not disturbed until the final fast-forward.
func (s *store) RevertCommit(ctx context.Context, sha string) error {
	if s.repo == "" {
		return ErrNoRepo
	}
	if !commitHash.MatchString(sha) {
		return fmt.Errorf("invalid commit hash %q", sha)
	}

	s.mergeMu.Lock()
	defer s.mergeMu.Unlock()

	if err := s.requireOnMain(ctx); err != nil {
		return err
	}
	full, err := gitText(ctx, s.repo, "rev-parse", "--verify", sha+"^{commit}")
	if err != nil {
		return err
	}
	subject, err := gitText(ctx, s.repo, "log", "-1", "--format=%s", full)
	if err != nil {
		return err
	}

	folder, err := os.MkdirTemp("", "atrui-revert-")
	if err != nil {
		return fmt.Errorf("create revert folder: %w", err)
	}
	worktree, branch := filepath.Join(folder, "wt"), "atrui/revert-"+full[:12]
	if _, err := git(ctx, s.repo, "worktree", "add", "-q", "-b", branch, worktree, s.mainBranch); err != nil {
		os.RemoveAll(folder)
		return err
	}
	// Always remove the temporary worktree and branch, even after a failure.
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		git(cleanup, s.repo, "worktree", "remove", "--force", worktree)
		git(cleanup, s.repo, "branch", "-D", branch)
		os.RemoveAll(folder)
	}()

	if _, err := gitAs(ctx, worktree, "revert", "--no-commit", full); err != nil {
		git(ctx, worktree, "revert", "--abort")
		return err
	}
	if _, err := gitAs(ctx, worktree, "commit", "--quiet", "-m", revertSubject(subject), "-m", "This reverts commit "+full+"."); err != nil {
		return err
	}
	if _, err := git(ctx, s.repo, "merge", "--ff-only", "--quiet", branch); err != nil {
		return fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	return nil
}

// revertSubject builds a Conventional Commits subject for a revert, at most 72
// characters long.
func revertSubject(original string) string {
	subject := "revert: " + original
	if len(subject) > 72 {
		subject = subject[:69] + "..."
	}
	return subject
}

// RecentCommits reads the newest commits on main. A repository with no commits
// yet simply has no history; that is not an error.
func (s *store) RecentCommits(limit int) ([]Commit, error) {
	if s.repo == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 10
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Fields are separated by 0x1f and commits by 0x1e, which never occur in text.
	const format = "%H%x1f%s%x1f%aI%x1f%(trailers:key=Atrui-Ticket,valueonly)%x1e"
	out, err := git(ctx, s.repo, "log", "-n", fmt.Sprint(limit), "--format="+format, s.mainBranch, "--")
	if err != nil {
		if noHistory(err) {
			return nil, nil
		}
		return nil, err
	}

	var commits []Commit
	for _, record := range strings.Split(out, "\x1e") {
		fields := strings.Split(strings.TrimSpace(record), "\x1f")
		if len(fields) < 3 || fields[0] == "" {
			continue
		}
		at, _ := time.Parse(time.RFC3339, fields[2])
		c := Commit{SHA: fields[0], Subject: fields[1], At: at}
		if len(fields) > 3 {
			c.TicketID = strings.TrimSpace(fields[3])
		}
		commits = append(commits, c)
	}
	return commits, nil
}

func noHistory(err error) bool {
	msg := err.Error()
	for _, phrase := range []string{"unknown revision", "bad revision", "does not have any commits", "ambiguous argument", "bad default revision"} {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return false
}

// runGatedAcceptance runs the acceptance command once the request's test gate
// (if it has one) has a free place. The place is held only while the command
// runs, and the wait is not counted against the command's own time limit.
func runGatedAcceptance(ctx context.Context, req MergeRequest, command string) error {
	if req.TestGate != nil {
		release, err := req.TestGate.Acquire(ctx)
		if err != nil {
			return fmt.Errorf("could not get a place to run the acceptance command: %w", err)
		}
		defer release()
	}
	if req.Setup != "" {
		if err := runCommand(ctx, req.WorktreePath, req.Setup, true); err != nil {
			return err
		}
	}
	return runAcceptance(ctx, req.WorktreePath, command)
}
