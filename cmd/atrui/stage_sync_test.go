package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
)

// commitFile makes one commit on the branch currently checked out in dir.
func commitFile(t *testing.T, dir, name, text string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", "chore: add "+name)
}

// The branch the work lands on (stage) was made from main earlier; main has
// moved on since, for example after a "git pull". A ticket must not be blamed
// for the files main gained.
func TestStageThatFellBehindMainIsBroughtUpBeforeTicketsStart(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	git(t, f.repo, "branch", "stage", "main")
	commitFile(t, f.repo, "gained-on-main.txt", "from a merged pull request\n")
	f.o.repo = f.repo
	f.o.cfg.Stage = "stage"

	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done; it must not be blamed for files main gained", got.Status, got.Note)
	}
	files := git(t, f.repo, "ls-tree", "-r", "--name-only", "stage")
	for _, want := range []string{"gained-on-main.txt", "T-1.txt"} {
		if !strings.Contains(files, want) {
			t.Errorf("stage does not contain %s:\n%s", want, files)
		}
	}
}

// Stage and main have each moved: nothing is rewound or lost, and tickets still
// land on stage.
func TestStageThatDivergedFromMainKeepsItsOwnWork(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	git(t, f.repo, "switch", "-q", "-c", "stage")
	commitFile(t, f.repo, "only-on-stage.txt", "unpromoted work\n")
	git(t, f.repo, "switch", "-q", "main")
	commitFile(t, f.repo, "only-on-main.txt", "merged elsewhere\n")
	f.o.repo = f.repo
	f.o.cfg.Stage = "stage"

	f.run()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	files := git(t, f.repo, "ls-tree", "-r", "--name-only", "stage")
	if !strings.Contains(files, "only-on-stage.txt") || !strings.Contains(files, "T-1.txt") {
		t.Errorf("stage lost work:\n%s", files)
	}
}

// A project knows what its own trunk is called. An older repository calls it
// master, and a hosting service may call it something else again; assuming
// "main" made the very first stage step fail there.
func TestTheTrunkIsWhateverTheProjectCallsIt(t *testing.T) {
	f := newSwarm(t)
	git(t, f.repo, "branch", "-m", "main", "master")
	f.o.repo = f.repo

	if got := f.o.baseBranch(context.Background()); got != "master" {
		t.Errorf("trunk = %q, want master", got)
	}
}

// The remote's own answer wins: a trunk named something else entirely is
// followed instead of being mistaken for a branch Atrui guessed.
func TestTheRemotesDefaultBranchWinsOverAGuessedName(t *testing.T) {
	f := newSwarm(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	git(t, f.repo, "init", "-q", "--bare", "-b", "trunk", remote)
	git(t, f.repo, "branch", "-m", "main", "trunk")
	git(t, f.repo, "remote", "add", "origin", remote)
	git(t, f.repo, "push", "-q", "origin", "trunk")
	git(t, f.repo, "remote", "set-head", "origin", "-a")
	f.o.repo = f.repo

	if got := f.o.baseBranch(context.Background()); got != "trunk" {
		t.Errorf("trunk = %q, want what the remote says (trunk)", got)
	}
}

// A project with nothing in it yet still has an answer, so the first branch can
// be created instead of the run stopping on an empty guess.
func TestAProjectWithNoCommitsYetStillHasATrunk(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")

	if got := (&orchestrator{repo: dir}).baseBranch(context.Background()); got != "main" {
		t.Errorf("trunk = %q, want main", got)
	}
}

// Work on a master project starts: stage is created at master, rather than from
// a branch that does not exist.
func TestStageIsCreatedFromMasterOnAMasterProject(t *testing.T) {
	f := newSwarm(t)
	git(t, f.repo, "branch", "-m", "main", "master")
	f.o.repo, f.o.cfg.Stage = f.repo, "stage"

	must(t, f.o.prepareStage(context.Background()))

	if got, want := git(t, f.repo, "rev-parse", "stage"), git(t, f.repo, "rev-parse", "master"); got != want {
		t.Errorf("stage is at %s, want master's commit %s", got, want)
	}
}

// A stage made earlier on a master project is moved forward when master gains
// commits, the same way it is for a main project.
func TestStageBehindMasterIsBroughtUpToDate(t *testing.T) {
	f := newSwarm(t)
	git(t, f.repo, "branch", "-m", "main", "master")
	git(t, f.repo, "branch", "stage", "master")
	commitFile(t, f.repo, "gained-on-master.txt", "from a merged pull request\n")
	f.o.repo, f.o.cfg.Stage = f.repo, "stage"

	must(t, f.o.prepareStage(context.Background()))

	if got, want := git(t, f.repo, "rev-parse", "stage"), git(t, f.repo, "rev-parse", "master"); got != want {
		t.Errorf("stage is at %s, want master's commit %s", got, want)
	}
	if files := git(t, f.repo, "ls-tree", "-r", "--name-only", "stage"); !strings.Contains(files, "gained-on-master.txt") {
		t.Errorf("stage did not follow master:\n%s", files)
	}
}
