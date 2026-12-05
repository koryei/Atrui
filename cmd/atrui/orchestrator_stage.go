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

// prepareStage makes sure the stage branch exists and is not behind main
// before any work starts.
//
//   - No stage yet: it is created at main, so the first tickets build on what
//     is already there.
//   - Stage has nothing main lacks (for example its work was promoted by a
//     merged pull request, or main moved after a "git pull"): stage is moved
//     forward to main. No work is lost, because every commit on stage is
//     already in main. Skipping this left stage behind, and every file main
//     had gained looked like a change the agent had made.
//   - Both have commits the other lacks: stage is left alone and a warning is
//     logged. Tickets build on stage, so they still land correctly; the pull
//     request from stage into main may need its conflicts resolved by hand.
func (o *orchestrator) prepareStage(ctx context.Context) error {
	if o.cfg.Stage == "" {
		return nil
	}
	ref := "refs/heads/" + o.cfg.Stage
	if _, err := o.run(ctx, "git", "rev-parse", "--verify", "--quiet", ref); err != nil {
		if _, err := o.run(ctx, "git", "branch", o.cfg.Stage, "main"); err != nil {
			return fmt.Errorf("create the %s branch: %w", o.cfg.Stage, err)
		}
		return nil
	}
	if _, err := o.run(ctx, "git", "merge-base", "--is-ancestor", "main", ref); err == nil {
		return nil // stage already contains main
	}
	if _, err := o.run(ctx, "git", "merge-base", "--is-ancestor", ref, "main"); err != nil {
		o.logf("warning: %s and main have each moved on separately; tickets build on %s, and its pull request may need its conflicts resolved by hand", o.cfg.Stage, o.cfg.Stage)
		return nil
	}
	if _, err := o.run(ctx, "git", "branch", "-f", o.cfg.Stage, "main"); err != nil {
		return fmt.Errorf("bring %s up to date with main: %w", o.cfg.Stage, err)
	}
	o.logf("%s was behind main; moved it forward to main", o.cfg.Stage)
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

// promote opens a pull request from stage into main and, only when the
// project asked for "merge", merges it. Nothing is ever pushed to main
// directly. It reports whether the promotion went through.
func (o *orchestrator) promote(ctx context.Context) bool {
	if o.cfg.Remote == "" {
		o.logf("stage has %d green commits but there is no remote to open a pull request on", o.stage.greens)
		return false
	}
	title := "chore: promote " + strconv.Itoa(o.stage.greens) + " verified commits from " + o.cfg.Stage
	body := "Every commit on this branch passed gofmt, go vet and its acceptance command before it landed.\n\n" +
		"Opened by Atrui."
	out, err := o.run(ctx, "gh", "pr", "create", "--base", "main", "--head", o.cfg.Stage, "--title", title, "--body", body)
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
