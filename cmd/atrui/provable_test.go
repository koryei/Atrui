package main

import (
	"strings"
	"testing"
)

func TestTitlesThatAskForLiveProofGoToAPerson(t *testing.T) {
	for _, title := range []string{
		"Deliver webhooks from a real outside service",
		"Verify the daemon on a real Windows machine",
		"Manually verify the checkout flow",
		"Run the signup against the live production API",
		"Confirm delivery in the real world",
	} {
		if !needsPerson(title) {
			t.Errorf("%q should be left for a person", title)
		}
	}
}

func TestTitlesThatBuildAndTestLocallyStayWithTheAgents(t *testing.T) {
	for _, title := range []string{
		"Write the webhook sender with a test against a local fake server",
		"Add a mock payment provider and cover the retry path",
		"Harden page sub-requests",
		"Fix browser_type Enter handling",
		"Verify daemon schedules", // plain verbs are fine without a live target
		"Simulate a real outside service with a stub",
	} {
		if needsPerson(title) {
			t.Errorf("%q should stay a task", title)
		}
	}
}

func TestPersonCheckLinesAreTakenOutOfTheAnswer(t *testing.T) {
	rest, checks := splitPersonChecks("NEW_TICKET: Add sender | a.ts\nPERSON_CHECK: Open a real webhook in Stripe test mode\n  PERSON_CHECK:  Confirm on Windows  \nPERSON_CHECK:\nthanks")
	if len(checks) != 2 || checks[0] != "Open a real webhook in Stripe test mode" || checks[1] != "Confirm on Windows" {
		t.Fatalf("checks = %q", checks)
	}
	if strings.Contains(rest, "PERSON_CHECK") || !strings.Contains(rest, "NEW_TICKET: Add sender") || !strings.Contains(rest, "thanks") {
		t.Errorf("rest = %q", rest)
	}
}

func TestThePlannerIsToldToKeepTasksProvable(t *testing.T) {
	for _, want := range []string{"PERSON_CHECK:", "local fake", "project's own test command"} {
		if !strings.Contains(sliceInstructions, want) {
			t.Errorf("planner instructions miss %q", want)
		}
	}
}

// The Remy case: a planner that proposes a live-verification task. The task
// never reaches the queue and the person gets it as a checklist item.
func TestALiveTaskBecomesAChecklistItemNotATicket(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "a.txt"))
	f.o.repo = f.repo
	log := newGoalLog(f.repo)
	if err := log.append(goalRecord{ID: "g1", Title: "Finish V1", State: goalPlanned}); err != nil {
		t.Fatal(err)
	}

	answer := "NEW_TICKET: Write the webhook sender | src/webhooks.ts\n" +
		"NEW_TICKET: Deliver webhooks from a real outside service | src/live.ts\n" +
		"PERSON_CHECK: Open a real webhook from Stripe test mode and confirm it arrives"
	out, queued := f.o.applyAnswer("g1", "g1", ticketDefaults{}, answer)

	if len(queued) != 1 {
		t.Fatalf("queued %v, want only the sender", queued)
	}
	if strings.Contains(out, "PERSON_CHECK") || !strings.Contains(out, "left for a person") {
		t.Errorf("answer = %q", out)
	}
	goals, err := log.list()
	if err != nil || len(goals) != 1 {
		t.Fatalf("goals = %+v, %v", goals, err)
	}
	if len(goals[0].Checks) != 2 {
		t.Errorf("checks = %q, want both the marked line and the live task", goals[0].Checks)
	}
}
