package harness

import (
	"fmt"
	"regexp"
	"strings"
)

// A project's test files are full of made-up keys ("sk-test-aaaa...", a sample
// private key). Withholding the whole file for one of them used to leave the
// agent blind to the tests it had to satisfy. Instead only the secret-looking
// value is replaced, with a numbered marker, before the file leaves this
// computer. The real text never travels; when the agent hands the file back,
// the markers are put back to what they were, here, so nothing in the project
// is ever rewritten to say "[REDACTED]".

// secretValue matches the values that look like keys or tokens. A private key
// is matched whole, from its first line to its last, so its body is hidden too.
//
// The dashes are written as a count, so that this file does not itself contain
// the text of a private key's first line (which secret scanners look for).
var secretValue = regexp.MustCompile(`(?s)-{5}BEGIN [A-Z ]*PRIVATE KEY-{5}.*?-{5}END [A-Z ]*PRIVATE KEY-{5}|-{5}BEGIN [A-Z ]*PRIVATE KEY-{5}.*|\bar_live_[A-Za-z0-9]{12,}|\bsk-[A-Za-z0-9_-]{20,}|\bAKIA[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9]{30,}|\bxox[abprs]-[A-Za-z0-9-]{10,}`)

// redactionMark is how a hidden value shows to the agent. The number keeps two
// different values apart, so each can be restored to its own text.
const redactionMark = "[REDACTED-%d]"

// markPattern finds a marker, to restore it.
var markPattern = regexp.MustCompile(`\[REDACTED-\d+\]`)

// redact hides every secret-looking value in a file. It returns the text to
// send and the markers it used mapped to the real values, or the text itself
// and no markers when there was nothing to hide.
func redact(data []byte) ([]byte, map[string]string) {
	var marks map[string]string
	out := secretValue.ReplaceAllFunc(data, func(found []byte) []byte {
		if marks == nil {
			marks = map[string]string{}
		}
		mark := fmt.Sprintf(redactionMark, len(marks)+1)
		marks[mark] = string(found)
		return []byte(mark)
	})
	return out, marks
}

// restore puts the real values back where the agent left their markers. A
// marker the agent invented (one that was never issued) is left as it is.
func restore(data []byte, marks map[string]string) []byte {
	if len(marks) == 0 {
		return data
	}
	return markPattern.ReplaceAllFunc(data, func(found []byte) []byte {
		if real, ok := marks[string(found)]; ok {
			return []byte(real)
		}
		return found
	})
}

// describeRedacted names the files that had values hidden, for the run's report.
func describeRedacted(files []string) string {
	return "(secret-looking values were hidden before sending, and put back when the files came home: " + strings.Join(files, ", ") + ")"
}
