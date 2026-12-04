package main

import (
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
