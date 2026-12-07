package main

import (
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/web"
)

// The picture the orchestrator reads is built from the live status, and it is
// small: only what a person would want to know, because every line of it is
// paid for on every question.
func TestTheSnapshotCarriesWhatIsHappening(t *testing.T) {
	snap := snapshotOf(chatSample(), "shop")

	if snap.Project != "shop" {
		t.Errorf("the project is %q", snap.Project)
	}
	if snap.SpentTodayUSD != 1.5 || snap.DailyBudgetUSD != 6 {
		t.Errorf("the money is $%.2f of $%.2f", snap.SpentTodayUSD, snap.DailyBudgetUSD)
	}
	if len(snap.Goals) != 2 {
		t.Fatalf("got %d goals, want the project's 2", len(snap.Goals))
	}
	if snap.Goals[0].Title != "Add sign-in" || snap.Goals[0].State != "working" {
		t.Errorf("the first goal is %+v", snap.Goals[0])
	}
	if snap.Goals[0].Progress != "Wave 2 · 3 of 6 tasks merged" {
		t.Errorf("the progress line is %q", snap.Goals[0].Progress)
	}
	if len(snap.Problems) != 1 {
		t.Fatalf("got %d problems, want 1", len(snap.Problems))
	}
	if !strings.Contains(snap.Problems[0].Detail, "undefined: Check") {
		t.Errorf("the exact error was lost: %q", snap.Problems[0].Detail)
	}
	if snap.Problems[0].Ago == "" {
		t.Error("the problem has no age, so the answer cannot say when it happened")
	}
}

// A question about a project is answered about that project, not about every
// project at once.
func TestTheSnapshotIsAboutTheProjectAsked(t *testing.T) {
	st := chatSample()
	st.Projects = []web.ProjectView{{Name: "shop"}, {Name: "blog"}}
	st.Threads = append(st.Threads, web.ThreadView{ID: "g3", Title: "Write about Go", Project: "blog", State: "working"})

	snap := snapshotOf(st, "blog")
	if len(snap.Goals) != 1 || snap.Goals[0].Title != "Write about Go" {
		t.Errorf("the blog snapshot has %+v", snap.Goals)
	}
	// The problem belongs to a shop goal, so it is not blog's problem.
	if len(snap.Problems) != 0 {
		t.Errorf("the blog snapshot carries another project's problem: %+v", snap.Problems)
	}
}

// Only the last few problems are sent, because a person asking "why did that
// fail?" means the last one.
func TestOnlyTheRecentProblemsAreSent(t *testing.T) {
	st := web.Status{}
	for i := 0; i < maxChatProblems+4; i++ {
		st.Activity = append(st.Activity, web.ActivityView{Kind: "problem", Text: "snag"})
	}
	if got := len(snapshotOf(st, "").Problems); got != maxChatProblems {
		t.Errorf("got %d problems, want %d", got, maxChatProblems)
	}
}

// A project's "doing" line is the goal it is working on, so the orchestrator can
// say what another project is up to.
func TestAProjectSaysWhatItIsDoing(t *testing.T) {
	st := chatSample()
	st.Projects = []web.ProjectView{{Name: "shop"}, {Name: "blog"}}
	st.Threads = append(st.Threads, web.ThreadView{ID: "g3", Title: "Write about Go", Project: "blog", State: "working"})

	snap := snapshotOf(st, "shop")
	if len(snap.Projects) != 2 {
		t.Fatalf("got %d projects", len(snap.Projects))
	}
	if snap.Projects[1].Doing != "Write about Go" {
		t.Errorf("blog is doing %q", snap.Projects[1].Doing)
	}
}

// A goal that could not start because the tests already fail is carried into
// the picture, so the answer can offer the two ways out.
func TestTheSnapshotCarriesTheRecoveryChoice(t *testing.T) {
	st := chatSample()
	st.Recovery = &web.RecoveryView{Goal: "add billing", Message: "tests fail", BuildCmd: "go build ./..."}

	snap := snapshotOf(st, "shop")
	if snap.Recovery == nil {
		t.Fatal("the recovery choice was dropped")
	}
	if snap.Recovery.BuildCmd != "go build ./..." {
		t.Errorf("the build check is %q", snap.Recovery.BuildCmd)
	}
}

// The two ways out of failing tests are read before the model sees the line, so
// "fix the tests" is never read as a request to build something called "fix the
// tests".
func TestTheRecoveryChoiceIsReadFirst(t *testing.T) {
	cases := map[string]string{
		"1":                   recoveryFix,
		"2":                   recoveryGate,
		"fix the tests":       recoveryFix,
		"fix them first":      recoveryFix,
		"use the build":       recoveryGate,
		"use the build check": recoveryGate,
		"typecheck":           recoveryGate,
		"build check":         recoveryGate,
	}
	for line, want := range cases {
		got, ok := recoveryChoice(line)
		if !ok || got != want {
			t.Errorf("%q gave %q/%v, want %q", line, got, ok, want)
		}
	}

	// A request to build something is not a choice, however it starts.
	for _, line := range []string{"fix the footer", "build a login page", "add tests for the parser"} {
		if _, ok := recoveryChoice(line); ok {
			t.Errorf("%q was read as a recovery choice", line)
		}
	}
}

// A steering command that names a task means that task, not whichever one
// happens to be stuck.
func TestASteeringCommandCanNameItsTask(t *testing.T) {
	tickets := []blackboard.Ticket{
		{ID: "t1", Title: "Write the login form", Status: blackboard.StatusBlocked},
		{ID: "t2", Title: "Check passwords", Status: blackboard.StatusInProgress},
	}

	got, ok := pickTask(tickets, "Check passwords", "skip the password check")
	if !ok || got.ID != "t2" {
		t.Errorf("named task gave %q/%v, want t2", got.ID, ok)
	}

	// With nothing named, the stuck task is the one in the way.
	got, ok = pickTask(tickets, "", "skip")
	if !ok || got.ID != "t1" {
		t.Errorf("unnamed task gave %q/%v, want the blocked one", got.ID, ok)
	}
}

// chatSample is a workspace with one goal building, one waiting for a person,
// and one thing that went wrong.
func chatSample() web.Status {
	now := time.Now()
	return web.Status{
		Threads: []web.ThreadView{
			{ID: "g1", Title: "Add sign-in", Project: "shop", State: "working", Progress: "Wave 2 · 3 of 6 tasks merged"},
			{ID: "g2", Title: "Speed up search", Project: "shop", State: "needs you"},
		},
		Activity: []web.ActivityView{
			{At: now, Kind: "work", Text: "Writing internal/auth"},
			{At: now.Add(-time.Minute), Kind: "problem", Thread: "g2", Text: "Hit a snag on “Check passwords”, trying again", Detail: "exit status 1: login.go:42: undefined: Check"},
		},
		Budget: web.BudgetView{SpentTodayUSD: 1.5, DailyBudgetUSD: 6},
	}
}
