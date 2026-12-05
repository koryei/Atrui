package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
)

// goalFacts is everything the reviewer is told about a goal at the end of a
// wave: what was asked, what exists, what the checks said. It is gathered from
// the repository and the board, never from the agents' own claims.
type goalFacts struct {
	goal      string
	files     []fileChange
	tasks     string
	checks    qaChecks
	warnings  []string
	leftovers []leftover
	unused    []leftover
	listing   string
	refs      string
	defaults  ticketDefaults
	// err is set when the checks themselves could not be run on this computer.
	err error
}

// maxFactsBytes keeps the question small enough to be cheap and to fit the
// model's room.
const maxFactsBytes = 12 << 10

// text is the question the reviewer reads.
func (f goalFacts) text() string {
	var b strings.Builder
	b.WriteString("Goal: " + f.goal + "\n")
	if f.refs != "" {
		b.WriteString("\nAttached reference material:\n" + f.refs + "\n")
	}
	if f.listing != "" {
		b.WriteString("\nFiles in the project:\n" + f.listing + "\n")
	}
	if len(f.files) > 0 {
		b.WriteString("\nFiles this goal changed:\n" + describeFiles(f.files))
	}
	b.WriteString("\nTasks so far:\n" + f.tasks)
	b.WriteString("\nBuild and tests:\n" + f.checkSummary() + "\n")
	if len(f.leftovers) > 0 {
		b.WriteString("\nLeftover marks the goal added (TODO, placeholder text, not implemented):\n" + describeLeftovers(f.leftovers))
	}
	if len(f.unused) > 0 {
		b.WriteString("\nInterface files nothing uses:\n" + describeLeftovers(f.unused))
	}
	if len(f.warnings) > 0 {
		b.WriteString("\nWarnings printed:\n- " + strings.Join(f.warnings, "\n- ") + "\n")
	}
	return shorten(b.String(), maxFactsBytes)
}

func (f goalFacts) checkSummary() string {
	c := f.checks
	switch {
	case c.failed():
		return c.failureText()
	case !c.BuildRan && !c.TestsRan:
		return "The project has no build or test command Atrui could run."
	}
	var parts []string
	if c.BuildRan {
		parts = append(parts, "the build passed")
	}
	if c.TestsRan {
		parts = append(parts, "all tests passed")
	}
	return strings.Join(parts, " and ") + "."
}

func describeLeftovers(list []leftover) string {
	var b strings.Builder
	for _, l := range list {
		fmt.Fprintf(&b, "%s: %s\n", l.File, shorten(l.Line, 160))
	}
	return b.String()
}

// describeTasks lists every task of a goal with its result, so the reviewer
// sees what was done and what got stuck (and why). Tasks that a later wave took
// over are not listed as stuck again.
func describeTasks(tickets []blackboard.Ticket) string {
	var b strings.Builder
	for _, t := range tickets {
		switch {
		case t.Status == blackboard.StatusDone:
			fmt.Fprintf(&b, "- done (wave %d): %s\n", max(t.Wave, 1), t.Title)
		case t.Status == blackboard.StatusBlocked && strings.HasSuffix(t.Note, handledMark):
			continue
		case t.Status == blackboard.StatusBlocked:
			fmt.Fprintf(&b, "- STUCK (wave %d): %s - %s\n", max(t.Wave, 1), t.Title, shorten(firstLine(t.Note), 200))
		default:
			fmt.Fprintf(&b, "- %s: %s\n", t.Status, t.Title)
		}
	}
	return b.String()
}

// goalCommitsOf finds the commits of a goal's finished tasks on the branch the
// work lands on. They are read from git (each merge carries an Atrui-Ticket
// line), so they survive a restart that lost the event log.
func (o *orchestrator) goalCommitsOf(ctx context.Context, branch string, tickets []blackboard.Ticket) []string {
	var shas []string
	for _, t := range tickets {
		if t.Status != blackboard.StatusDone {
			continue
		}
		out, err := o.run(ctx, "git", "log", branch, "--format=%H", "-E", "--grep", "Atrui-Ticket: "+regexp.QuoteMeta(t.ID)+"$")
		if err != nil {
			continue
		}
		if fields := strings.Fields(out); len(fields) > 0 {
			shas = append(shas, fields[0])
		}
	}
	return shas
}

// gatherFacts runs the build and tests on the tip of the branch and reads
// everything else the reviewer needs.
func (o *orchestrator) gatherFacts(ctx context.Context, rec goalRecord, tickets []blackboard.Ticket, tip string) goalFacts {
	branch := ifEmptyString(o.cfg.Stage, "main")
	goal := ifEmptyString(rec.Text, rec.Title)
	f := goalFacts{goal: goal, tasks: describeTasks(tickets)}

	var refs []reference
	reader := newReferenceReader(o.repo)
	if files, err := reader.files(goal); err == nil {
		refs = files
	}
	if len(refs) > 0 {
		f.refs = describeReferences(refs, 6<<10)
	}
	description := "The goal this task belongs to: " + goal
	if f.refs != "" {
		description += "\n\nReference material the person attached:\n" + describeReferences(refs, taskReferenceBytes)
	}
	f.defaults = ticketDefaults{Description: description, AcceptanceCmd: projectCheck(o.repo)}

	if listing, err := o.run(ctx, "git", "ls-tree", "-r", "--name-only", tip); err == nil {
		lines := strings.Fields(listing)
		if len(lines) > projectFilesShown*2 {
			lines = append(lines[:projectFilesShown*2], "… and more")
		}
		f.listing = strings.Join(lines, "\n")
	}

	shas := o.goalCommitsOf(ctx, branch, tickets)
	f.files = o.goalFiles(ctx, shas)
	f.checks, f.err = o.runQAChecks(ctx, tip)
	if f.err != nil {
		return f
	}
	f.warnings = warningsIn(f.checks.output())
	f.leftovers = o.scanLeftovers(ctx, shas, tip)
	f.unused = o.unusedComponents(ctx, shas, tip)
	return f
}
