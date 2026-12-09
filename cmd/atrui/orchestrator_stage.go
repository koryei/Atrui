package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/koryei/atrui/internal/bus"
)

// stageState counts how many tickets have landed on the stage branch since
// the last promotion. The mutex also keeps stage pushes one at a time, so two
// workers never push (or open a pull request) at the same moment.
type stageState struct {
	mu     sync.Mutex
	greens int
}

// baseBranch reports the branch finished work is promoted into: the project's
// default branch. Stage branches from it, a promotion pull request targets it,
// so a project whose trunk is called "master" (or anything else the remote
// says) has to be asked rather than assumed.
//
// The remote's own answer wins, because that is the branch a merged pull
// request has to reach. A project with no remote, or one whose origin/HEAD was
// never set, falls back to main and then master, so a repository that calls its
// trunk "master" works on the first run instead of failing every git command
// with "unknown revision main".
//
// The answer is worked out once and remembered: it cannot change during a run,
// and every stage step needs it.
func (o *orchestrator) baseBranch(ctx context.Context) string {
	o.trunkOnce.Do(func() { o.trunk = o.detectBaseBranch(ctx) })
	return o.trunk
}

// detectBaseBranch asks git what the project's trunk is, and falls back to the
// two names almost every repository uses.
func (o *orchestrator) detectBaseBranch(ctx context.Context) string {
	if out, err := o.run(ctx, "git", "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		if name := strings.TrimPrefix(strings.TrimSpace(out), "refs/remotes/origin/"); name != "" {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if _, err := o.run(ctx, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
			return name
		}
	}
	// Nothing to look at yet: a fresh project with no commits. The name is only
	// used to create the first branch, which is what main would have been.
	return "main"
}

// prepareStage makes sure the stage branch exists and is not behind the
// project's trunk before any work starts.
//
//   - No stage yet: it is created at the trunk, so the first tickets build on
//     what is already there.
//   - Stage has nothing the trunk lacks (for example its work was promoted by a
//     merged pull request, or the trunk moved after a "git pull"): stage is
//     moved forward to the trunk. No work is lost, because every commit on
//     stage is already in the trunk. Skipping this left stage behind, and every
//     file the trunk had gained looked like a change the agent had made.
//   - Both have commits the other lacks: stage is left alone and a warning is
//     logged. Tickets build on stage, so they still land correctly; the pull
//     request from stage into the trunk may need its conflicts resolved by
//     hand.
func (o *orchestrator) prepareStage(ctx context.Context) error {
	if o.cfg.Stage == "" {
		return nil
	}
	trunk := o.baseBranch(ctx)
	ref := "refs/heads/" + o.cfg.Stage
	if _, err := o.run(ctx, "git", "rev-parse", "--verify", "--quiet", ref); err != nil {
		if _, err := o.run(ctx, "git", "branch", o.cfg.Stage, trunk); err != nil {
			return fmt.Errorf("create the %s branch: %w", o.cfg.Stage, err)
		}
		return nil
	}
	if _, err := o.run(ctx, "git", "merge-base", "--is-ancestor", trunk, ref); err == nil {
		return nil // stage already contains the trunk
	}
	if _, err := o.run(ctx, "git", "merge-base", "--is-ancestor", ref, trunk); err != nil {
		o.logf("warning: %s and %s have each moved on separately; tickets build on %s, and its pull request may need its conflicts resolved by hand", o.cfg.Stage, trunk, o.cfg.Stage)
		return nil
	}
	if _, err := o.run(ctx, "git", "branch", "-f", o.cfg.Stage, trunk); err != nil {
		return fmt.Errorf("bring %s up to date with %s: %w", o.cfg.Stage, trunk, err)
	}
	o.logf("%s was behind %s; moved it forward to %s", o.cfg.Stage, trunk, trunk)
	return nil
}

// afterStageMerge runs after a ticket landed on stage. It pushes stage to the
// remote (when there is one) and, after every PromoteEvery green merges,
// promotes stage to main through a pull request. Problems are logged and
// never fail the ticket: its work is already safe on the local stage branch.
func (o *orchestrator) afterStageMerge(ctx context.Context) {
	if o.cfg.Stage == "" {
		return
	}
	o.stage.mu.Lock()
	defer o.stage.mu.Unlock()

	o.stage.greens++
	if o.cfg.FullCheck != "" {
		// Tasks were only checked quickly, so nothing leaves this computer until
		// the whole suite has passed on stage (see stage_verify.go).
		o.requestVerify()
		return
	}
	if o.cfg.Remote != "" {
		if _, err := o.run(ctx, "git", "push", o.cfg.Remote, o.cfg.Stage); err != nil {
			o.logf("could not push %s: %v%s", o.cfg.Stage, err, pushHint(err))
		} else {
			o.publish(bus.EventStagePushed, "", "pushed "+o.cfg.Stage, nil)
		}
	}
	if o.cfg.PromoteEvery > 0 && o.stage.greens >= o.cfg.PromoteEvery {
		if o.promote(ctx) {
			o.stage.greens = 0
		}
	}
}

// promote opens a pull request from stage into the trunk and, only when the
// project asked for "merge", merges it. Nothing is ever pushed to the trunk
// directly. It reports whether the promotion went through.
func (o *orchestrator) promote(ctx context.Context) bool {
	if o.cfg.Remote == "" {
		o.logf("stage has %d green commits but there is no remote to open a pull request on", o.stage.greens)
		return false
	}
	title := "chore: promote " + strconv.Itoa(o.stage.greens) + " verified commits from " + o.cfg.Stage
	out, err := o.run(ctx, "gh", "pr", "create", "--base", o.baseBranch(ctx), "--head", o.cfg.Stage, "--title", title, "--body", o.promotionBody())
	if err != nil {
		o.logf("could not open the promotion pull request: %v", err)
		return false
	}
	url := strings.TrimSpace(out)
	if o.cfg.PromoteMode == "merge" {
		if _, err := o.run(ctx, "gh", "pr", "merge", url, "--merge"); err != nil {
			o.logf("opened %s but could not merge it: %v", url, err)
		}
	}
	o.publish(bus.EventStagePromoted, "", title, map[string]any{"url": url, "commits": o.stage.greens})
	o.logf("promotion: %s", url)
	return true
}

// promotionBody says what the commits on stage were checked with, so whoever
// reviews the pull request sees the command that actually ran.
//
// It names the project's own test command rather than "gofmt and go vet": a
// TypeScript, Rust or Python project is held to its own tests, and claiming a
// Go check on it would be untrue. A project with no tests Atrui could detect
// says so, instead of promising checks that never happened.
func (o *orchestrator) promotionBody() string {
	var b strings.Builder
	b.WriteString("Every commit on this branch passed its check before it landed.")
	if check := o.cfg.FullCheck; check != "" {
		b.WriteString("\n\nThe project's own check, run on this branch before it was pushed:\n\n    " + check)
	} else {
		b.WriteString(" Atrui found no test command for this project, so each commit was checked against its own task.")
	}
	b.WriteString("\n\nOpened by Atrui. Each commit message names the task it finished.")
	return b.String()
}

// pushHint explains the most common reason a push fails on a server: git has
// no GitHub login there. Finished work is safe on the local stage branch
// either way, so this is advice, not an error.
func pushHint(err error) string {
	text := err.Error()
	if strings.Contains(text, "could not read Username") || strings.Contains(text, "Authentication failed") {
		return " (this machine has no GitHub login: run `gh auth login`, or start with --no-stage; the work is safe on the local stage branch)"
	}
	return ""
}
