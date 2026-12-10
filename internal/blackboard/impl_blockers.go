package blackboard

import (
	"context"
	"fmt"
	"strings"
)

// stubMarkers are the placeholders that show work was left unfinished. They
// are looked for only in lines the ticket ADDS, so old placeholders already in
// the code never block a ticket that did not write them.
var stubMarkers = []string{
	"// TODO",
	"// FIXME",
	`panic("not implemented")`,
	`throw new Error("not implemented")`,
	`throw new Error('not implemented')`,
	`throw new Error("TODO")`,
	`throw new Error('TODO')`,
	"unimplemented!()",
	"todo!()",
}

// maxBlockerLines keeps a refusal message short enough to read.
const maxBlockerLines = 5

// checkBlockers refuses work that only looks finished. It runs after the
// ticket's work is committed, so "nothing changed" and "files outside the
// scope" were already checked there. What remains:
//   - the agent's own last test run failed and was never fixed;
//   - the change adds a stub marker such as "// TODO".
//
// These are plain rules checked by Go, so a model cannot talk its way past them.
func checkBlockers(ctx context.Context, req MergeRequest, target string) error {
	if failed := strings.TrimSpace(req.FailedCheck); failed != "" {
		return &BlockerError{Reason: "the last check the agent ran failed and was not fixed: " + failed}
	}
	diff, err := git(ctx, req.WorktreePath, "diff", "--unified=0", "--no-color", target+"...HEAD")
	if err != nil {
		return err
	}
	if lines := addedStubLines(diff); len(lines) > 0 {
		return &BlockerError{Reason: "the change adds placeholder code instead of finishing it", Lines: lines}
	}
	return nil
}

// addedStubLines reads a unified diff and returns the added lines that contain
// a stub marker, as "file: line".
func addedStubLines(diff string) []string {
	var found []string
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
		case strings.HasPrefix(line, "+") && containsStub(line[1:]):
			if len(found) < maxBlockerLines {
				found = append(found, fmt.Sprintf("%s: %s", file, strings.TrimSpace(line[1:])))
			}
		}
	}
	return found
}

func containsStub(line string) bool {
	for _, marker := range stubMarkers {
		if strings.Contains(line, marker) {
			return true
		}
	}
	return false
}
