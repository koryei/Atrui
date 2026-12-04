package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

// finishedGoal runs a goal of two tasks (T-1, T-2) to the end on a stage
// branch with a remote, so the one-tap controls have real commits to act on.
func finishedGoal(t *testing.T) (*swarmFixture, *recordingRunner, string) {
	t.Helper()
	one, two := ownFileTicket("T-1"), ownFileTicket("T-2")
	one.Thread, two.Thread = "g1", "g1"
	f := newSwarm(t, one, two)
	f.agent.act = writesOwnFile

	remote := filepath.Join(t.TempDir(), "origin.git")
	git(t, f.repo, "init", "-q", "--bare", "-b", "main", remote)
	git(t, f.repo, "remote", "add", "origin", remote)
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })

	gh := &recordingRunner{}
	f.o.repo, f.o.cfg.Run, f.o.cfg.Bus, f.o.cfg.Project = f.repo, gh.run, events, "demo"
	f.o.cfg.Stage, f.o.cfg.Remote = "stage", "origin"
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "Add the two files", By: "Sam", Created: time.Now(), State: goalPlanned, Tasks: 2}))
	f.run()
	return f, gh, remote
}

func goalOf(t *testing.T, f *swarmFixture) goalRecord {
	t.Helper()
	rec, ok := newGoalLog(f.repo).find("g1")
	if !ok {
		t.Fatal("the goal is not on record")
	}
	return rec
}

func stageHas(t *testing.T, f *swarmFixture, name string) bool {
	t.Helper()
	return strings.Contains(git(t, f.repo, "ls-tree", "-r", "--name-only", "stage"), name)
}

func TestAGoalIsCompletedOnceWhenItsLastTaskLands(t *testing.T) {
	f, _, _ := finishedGoal(t)

	rec := goalOf(t, f)
	if rec.Completed.IsZero() {
		t.Fatal("the goal was never marked completed")
	}
	events, _ := f.o.cfg.Bus.Query(bus.Filter{Types: []string{bus.EventGoalCompleted}})
	if len(events) != 1 {
		t.Errorf("%d completion events, want exactly one", len(events))
	}
	threads := buildThreads("demo", []goalRecord{rec}, f.o.ticketList(), nil)
	markControls(threads, true)
	if !threads[0].CanRollback || !threads[0].CanShip {
		t.Errorf("a finished goal should offer both controls: %+v", threads[0])
	}
	markControls(threads, false)
	if threads[0].CanShip {
		t.Error("a project with no stage branch has nothing to ship")
	}
}

func TestRollingBackUndoesTheWholeGoalOnStageAndOnlyOnce(t *testing.T) {
	f, _, remote := finishedGoal(t)
	mainBefore := git(t, f.repo, "rev-parse", "main")
	ahead := git(t, f.repo, "rev-list", "--count", "stage")

	message, err := f.o.rollbackGoal(context.Background(), "g1", "Maya")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message, "2 changes") {
		t.Errorf("message = %q", message)
	}
	if stageHas(t, f, "T-1.txt") || stageHas(t, f, "T-2.txt") {
		t.Error("the goal's files are still on stage")
	}
	if got := git(t, f.repo, "rev-parse", "main"); got != mainBefore {
		t.Error("main moved")
	}
	if n := git(t, f.repo, "rev-list", "--count", "stage"); n == ahead {
		t.Error("the undo added no commit")
	}
	if git(t, remote, "rev-parse", "stage") != git(t, f.repo, "rev-parse", "stage") {
		t.Error("the remote still has the old stage")
	}
	rec := goalOf(t, f)
	if rec.RolledBack.IsZero() || rec.RolledBackBy != "Maya" {
		t.Errorf("the goal was not marked undone by Maya: %+v", rec)
	}
	events, _ := f.o.cfg.Bus.Query(bus.Filter{Types: []string{bus.EventGoalRolledBack}})
	if len(events) != 1 {
		t.Errorf("%d undo events, want one", len(events))
	}

	if _, err := f.o.rollbackGoal(context.Background(), "g1", "Maya"); err == nil || !strings.Contains(err.Error(), "already undone") {
		t.Errorf("a second undo: %v", err)
	}
	if _, err := f.o.shipGoal(context.Background(), "g1", "Maya"); err == nil || !strings.Contains(err.Error(), "already undone") {
		t.Errorf("shipping an undone goal: %v", err)
	}
}

func TestRollingBackIsRefusedWhenLaterWorkDependsOnIt(t *testing.T) {
	f, _, _ := finishedGoal(t)
	// Someone edits the goal's file afterwards, so undoing it would clash.
	work := filepath.Join(t.TempDir(), "w")
	git(t, f.repo, "worktree", "add", "-q", "-b", "later", work, "stage")
	must(t, os.WriteFile(filepath.Join(work, "T-1.txt"), []byte("done\nand edited later\n"), 0o644))
	git(t, work, "commit", "-q", "-am", "feat: later edit")
	git(t, f.repo, "branch", "-f", "stage", "later")
	before := git(t, f.repo, "rev-parse", "stage")

	_, err := f.o.rollbackGoal(context.Background(), "g1", "Maya")
	if err == nil || !strings.Contains(err.Error(), "cannot be undone cleanly") {
		t.Fatalf("err = %v", err)
	}
	if git(t, f.repo, "rev-parse", "stage") != before || !goalOf(t, f).RolledBack.IsZero() {
		t.Error("something changed although the undo was refused")
	}
}

