package lessons

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func record(t *testing.T, s Store, l Lesson) {
	t.Helper()
	if err := s.Record(l); err != nil {
		t.Fatal(err)
	}
}

func TestALessonIsRememberedAcrossReopening(t *testing.T) {
	dir := t.TempDir()
	record(t, Open(dir), Lesson{Kind: "test_repeat", Signature: "a", Task: "Add login", What: "The login test failed twice."})

	list, err := Open(dir).List()

	if err != nil || len(list) != 1 || list[0].What != "The login test failed twice." || list[0].ID == "" || list[0].Seen != 1 {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".atrui", "lessons.jsonl")); err != nil {
		t.Errorf("the lessons are not in the project's own folder: %v", err)
	}
}

func TestTheSameFailureIsCountedNotRepeated(t *testing.T) {
	s := Open(t.TempDir())
	record(t, s, Lesson{Signature: "x", What: "It failed.", CostUSD: 0.05})
	record(t, s, Lesson{Signature: "x", What: "It failed.", CostUSD: 0.07})

	list, _ := s.List()

	if len(list) != 1 || list[0].Seen != 2 || list[0].CostUSD < 0.119 || list[0].CostUSD > 0.121 {
		t.Fatalf("list = %+v", list)
	}
}

func TestAFixIsWrittenNextToTheFailureAndKept(t *testing.T) {
	s := Open(t.TempDir())
	record(t, s, Lesson{Signature: "x", What: "It failed."})
	if err := s.Resolve("x", "Use the local fake server."); err != nil {
		t.Fatal(err)
	}
	record(t, s, Lesson{Signature: "x", What: "It failed."}) // seen again, no new fix

	list, _ := s.List()

	if list[0].Fix != "Use the local fake server." || list[0].Seen != 2 {
		t.Fatalf("list = %+v", list)
	}
	if err := s.Resolve("nothing like this", "ignored"); err != nil {
		t.Errorf("resolving an unknown lesson should do nothing, got %v", err)
	}
}

func TestOnlyRelatedLessonsAreChosenAndFixedOnesRankFirst(t *testing.T) {
	s := Open(t.TempDir())
	record(t, s, Lesson{Kind: "other", Signature: "1", Task: "Send invoice emails", What: "The email service could not be reached in tests."})
	record(t, s, Lesson{Kind: "test_repeat", Signature: "2", Task: "Export invoices", What: "The invoice export test kept failing on dates.", Fix: "Pin the time zone to UTC in the test."})
	record(t, s, Lesson{Kind: "other", Signature: "3", Task: "Resize avatars", What: "The image library crashed."})

	got, err := s.Relevant("Add invoice totals to the export", 1024)

	if err != nil || len(got) != 2 || got[0].Signature != "2" || got[1].Signature != "1" {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestAnEnvironmentLessonAppliesToEveryTask(t *testing.T) {
	s := Open(t.TempDir())
	record(t, s, Lesson{Kind: "env_error", Signature: "n", Task: "Add a page", What: "Node is not installed on this computer, so the tests cannot start."})

	got, _ := s.Relevant("Rename a database column", 1024)

	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestTheSectionStaysWithinItsBudgetAndIsStable(t *testing.T) {
	s := Open(t.TempDir())
	for i := 0; i < 30; i++ {
		record(t, s, Lesson{Kind: "env_error", Signature: strings.Repeat("s", i+1), Task: "t", What: strings.Repeat("word ", 30)})
	}

	got, _ := s.Relevant("anything", MaxSectionBytes)
	text := Section(got)

	if len(text) > MaxSectionBytes || len(got) == 0 {
		t.Fatalf("section is %d bytes with %d lessons", len(text), len(got))
	}
	if Section(got) != text {
		t.Error("the same lessons must give the same text")
	}
	if Section(nil) != "" {
		t.Error("no lessons must give no text")
	}
}

func TestForgetRemovesOneLesson(t *testing.T) {
	s := Open(t.TempDir())
	record(t, s, Lesson{Signature: "a", What: "A."})
	record(t, s, Lesson{Signature: "b", What: "B."})
	list, _ := s.List()

	removed, err := s.Forget(list[0].ID)
	left, _ := s.List()
	again, _ := s.Forget("nope")

	if err != nil || !removed || len(left) != 1 || again {
		t.Fatalf("removed=%v left=%+v again=%v err=%v", removed, left, again, err)
	}
}

func TestAProjectKeepsOnlyItsHundredBestLessons(t *testing.T) {
	s := Open(t.TempDir())
	record(t, s, Lesson{Signature: "keep", What: "Solved.", Fix: "Done."})
	for i := 0; i < MaxLessons+10; i++ {
		record(t, s, Lesson{Signature: strings.Repeat("x", i+1), What: "noise"})
	}

	list, _ := s.List()

	if len(list) != MaxLessons {
		t.Fatalf("kept %d", len(list))
	}
	found := false
	for _, l := range list {
		found = found || l.Signature == "keep"
	}
	if !found {
		t.Error("the lesson with a known fix was dropped")
	}
}

func TestOneDamagedLineDoesNotLoseTheOthers(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	record(t, s, Lesson{Signature: "a", What: "A."})
	path := filepath.Join(dir, ".atrui", "lessons.jsonl")
	data, _ := os.ReadFile(path)
	os.WriteFile(path, append([]byte("{not json\n"), data...), 0o644)

	list, err := s.List()

	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
}

func TestSeveralWritersDoNotLoseLessons(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			Open(dir).Record(Lesson{Signature: strings.Repeat("g", i+1), What: "x"})
		}()
	}
	wg.Wait()

	list, _ := Open(dir).List()

	if len(list) != 20 {
		t.Fatalf("kept %d of 20", len(list))
	}
}

func TestALessonWithNoSentenceIsRefused(t *testing.T) {
	if err := Open(t.TempDir()).Record(Lesson{Signature: "a"}); err == nil {
		t.Error("an empty lesson was accepted")
	}
}

// Lessons describe what went wrong in a project, sometimes naming internal
// hosts and commands. They live in .atrui, which stays owner-only.
func TestTheLessonsFolderStaysOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	record(t, Open(dir), Lesson{Kind: "test_repeat", Signature: "a", Task: "Add login", What: "The login test failed twice."})

	info, err := os.Stat(filepath.Join(dir, ".atrui"))
	if err != nil {
		t.Fatalf("stat .atrui: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf(".atrui mode = %o, want 700", got)
	}
}
