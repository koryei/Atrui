package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
)

// A goal that could not start is remembered, so the screen and the chat can
// offer the two ways out later.
func TestAFailedBaselineIsRememberedAsAChoice(t *testing.T) {
	var book recoveryBook
	book.remember(recoveryOffer{Goal: "g1", Project: "shop", Message: "the tests fail"})

	newest := book.newest()
	if newest == nil || newest.Goal != "g1" {
		t.Fatalf("newest = %+v", newest)
	}
	// Remembering the same goal again replaces it rather than adding a second.
	book.remember(recoveryOffer{Goal: "g1", Project: "shop", Message: "still failing"})
	if got := len(book.offers); got != 1 {
		t.Errorf("the book holds %d offers, want 1", got)
	}
	if got := book.newest().Message; got != "still failing" {
		t.Errorf("the newest message is %q", got)
	}
}

// Taking an offer removes it, so a choice cannot be made twice.
func TestTakingAChoiceRemovesIt(t *testing.T) {
	var book recoveryBook
	book.remember(recoveryOffer{Goal: "g1"})
	offer, ok := book.take("g1")
	if !ok || offer.Goal != "g1" {
		t.Fatalf("take = %+v, %v", offer, ok)
	}
	if _, ok := book.take("g1"); ok {
		t.Error("the same offer was taken twice")
	}
	if book.newest() != nil {
		t.Error("the book still holds an offer")
	}
}

// Dismissing an offer drops it without acting on it.
func TestDismissingAChoiceDropsIt(t *testing.T) {
	var book recoveryBook
	book.remember(recoveryOffer{Goal: "g1"})
	book.forget("g1")
	if book.newest() != nil {
		t.Error("a dismissed offer is still waiting")
	}
}

// The repair goal carries the exact failure output, because that is what the
// planner needs to fix the right thing.
func TestTheRepairGoalCarriesTheFailureOutput(t *testing.T) {
	text := repairGoalText(recoveryOffer{
		TestCmd: "go test ./...",
		Detail:  "--- FAIL: TestLogin\n    login_test.go:42: undefined: Check",
	})
	for _, want := range []string{
		"Fix the failing tests", "go test ./...",
		"undefined: Check", "login_test.go:42",
		"Do not add features",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the repair goal does not mention %q:\n%s", want, text)
		}
	}
}

