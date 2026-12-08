package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
)

// portfolioFile is the running record of shipped milestones in a project.
const portfolioFile = "PORTFOLIO.md"

// writePortfoliosOnMilestone listens for finished milestones and records each
// one in the project's PORTFOLIO.md, until ctx ends.
func (f *fleet) writePortfoliosOnMilestone(ctx context.Context) {
	events, cancel := f.bus.Subscribe(16, bus.EventMilestoneShipped)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				// The bus closed the subscription; nothing more will come.
				return
			}
			r, err := f.runByName(ev.Project)
			if err != nil {
				continue
			}
			if err := r.orch.writePortfolio(time.Now()); err != nil {
				r.orch.logf("could not write %s: %v", portfolioFile, err)
			}
		}
	}
}

// writePortfolio adds a summary of the finished tickets to PORTFOLIO.md.
// Only facts the board holds are written: a ticket is listed as verified when
// it is done, which the work loop only allows after its acceptance command
// passed. Nothing is estimated.
func (o *orchestrator) writePortfolio(now time.Time) error {
	var done []blackboard.Ticket
	for _, t := range o.ticketList() {
		if t.Status == blackboard.StatusDone {
			done = append(done, t)
		}
	}
	if len(done) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Milestone shipped %s\n\n%d tickets merged, each after its checks passed.\n\n", now.UTC().Format("2006-01-02 15:04 UTC"), len(done))
	for _, t := range done {
		check := "no acceptance command"
		if t.AcceptanceCmd != "" {
			check = "passed `" + t.AcceptanceCmd + "`"
		}
		fmt.Fprintf(&b, "- %s: %s (%s)\n", t.ID, t.Title, check)
	}
	path := filepath.Join(o.repo, portfolioFile)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(b.String())
	return err
}
