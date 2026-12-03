package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/koryei/atrui/internal/blackboard"
)

func TestPromptStatesScopeGateAndGitRule(t *testing.T) {
	prompt := buildPrompt(blackboard.Ticket{
		ID: "T-1", Title: "Add retry", Description: "Retry uploads twice.",
		FileScope: []string{"internal/upload/"}, AcceptanceCmd: "go test ./internal/upload/",
	})
	for _, want := range []string{"T-1", "Add retry", "Retry uploads twice.", "internal/upload/", "go test ./internal/upload/", "Do not run git commit"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "previous attempt") {
		t.Error("a first attempt must not mention an earlier failure")
	}
}

func TestPromptShowsWhyTheLastAttemptFailedOnRetries(t *testing.T) {
	prompt := buildPrompt(blackboard.Ticket{ID: "T-1", Title: "x", FileScope: []string{"a"}, Attempts: 2, Note: "acceptance command failed"})
	if !strings.Contains(prompt, "previous attempt") || !strings.Contains(prompt, "acceptance command failed") {
		t.Errorf("retry prompt does not explain the last failure:\n%s", prompt)
	}
}

func TestCommitMessageFollowsConventionalCommits(t *testing.T) {
	cases := []struct {
		name   string
		ticket blackboard.Ticket
		want   string
	}{
		{"feature", blackboard.Ticket{Title: "Persist the usage window.", Role: "dev", FileScope: []string{"internal/pool/"}}, "feat(pool): persist the usage window"},
		{"fix from title", blackboard.Ticket{Title: "Fix empty cart crash", Role: "dev", FileScope: []string{"internal/cart/cart.go"}}, "fix(cart): fix empty cart crash"},
		{"qa role means test", blackboard.Ticket{Title: "Cover merge failures", Role: "qa", FileScope: []string{"internal/blackboard/"}}, "test(blackboard): cover merge failures"},
		{"no scope", blackboard.Ticket{Title: "Tidy", Role: "dev"}, "feat(project): tidy"},
		{"odd scope is made safe", blackboard.Ticket{Title: "Tidy", Role: "dev", FileScope: []string{"Web UI/"}}, "feat(web-ui): tidy"},
	}
	for _, c := range cases {
		if got := commitMessage(c.ticket); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCommitMessageNeverExceedsTheSubjectLimit(t *testing.T) {
	// Try every cut position, so one of them lands inside a two-byte letter.
	for pad := 0; pad < 4; pad++ {
		title := strings.Repeat("x", pad) + strings.Repeat("é very long title ", 20)
		got := commitMessage(blackboard.Ticket{Title: title, Role: "dev", FileScope: []string{"internal/pool/"}})
		if len(got) > maxSubjectLength {
			t.Errorf("pad %d: subject is %d bytes: %q", pad, len(got), got)
		}
		if !utf8.ValidString(got) {
			t.Errorf("pad %d: subject was cut in the middle of a character: %q", pad, got)
		}
	}
}
