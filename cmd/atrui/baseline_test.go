package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestsThatPassLetTheGoalStart(t *testing.T) {
	if failure := runBaseline(context.Background(), t.TempDir(), "true"); failure != nil {
		t.Errorf("tests that pass were refused: %v", failure)
	}
}

func TestTestsThatAlreadyFailStopTheGoalBeforeAnythingIsPaidFor(t *testing.T) {
	failure := runBaseline(context.Background(), t.TempDir(), "echo '1 failed: opens the page' >&2; exit 1")
	if failure == nil {
		t.Fatal("failing tests were accepted")
	}
	// The message names the two ways out, because the screen and the chat offer
	// them as a choice rather than sending a person to edit a file by hand.
	for _, want := range []string{"already fail before any change", "1 failed: opens the page", "Reply 1", "2 to use the build check"} {
		if !strings.Contains(failure.Message, want) {
			t.Errorf("message %q should contain %q", failure.Message, want)
		}
	}
	if !strings.Contains(failure.Detail, "opens the page") {
		t.Errorf("detail %q should keep the end of the output", failure.Detail)
	}
}

func TestTestsThatCannotStartSayWhatToInstall(t *testing.T) {
	failure := runBaseline(context.Background(), t.TempDir(), "atrui-no-such-program-installed")
	if failure == nil || !strings.Contains(failure.Message, "could not start here") || !strings.Contains(failure.Message, "install") {
		t.Errorf("failure = %+v, want a message about installing what the tests need", failure)
	}
}

// A new Go module with no code yet is a project at its start, not a broken one.
func TestAProjectWithNothingToTestYetIsNotRefused(t *testing.T) {
	if failure := runBaseline(context.Background(), t.TempDir(), "echo 'no packages to vet' >&2; exit 1"); failure != nil {
		t.Errorf("an empty project was refused: %v", failure)
	}
}

func TestACommitWhoseTestsPassedIsNotTestedAgain(t *testing.T) {
	var memo baselineMemo
	if memo.seen("abc") {
		t.Fatal("nothing has passed yet")
	}
	memo.remember("abc")
	if !memo.seen("abc") || memo.seen("def") {
		t.Error("only the commit that passed should be remembered")
	}
	if memo.seen("") {
		t.Error("an unknown commit must always be tested")
	}
}

func TestAPersonsOwnTestCommandWinsOverTheDetectedOne(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), nil, 0o644)
	if got := projectCheck(dir); got != "pnpm test" {
		t.Fatalf("detected check = %q", got)
	}

	os.MkdirAll(filepath.Join(dir, stateDirName), 0o755)
	os.WriteFile(filepath.Join(dir, stateDirName, testCmdFile), []byte("  pnpm vitest run --exclude x  \nignored second line\n"), 0o644)
	if got := projectCheck(dir); got != "pnpm vitest run --exclude x" {
		t.Errorf("check = %q, want the person's own first line", got)
	}
	// The install step still follows what the project is made of.
	if got := projectSetup(dir); !strings.HasPrefix(got, "pnpm install") {
		t.Errorf("setup = %q, want the pnpm install step to stay", got)
	}
}

func TestAnEmptyTestCommandFileChangesNothing(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x"), 0o644)
	os.MkdirAll(filepath.Join(dir, stateDirName), 0o755)
	os.WriteFile(filepath.Join(dir, stateDirName, testCmdFile), []byte("\n"), 0o644)
	if got := projectCheck(dir); got != "go vet ./... && go test ./..." {
		t.Errorf("check = %q, want the detected one", got)
	}
}

// A goal on a project whose tests already fail costs nothing: the tests are
// checked before the planner (a paid run) is asked anything, so no money is
// spent learning that nothing could start.
func TestAGoalWhoseTestsAlreadyFailIsNeverPlanned(t *testing.T) {
	p := startPlan(t, func(string) string { return "exit 1" })

	waitFor(t, "the goal to fail", func() bool { return p.goalState(t) == goalFailed })
	select {
	case call := <-p.asked:
		t.Fatalf("the planner was asked, so a goal that could not start was paid for (%d task(s) queued)", call.queued)
	default:
	}
	if n := len(p.f.o.ticketList()); n != 0 {
		t.Errorf("%d task(s) were queued although the tests fail", n)
	}
	list, err := newGoalLog(p.f.repo).list()
	must(t, err)
	if list[0].Error == "" {
		t.Error("the goal gives no reason")
	}
}
