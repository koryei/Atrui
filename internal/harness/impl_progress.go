package harness

import (
	"bytes"
	"strings"
)

// report passes a Progress on when someone is listening. A missing listener is
// normal, so callers never have to check.
func (f ProgressFunc) report(p Progress) {
	if f != nil {
		f(p)
	}
}

// lineChange counts how many lines a rewrite added and removed. It compares
// lines as a bag, not in order: moving a line shows as no change, which is
// close enough for a live "+12 -3" and costs almost nothing.
func lineChange(before, after []byte) (added, removed int) {
	counts := map[string]int{}
	for _, line := range splitLines(before) {
		counts[line]++
	}
	for _, line := range splitLines(after) {
		if counts[line] > 0 {
			counts[line]--
			continue
		}
		added++
	}
	for _, left := range counts {
		removed += left
	}
	return added, removed
}

// splitLines splits text into lines, treating an empty text as no lines.
func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))), "\n"), "\n")
}
