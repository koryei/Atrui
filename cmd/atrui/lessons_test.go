package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/lessons"
)

func TestAStoppedTaskIsWrittenIntoTheProjectsLessons(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: true, Summary: "AgentRun finished the ticket: 0 file(s) written. I couldn't verify a live delivery from a real outside service."}, nil
	}
	f.run()

	list, err := lessons.Open(f.repo).List()

	if err != nil || len(list) != 1 {
		t.Fatalf("lessons = %+v, err = %v", list, err)
	}
	if list[0].Kind != string(blackboard.FailureImpossible) || !strings.Contains(list[0].What, "live delivery") {
		t.Errorf("lesson = %+v", list[0])
	}
}

func TestALessonIsShownToAWorkerOnARelatedTask(t *testing.T) {
	tk := scopedTicket("T-1")
	tk.Title = "Create the report folder"
	f := newAccountSwarm(t, tk)
	f.agent.act = writesItsScope
	err := lessons.Open(f.repo).Record(lessons.Lesson{
		Kind: "test_repeat", Signature: "s", Task: "Earlier report work",
		What: "The report checks failed on a missing folder.", Fix: "Create the folder before writing the file.",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.run()

	var prompt string
	for _, c := range f.agent.calls {
		prompt = c.Prompt
	}
	for _, want := range []string{"Lessons from earlier work", "missing folder", "Create the folder before writing the file."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the worker was not told %q:\n%s", want, prompt)
		}
	}
}

func TestATaskThatPassesOnARetryRecordsWhatHelped(t *testing.T) {
	f := newAccountSwarm(t, scopedTicket("T-1"))
	f.agent.act = func(n int, req harness.Request) (harness.Result, error) {
		if n == 1 {
			return harness.Result{Success: true, Summary: "wrote nothing useful"}, errors.New("the check failed on the first try")
		}
		return writesItsScope(n, req)
	}
	f.run()

	list, _ := lessons.Open(f.repo).List()

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s: %s", got.Status, got.Note)
	}
	if len(list) != 1 || !strings.Contains(list[0].Fix, "passed on try 2") {
		t.Fatalf("lessons = %+v", list)
	}
}

func TestAKeyInTestOutputIsNeverStoredInALesson(t *testing.T) {
	tk := blackboard.Ticket{Title: "Add login"}
	failure := blackboard.Failure{Kind: blackboard.FailureOther, Signature: "x"}
	// Built at run time so no key-shaped text sits in the source.
	token := strings.Repeat("abcd1234", 5)
	reason := errors.New("expected ok, got token " + token)

	got := lessonText(tk, failure, reason, "")

	if strings.Contains(got, token) || !strings.Contains(got, "[hidden]") {
		t.Errorf("got %q", got)
	}
}

func TestAComputerProblemGetsItsOwnSignature(t *testing.T) {
	failure := blackboard.Failure{Kind: blackboard.FailureEnvironment}

	a := lessonSignature(failure, errors.New("acceptance failed (exit 127): pnpm: command not found"))
	b := lessonSignature(failure, errors.New("acceptance failed (exit 127): node: command not found"))

	if a == "" || a == b {
		t.Errorf("signatures: %q and %q", a, b)
	}
}

func TestNoLessonsAreWrittenWithoutAProjectFolder(t *testing.T) {
	o := &orchestrator{}
	if o.lessonStore() != nil || o.lessonsFor("anything") != "" {
		t.Error("an orchestrator with no folder must not touch the disk")
	}
}
