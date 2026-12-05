package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/lessons"
)

func TestLessonsListsWhatWasLearnedAndHowToForgetIt(t *testing.T) {
	dir := t.TempDir()
	must(t, lessons.Open(dir).Record(lessons.Lesson{Signature: "a", What: "The export test failed on dates.", Fix: "Pin the time zone.", CostUSD: 0.12}))

	var out, errs bytes.Buffer
	err := runLessons([]string{"--dir", dir}, &out, &errs)

	must(t, err)
	for _, want := range []string{"1 lesson(s)", "export test failed on dates", "What helped: Pin the time zone.", "$0.12", "atrui lessons forget"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestLessonsSaysSoWhenThereAreNone(t *testing.T) {
	var out, errs bytes.Buffer
	must(t, runLessons([]string{"--dir", t.TempDir()}, &out, &errs))
	if !strings.Contains(out.String(), "No lessons yet") {
		t.Errorf("got %q", out.String())
	}
}

func TestLessonsForgetRemovesOneAndRejectsAnUnknownId(t *testing.T) {
	dir := t.TempDir()
	must(t, lessons.Open(dir).Record(lessons.Lesson{Signature: "a", What: "Wrong lesson."}))
	list, _ := lessons.Open(dir).List()

	var out, errs bytes.Buffer
	must(t, runLessons([]string{"forget", list[0].ID, "--dir", dir}, &out, &errs))
	left, _ := lessons.Open(dir).List()
	missing := runLessons([]string{"forget", "nope", "--dir", dir}, &out, &errs)

	if len(left) != 0 || missing == nil {
		t.Errorf("left = %+v, missing = %v", left, missing)
	}
}
