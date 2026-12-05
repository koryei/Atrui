package lessons

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// envKind lessons are about the computer, not the task (a missing tool, a
// test that cannot start), so they matter to every task.
const envKind = "env_error"

// words splits text into its lowercase words of four letters or more; shorter
// words ("the", "add") say nothing about what a task is about.
func words(text string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) >= 4 {
			set[w] = true
		}
	}
	return set
}

func score(l Lesson, query map[string]bool) int {
	shared := 0
	for w := range words(l.Task + " " + l.What + " " + l.Fix) {
		if query[w] {
			shared++
		}
	}
	if l.Kind == envKind {
		shared++
	}
	if shared == 0 {
		return 0
	}
	if l.Fix != "" {
		shared++ // a lesson with an answer is worth more than a warning alone
	}
	return shared
}

func (s *fileStore) Relevant(text string, maxBytes int) ([]Lesson, error) {
	list, err := s.List()
	if err != nil || len(list) == 0 {
		return nil, err
	}
	query := words(text)
	type scored struct {
		lesson Lesson
		points int
	}
	var ranked []scored
	for _, l := range list {
		if p := score(l, query); p > 0 {
			ranked = append(ranked, scored{l, p})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].points > ranked[j].points })
	var picked []Lesson
	for _, r := range ranked {
		if len(section(append(picked, r.lesson))) > maxBytes {
			break
		}
		picked = append(picked, r.lesson)
	}
	return picked, nil
}

func line(l Lesson) string {
	text := "- " + strings.TrimSpace(l.What)
	if l.Seen > 1 {
		text += fmt.Sprintf(" (happened %d times)", l.Seen)
	}
	if l.Fix != "" {
		text += " What helped: " + strings.TrimSpace(l.Fix)
	}
	return text
}

func section(list []Lesson) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Lessons from earlier work on this project (do not repeat these mistakes):\n")
	for _, l := range list {
		b.WriteString(line(l) + "\n")
	}
	return b.String()
}
