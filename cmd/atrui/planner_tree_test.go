package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
)

// The planner is given the project's real paths, so it can name a file that
// exists instead of guessing at one.
func TestThePlannerIsGivenTheProjectsRealPaths(t *testing.T) {
	got := fileListForPlanner("apps/cli/src/currency.ts\napps/cli/src/currency.test.ts\npackage.json\n")

	for _, want := range []string{"apps/cli/src/currency.ts", "apps/cli/src/currency.test.ts", "package.json"} {
		if !strings.Contains(got, want) {
			t.Errorf("the planner was not shown %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "copy them exactly") {
		t.Errorf("the list does not say the paths are the real ones:\n%s", got)
	}
}

// A huge repository is capped, and the cap is stated rather than hidden.
func TestALargeRepositoryIsCappedAndSaysSo(t *testing.T) {
	var b strings.Builder
	for i := range projectFilesShown + 25 {
		fmt.Fprintf(&b, "src/file%03d.go\n", i)
	}
	got := fileListForPlanner(b.String())

	if n := strings.Count(got, "src/file"); n != projectFilesShown {
		t.Errorf("the planner was shown %d paths, want the cap of %d", n, projectFilesShown)
	}
	if !strings.Contains(got, "… and 25 more files") {
		t.Errorf("the cap is not stated:\n%s", got)
	}
}

// A project with no files yet adds nothing, rather than an empty heading.
func TestAProjectWithNoFilesAddsNoSection(t *testing.T) {
	if got := fileListForPlanner("  \n\n"); got != "" {
		t.Errorf("an empty listing produced %q", got)
	}
}

// A task that names no file cannot write anything, so it is dropped instead of
// being run, paid for and thrown away.
func TestATaskThatNamesNoFileIsDropped(t *testing.T) {
	o := &orchestrator{}
	var queued []string
	text, ids := o.applyAnswerTo(func(ticket blackboard.Ticket) error {
		queued = append(queued, ticket.Title)
		return nil
	}, "g1", "g1", ticketDefaults{}, "NEW_TICKET: Finish remaining v1.0 features\nNEW_TICKET: Add the report | report.txt")

	if len(ids) != 1 || len(queued) != 1 || queued[0] != "Add the report" {
		t.Fatalf("queued %v, want only the task that named a file", queued)
	}
	if !strings.Contains(text, "dropped a task that named no file") {
		t.Errorf("the answer does not say what was dropped:\n%s", text)
	}
}
