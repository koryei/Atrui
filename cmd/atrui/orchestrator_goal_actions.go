package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

// The two one-tap controls on a finished goal. Both are refused unless the
// goal is really finished, and neither can be used twice.

// finishedGoal loads a goal and checks it may be undone or shipped.
func (o *orchestrator) finishedGoal(id string) (goalRecord, error) {
	rec, ok := newGoalLog(o.repo).find(id)
	switch {
	case !ok:
		return goalRecord{}, web.ErrNotFound
	case rec.Completed.IsZero():
		return rec, errors.New("this goal is not finished yet. Wait until all of its tasks are done")
	case !rec.RolledBack.IsZero():
		return rec, errors.New("this goal was already undone")
	case !rec.Shipped.IsZero():
		return rec, errors.New("this goal was already sent to main. Undo it there, with a revert pull request")
	}
	return rec, nil
}

// rollbackGoal undoes every commit the goal made, in one new commit on the
// branch the work was saved to. All or nothing: if later work builds on the
// goal, nothing changes and the person is told why.
func (o *orchestrator) rollbackGoal(ctx context.Context, id, by string) (string, error) {
	rec, err := o.finishedGoal(id)
	if err != nil {
		return "", err
	}
	commits := o.goalCommits(id)
	if len(commits) == 0 {
		return "", errors.New("Atrui has no saved changes for this goal, so there is nothing to undo")
	}
	branch := ifEmptyString(o.cfg.Stage, "main")
	tip, err := o.board.RevertCommits(ctx, blackboard.RevertRequest{
		Branch: branch, Commits: commits, Subject: "undo goal: " + rec.Title,
		Body: "Undone from the dashboard" + byClause(by) + ".",
	})
	switch {
	case errors.Is(err, blackboard.ErrCannotRevert):
		return "", errors.New("later changes build on this goal, so it cannot be undone cleanly. Nothing was changed")
	case errors.Is(err, blackboard.ErrNotOnMain):
		return "", errors.New("the project folder is not on main right now, so nothing was changed. Switch it back to main and try again")
	case err != nil:
		return "", fmt.Errorf("could not undo the goal: %w", err)
	}

	if _, err := newGoalLog(o.repo).update(id, func(r *goalRecord) { r.RolledBack, r.RolledBackBy = time.Now(), by }); err != nil {
		o.logf("goal %s was undone but could not be marked: %v", id, err)
	}
	o.publish(bus.EventGoalRolledBack, "", rec.Title, map[string]any{"thread": id, "by": by, "commits": len(commits), "sha": tip})
	o.pushStageNow(ctx)
	return fmt.Sprintf("Undid “%s”: %s removed in one new commit (%s).", rec.Title, plural(len(commits), "change"), shortSHA(tip)), nil
}

// pushStageNow sends the stage branch to the remote after an undo, so the
// remote copy matches. A failure is logged: the undo itself is done.
func (o *orchestrator) pushStageNow(ctx context.Context) {
	if o.cfg.Stage == "" || o.cfg.Remote == "" {
		return
	}
	o.stage.mu.Lock()
	defer o.stage.mu.Unlock()
	if _, err := o.run(ctx, "git", "push", o.cfg.Remote, o.cfg.Stage); err != nil {
		o.logf("could not push %s after the undo: %v%s", o.cfg.Stage, err, pushHint(err))
	}
}

// shipGoal sends just this goal's commits to main through a pull request, so
// the other goals waiting on stage are not dragged along. Nothing is pushed to
// main itself; with promote mode "merge" the pull request is merged too.
func (o *orchestrator) shipGoal(ctx context.Context, id, by string) (string, error) {
	rec, err := o.finishedGoal(id)
	if err != nil {
		return "", err
	}
	switch {
	case o.cfg.Stage == "":
		return "", errors.New("this project saves straight to main, so there is nothing to send")
	case o.cfg.Remote == "":
		return "", errors.New("sending work to main needs a GitHub remote, and this project has none. The work stays safe on the stage branch")
	}
	commits, err := o.oldestFirst(ctx, o.goalCommits(id))
	if err != nil || len(commits) == 0 {
		return "", errors.New("Atrui has no saved changes for this goal, so there is nothing to send")
	}

	o.stage.mu.Lock() // one push or pull request at a time
	defer o.stage.mu.Unlock()

	branch := "atrui/ship-" + id
	link, err := o.openShipRequest(ctx, rec, branch, commits, by)
	if err != nil {
		return "", err
	}
	if _, err := newGoalLog(o.repo).update(id, func(r *goalRecord) { r.Shipped, r.ShippedBy, r.ShipURL = time.Now(), by, link }); err != nil {
		o.logf("goal %s was sent but could not be marked: %v", id, err)
	}
	o.publish(bus.EventGoalShipped, "", rec.Title, map[string]any{"thread": id, "by": by, "url": link, "commits": len(commits)})
	if o.cfg.PromoteMode == "merge" {
		return fmt.Sprintf("Sent “%s” to main and merged it: %s", rec.Title, link), nil
	}
	return fmt.Sprintf("Sent “%s” to main as a pull request. Merge it when you are ready: %s", rec.Title, link), nil
}

