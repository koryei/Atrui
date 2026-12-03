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

// prepareStage makes sure the stage branch exists before any work starts. It
// begins at main, so the first tickets build on what is already there.
func (o *orchestrator) prepareStage(ctx context.Context) error {
	if o.cfg.Stage == "" {
		return nil
	}
	if _, err := o.run(ctx, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+o.cfg.Stage); err == nil {
		return nil
	}
	if _, err := o.run(ctx, "git", "branch", o.cfg.Stage, "main"); err != nil {
		return fmt.Errorf("create the %s branch: %w", o.cfg.Stage, err)
	}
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
	if o.cfg.Remote != "" {
		if _, err := o.run(ctx, "git", "push", o.cfg.Remote, o.cfg.Stage); err != nil {
			o.logf("could not push %s: %v", o.cfg.Stage, err)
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
