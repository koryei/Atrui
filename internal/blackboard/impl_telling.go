package blackboard

import (
	"regexp"
	"strings"
)

// tellingLookBack is how many lines from the end are searched for a failure.
const tellingLookBack = 400

func tellingLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	start := max(0, len(lines)-tellingLookBack)
	if line := rustTellingLine(lines[start:]); line != "" {
		return line
	}
	for _, markers := range [][]string{
		{"FAIL ", "--- FAIL", "AssertionError", "panic:"},
		{"error", "failed", "×", "✗"},
	} {
		for i := len(lines) - 1; i >= start; i-- {
			lower := strings.ToLower(lines[i])
			for _, m := range markers {
				if strings.Contains(lines[i], m) || strings.Contains(lower, strings.ToLower(m)) {
					if line := strings.TrimSpace(lines[i]); line != "" {
						return line
					}
				}
			}
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

var (
	// rustCodedError is a compiler problem with its code: "error[E0425]: ...".
	rustCodedError = regexp.MustCompile(`\berror\[E\d{4}\]`)
	// rustPlainError is a compiler or tool problem without a code.
	rustPlainError = regexp.MustCompile(`(^|: |\s)error: `)
	// rustFailedTest is a test that failed: "test shapes::area ... FAILED".
	rustFailedTest = regexp.MustCompile(`^test .+ \.\.\. FAILED$`)
	// rustSummary is a line that only summarises (the same for every failure).
	rustSummary = regexp.MustCompile(`could not compile|aborting due to|test failed, to rerun|warnings? emitted|^error: build failed`)
)

// rustTellingLine finds the most telling line of a cargo run, or "". The last
// line of a failed cargo run says only "could not compile `x` due to 1
// previous error", which is the same for every compiler error, so the real
// problem is looked for first: the first coded compiler error, then the first
// other error, then the first failed test. The first is chosen, not the last,
// so a later attempt that fixed it shows a different line.
func rustTellingLine(lines []string) string {
	cargo := false
	for _, l := range lines {
		if rustCodedError.MatchString(l) || strings.Contains(l, "could not compile") || strings.Contains(l, "test result: ") || strings.Contains(l, "error: test failed") {
			cargo = true
			break
		}
	}
	if !cargo {
		return ""
	}
	for _, match := range []func(string) bool{
		rustCodedError.MatchString,
		func(l string) bool { return rustPlainError.MatchString(l) && !rustSummary.MatchString(l) },
		rustFailedTest.MatchString,
	} {
		for _, l := range lines {
			if line := strings.TrimSpace(l); line != "" && match(line) {
				return line
			}
		}
	}
	return ""
}