// Choosing the build check writes it into the project's own test-cmd file, so
// the person does not have to touch a file or retype anything.
func TestChoosingTheBuildCheckWritesTheProjectsCheck(t *testing.T) {
	dir := t.TempDir()
	if err := writeTestCmd(dir, "go build ./..."); err != nil {
		t.Fatalf("writeTestCmd: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, stateDirName, testCmdFile))
	if err != nil {
		t.Fatalf("read the check: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "go build ./..." {
		t.Errorf("the saved check is %q", got)
	}
	// The saved command is what the project now uses, which is the whole point.
	if got := projectCheck(dir); got != "go build ./..." {
		t.Errorf("projectCheck = %q, want the saved command", got)
	}
}

// A changed check makes the memory of a passing commit meaningless, so it is
// dropped rather than letting a goal skip the tests it was never run against.
func TestChangingTheCheckForgetsAPassingCommit(t *testing.T) {
	var memo baselineMemo
	memo.remember("abc123")
	if !memo.seen("abc123") {
		t.Fatal("the memo did not remember the commit")
	}
	memo.forget()
	if memo.seen("abc123") {
		t.Error("the memo still trusts a commit after the check changed")
	}
}

// A goal's own gate stands in for the project's check, and only for that goal.
func TestAGateAppliesToOneGoalOnly(t *testing.T) {
	sw := &fleet{}
	sw.setGate("g1", "go build ./...")
	if got := sw.gateFor("g1"); got != "go build ./..." {
		t.Errorf("gateFor(g1) = %q", got)
	}
	if got := sw.gateFor("g2"); got != "" {
		t.Errorf("gateFor(g2) = %q, want no gate", got)
	}
	sw.setGate("g1", "")
	if got := sw.gateFor("g1"); got != "" {
		t.Errorf("the gate was not cleared: %q", got)
	}
}

// Every task of a gated goal is checked with the gate, instead of the project's
// usual check, because the usual check is what is broken.
func TestAGatedGoalChecksEveryTaskWithTheGate(t *testing.T) {
	tasks := filepath.Join(t.TempDir(), "TASKS.jsonl")
	if err := os.WriteFile(tasks, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	board, err := blackboard.Open(tasks)
	if err != nil {
		t.Fatalf("open the board: %v", err)
	}
	o := &orchestrator{board: board}
	o.cfg.FullCheck = "go test ./..."
	o.cfg.Logf = func(string, ...any) {}
	ids := queueTasks(o, []blackboard.Ticket{
		{ID: "t1", Title: "one", Role: "dev", FileScope: []string{"a.go"}},
		{ID: "t2", Title: "two", Role: "dev", FileScope: []string{"b.go"}},
	}, "go build ./...")
	if len(ids) != 2 {
		t.Fatalf("queued %d tasks, want 2", len(ids))
	}
	tickets, err := board.ListTickets()
	if err != nil {
		t.Fatalf("list the board: %v", err)
	}
	for _, ticket := range tickets {
		if ticket.AcceptanceCmd != "go build ./..." {
			t.Errorf("task %s is checked with %q", ticket.ID, ticket.AcceptanceCmd)
		}
	}
}

// The two choices are read from a line typed in the screen or replied in the
// chat, and a request to build something is never mistaken for one.
func TestTheTwoChoicesAreReadFromAPlainLine(t *testing.T) {
	cases := map[string]string{
		"1":                        recoveryFix,
		"2":                        recoveryGate,
		"fix the tests":            recoveryFix,
		"fix them first":           recoveryFix,
		"repair the failing suite": recoveryFix,
		"use the build check":      recoveryGate,
		"switch to the build gate": recoveryGate,
		"build check":              recoveryGate,
		"typecheck":                recoveryGate,
	}
	for line, want := range cases {
		got, ok := recoveryChoice(line)
		if !ok || got != want {
			t.Errorf("recoveryChoice(%q) = %q, %v; want %q", line, got, ok, want)
		}
	}
	for _, line := range []string{
		"fix the footer", "build a login page", "add a build script",
		"make the tests faster", "use a darker blue",
	} {
		if got, ok := recoveryChoice(line); ok {
			t.Errorf("%q was read as the %q choice", line, got)
		}
	}
}

// A build check is worked out from what the project is made of, and is empty
// when there is nothing to check, so the choice is not offered in that case.
func TestABuildCheckIsWorkedOutFromTheProject(t *testing.T) {
	goDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := buildCheck(goDir); got != "go build ./..." {
		t.Errorf("buildCheck(go) = %q", got)
	}

	tsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tsDir, "tsconfig.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := buildCheck(tsDir); got != "npx tsc --noEmit" {
		t.Errorf("buildCheck(ts) = %q", got)
	}

	if got := buildCheck(t.TempDir()); got != "" {
		t.Errorf("buildCheck(empty) = %q, want nothing", got)
	}
}

// The status carries the waiting choice, so the screen can offer it without
// asking the daemon anything else.
func TestTheStatusCarriesTheWaitingChoice(t *testing.T) {
	sw := &fleet{}
	sw.recoveries.remember(recoveryOffer{
		Goal: "g1", Project: "shop", Message: "the tests fail",
		Detail: "undefined: Check", BuildCmd: "go build ./...",
	})
	offer := sw.recoveries.newest()
	if offer == nil {
		t.Fatal("no offer was kept")
	}
	view := offer.view()
	if view.Goal != "g1" || view.Project != "shop" || view.BuildCmd != "go build ./..." {
		t.Errorf("view = %+v", view)
	}
	if view.Detail != "undefined: Check" {
		t.Errorf("the detail was lost: %q", view.Detail)
	}
}

// An unknown choice puts the offer back, so a typo does not lose the way out.
func TestAnUnknownChoiceKeepsTheOffer(t *testing.T) {
	sw := &fleet{}
	sw.recoveries.remember(recoveryOffer{Goal: "g1"})
	if _, err := sw.recoverCommand(context.Background(), "g1 sideways"); err == nil {
		t.Fatal("an unknown choice was accepted")
	}
	if sw.recoveries.newest() == nil {
		t.Error("the offer was lost after a typo")
	}
}
