package harness

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// progressLog collects what a run reports, safe to read after the run.
type progressLog struct {
	mu   sync.Mutex
	seen []Progress
}

func (l *progressLog) add(p Progress) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = append(l.seen, p)
}

func (l *progressLog) all() []Progress {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Progress(nil), l.seen...)
}

func TestLineChangeCountsAddedAndRemovedLines(t *testing.T) {
	cases := []struct {
		name          string
		before, after string
		added, gone   int
	}{
		{"new file", "", "a\nb\nc\n", 3, 0},
		{"one line changed", "a\nb\nc\n", "a\nB\nc\n", 1, 1},
		{"nothing changed", "a\nb\n", "a\nb\n", 0, 0},
		{"everything removed", "a\nb\n", "", 0, 2},
		{"windows line ends", "a\r\nb\r\n", "a\nb\nc\n", 1, 0},
	}
	for _, c := range cases {
		added, gone := lineChange([]byte(c.before), []byte(c.after))
		if added != c.added || gone != c.gone {
			t.Errorf("%s: got +%d -%d, want +%d -%d", c.name, added, gone, c.added, c.gone)
		}
	}
}

func TestWritingAFileReportsItsLiveChange(t *testing.T) {
	var log progressLog
	box, dir := newTestToolbox(t)
	box.withProgress(log.add)
	must(t, os.MkdirAll(filepath.Join(dir, "src"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "src", "a.go"), []byte("one\ntwo\n"), 0o644))

	box.call(context.Background(), "write_file", `{"path":"src/a.go","content":"one\nTWO\nthree\n"}`)

	got := log.all()
	if len(got) != 1 {
		t.Fatalf("want one progress report, got %+v", got)
	}
	p := got[0]
	if p.Kind != ProgressFile || p.Path != "src/a.go" || p.Added != 2 || p.Removed != 1 {
		t.Errorf("wrong report: %+v", p)
	}
}

func TestAFileOutsideTheScopeReportsNothing(t *testing.T) {
	var log progressLog
	box, _ := newTestToolbox(t)
	box.withProgress(log.add)
	box.call(context.Background(), "write_file", `{"path":"elsewhere/a.go","content":"x"}`)
	if got := log.all(); len(got) != 0 {
		t.Errorf("a refused write was reported: %+v", got)
	}
}

func TestRunningTheCheckReportsStartAndVerdict(t *testing.T) {
	var log progressLog
	box, _ := newTestToolbox(t)
	box.withProgress(log.add)

	box.call(context.Background(), "run_check", `{}`)

	got := log.all()
	if len(got) != 2 || got[0].Done || !got[1].Done || !got[1].OK || got[1].Kind != ProgressCheck {
		t.Fatalf("want a start then a passing verdict, got %+v", got)
	}
}

func TestAMissingListenerIsFine(t *testing.T) {
	var none ProgressFunc
	none.report(Progress{Kind: ProgressStep}) // must not panic
}