func TestShippingOpensAPullRequestWithOnlyThisGoalsCommits(t *testing.T) {
	f, gh, remote := finishedGoal(t)
	gh.gh = nil

	message, err := f.o.shipGoal(context.Background(), "g1", "Maya")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message, "https://example.invalid/pull/1") {
		t.Errorf("message = %q", message)
	}
	if len(gh.gh) != 1 || gh.gh[0][1] != "create" || !strings.Contains(strings.Join(gh.gh[0], " "), "--head atrui/ship-g1") {
		t.Fatalf("gh calls = %v", gh.gh)
	}
	mainSHA := git(t, f.repo, "rev-parse", "main")
	if n := git(t, remote, "rev-list", "--count", mainSHA+"..atrui/ship-g1"); n != "2" {
		t.Errorf("the pull request branch has %s commits beyond main, want 2", n)
	}
	if mainSHA != git(t, remote, "rev-parse", "atrui/ship-g1~2") {
		t.Error("the branch was not built on main")
	}
	if branches := git(t, f.repo, "branch", "--list", "atrui/ship-*"); branches != "" {
		t.Errorf("a temporary branch was left behind: %q", branches)
	}
	rec := goalOf(t, f)
	if rec.Shipped.IsZero() || rec.ShipURL != "https://example.invalid/pull/1" || rec.ShippedBy != "Maya" {
		t.Errorf("record = %+v", rec)
	}
	if _, err := f.o.rollbackGoal(context.Background(), "g1", "Maya"); err == nil || !strings.Contains(err.Error(), "already sent to main") {
		t.Errorf("undoing a shipped goal: %v", err)
	}
	if _, err := f.o.shipGoal(context.Background(), "g1", "Maya"); err == nil {
		t.Error("a goal was shipped twice")
	}
}

func TestShippingNeedsAStageBranchAndARemote(t *testing.T) {
	f, _, _ := finishedGoal(t)
	f.o.cfg.Remote = ""
	if _, err := f.o.shipGoal(context.Background(), "g1", "x"); err == nil || !strings.Contains(err.Error(), "needs a GitHub remote") {
		t.Errorf("no remote: %v", err)
	}
	f.o.cfg.Stage = ""
	if _, err := f.o.shipGoal(context.Background(), "g1", "x"); err == nil || !strings.Contains(err.Error(), "straight to main") {
		t.Errorf("no stage: %v", err)
	}
}

func TestControlsRefuseUnfinishedAndUnknownGoals(t *testing.T) {
	f, _, _ := finishedGoal(t)
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g2", Title: "Not done", Created: time.Now(), State: goalPlanned}))
	if _, err := f.o.rollbackGoal(context.Background(), "g2", "x"); err == nil || !strings.Contains(err.Error(), "not finished") {
		t.Errorf("unfinished goal: %v", err)
	}
	if _, err := f.o.rollbackGoal(context.Background(), "nope", "x"); err != web.ErrNotFound {
		t.Errorf("unknown goal: %v", err)
	}
}

func TestThePreviewCommandsLastWebAddressBecomesTheLink(t *testing.T) {
	f, _, _ := finishedGoal(t)
	f.o.cfg.PreviewCmd = `echo "deploying..."; echo "ready: https://preview.example/$ATRUI_GOAL/ ."; echo "done"`
	f.o.makePreview(goalOf(t, f))
	if got := goalOf(t, f).Preview; got != "https://preview.example/g1/" {
		t.Errorf("preview = %q", got)
	}

	f.o.cfg.PreviewCmd = "echo no address here"
	f.o.makePreview(goalOf(t, f))
	if rec := goalOf(t, f); rec.Preview != "" || !strings.Contains(rec.PreviewError, "no web address") {
		t.Errorf("record = %+v", rec)
	}
	f.o.cfg.PreviewCmd = "echo boom; exit 3"
	f.o.makePreview(goalOf(t, f))
	if rec := goalOf(t, f); rec.Preview != "" || !strings.Contains(rec.PreviewError, "failed") {
		t.Errorf("record = %+v", rec)
	}
	// The preview ran in its own copy: no worktree is left behind.
	if list := git(t, f.repo, "worktree", "list"); strings.Contains(list, "atrui-preview") {
		t.Errorf("a preview folder was left registered:\n%s", list)
	}
}

func TestAFixedPreviewAddressIsFilledInAndMustBeAWebLink(t *testing.T) {
	f, _, _ := finishedGoal(t)
	f.o.cfg.PreviewCmd, f.o.cfg.PreviewURL = "", "https://staging.example/?goal={goal}&at={commit}"
	f.o.makePreview(goalOf(t, f))
	got := goalOf(t, f).Preview
	if !strings.HasPrefix(got, "https://staging.example/?goal=g1&at=") || strings.Contains(got, "{") {
		t.Errorf("preview = %q", got)
	}
	f.o.cfg.PreviewURL = "javascript:alert(1)"
	f.o.makePreview(goalOf(t, f))
	if rec := goalOf(t, f); rec.Preview != "" || rec.PreviewError == "" {
		t.Errorf("a script address was accepted: %+v", rec)
	}
}

func TestOnlyWebAddressesAreEverTakenFromOutput(t *testing.T) {
	for out, want := range map[string]string{
		"see https://a.example/x, then https://b.example/y.": "https://b.example/y",
		"nothing": "",
		"ftp://files.example and file:///etc/passwd":    "",
		"(https://c.example/z) and javascript:alert(1)": "https://c.example/z",
	} {
		if got := lastWebAddress(out); got != want {
			t.Errorf("lastWebAddress(%q) = %q, want %q", out, got, want)
		}
	}
}