// openShipRequest copies the goal's commits onto a fresh branch from main,
// pushes it and opens the pull request. The copy is made in a temporary
// folder, so the project folder is never disturbed.
func (o *orchestrator) openShipRequest(ctx context.Context, rec goalRecord, branch string, commits []string, by string) (string, error) {
	base := "main"
	if _, err := o.run(ctx, "git", "fetch", o.cfg.Remote, "main"); err == nil {
		base = o.cfg.Remote + "/main"
	}
	folder, err := os.MkdirTemp("", "atrui-ship-")
	if err != nil {
		return "", errors.New("could not make a folder to prepare the pull request")
	}
	defer os.RemoveAll(folder)
	work := filepath.Join(folder, "code")
	if _, err := o.run(ctx, "git", "worktree", "add", "-q", "-b", branch, work, base); err != nil {
		return "", fmt.Errorf("could not prepare the pull request: %s", firstLine(err.Error()))
	}
	cleanup := context.WithoutCancel(ctx)
	defer func() {
		o.run(cleanup, "git", "worktree", "remove", "--force", work)
		o.run(cleanup, "git", "branch", "-D", branch)
	}()

	pick := append(o.identityArgs(ctx), "cherry-pick")
	if _, err := o.runIn(ctx, work, "git", append(pick, commits...)...); err != nil {
		o.runIn(cleanup, work, "git", "cherry-pick", "--abort")
		return "", errors.New("this goal builds on earlier work that is only on stage, so it cannot go to main alone. Nothing was sent. Promote the whole stage branch instead")
	}
	if _, err := o.run(ctx, "git", "push", o.cfg.Remote, branch); err != nil {
		return "", fmt.Errorf("could not push the branch: %s%s", firstLine(err.Error()), pushHint(err))
	}
	title := shorten("feat: "+rec.Title, 72)
	body := "Sent to main from the Atrui dashboard" + byClause(by) + ".\n\n" +
		"It holds only the changes made for this goal: “" + rec.Title + "”. Every commit passed its own check before it was saved.\n\nOpened by Atrui."
	out, err := o.run(ctx, "gh", "pr", "create", "--base", "main", "--head", branch, "--title", title, "--body", body)
	if err != nil {
		return "", fmt.Errorf("the branch was pushed but the pull request could not be opened: %s", firstLine(err.Error()))
	}
	link := lastWebAddress(out)
	if link == "" {
		link = strings.TrimSpace(out)
	}
	if o.cfg.PromoteMode == "merge" {
		if _, err := o.run(ctx, "gh", "pr", "merge", link, "--merge"); err != nil {
			o.logf("opened %s but could not merge it: %v", link, err)
		}
	}
	return link, nil
}

// oldestFirst puts commits in the order they were made, which is the order
// they must be copied in.
func (o *orchestrator) oldestFirst(ctx context.Context, commits []string) ([]string, error) {
	if len(commits) == 0 {
		return nil, nil
	}
	history, err := o.run(ctx, "git", "rev-list", "--topo-order", "--reverse", "refs/heads/"+o.cfg.Stage)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, c := range commits {
		want[c] = true
	}
	var ordered []string
	for _, sha := range strings.Fields(history) {
		if want[sha] {
			ordered = append(ordered, sha)
		}
	}
	if len(ordered) != len(want) {
		return nil, errors.New("some of the goal's commits are not on stage")
	}
	return ordered, nil
}

// identityArgs gives git a name to commit as when this machine has none set.
func (o *orchestrator) identityArgs(ctx context.Context) []string {
	if email, _ := o.run(ctx, "git", "config", "user.email"); strings.TrimSpace(email) != "" {
		return nil
	}
	return []string{"-c", "user.name=Atrui", "-c", "user.email=atrui@localhost"}
}

// runIn is run in another folder.
func (o *orchestrator) runIn(ctx context.Context, dir, name string, args ...string) (string, error) {
	if o.cfg.Run != nil {
		return o.cfg.Run(ctx, dir, name, args...)
	}
	return execRunner(ctx, dir, name, args...)
}

func byClause(by string) string {
	if by == "" {
		return ""
	}
	return " by " + by
}
