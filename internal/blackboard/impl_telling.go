package blackboard

import "strings"

// tellingLookBack is how many lines from the end are searched for a failure.
const tellingLookBack = 400

func tellingLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	start := max(0, len(lines)-tellingLookBack)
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
