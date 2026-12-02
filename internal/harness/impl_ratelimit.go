package harness

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// How much of each stream is searched. Rate-limit errors are printed right
// before the program gives up, so only the end of the output matters; looking
// at everything would trip over a test log that happens to contain "429".
const (
	stderrWindow = 8 * 1024
	stdoutWindow = 1024
)

var (
	// Phrases that only appear in a genuine rate-limit or usage-limit message.
	limitPhrases = regexp.MustCompile(`(?i)too many requests|rate[ _-]?limit|usage limit|quota (?:exceeded|exhausted)|exceeded your (?:current )?(?:usage|quota)`)
	// A bare 429 is trusted only in standard error, where CLIs print HTTP errors.
	statusCode = regexp.MustCompile(`\b429\b`)

	retryHeader   = regexp.MustCompile(`(?i)retry-after:\s*(\d+)`)
	retryPhrase   = regexp.MustCompile(`(?i)(?:try again|retry)(?: again)?\s+(?:in|after)\s+((?:\d+\s*[a-z]+[\s,]*(?:and\s+)?)+)`)
	durationPiece = regexp.MustCompile(`(?i)(\d+)\s*(hours?|hrs?|h|minutes?|mins?|m|seconds?|secs?|s)`)
)

// detectRateLimit decides whether a failed run was stopped by the provider's
// rate limit, and for how long the provider asked us to wait (zero if unknown).
// It is only called for runs that exited with an error.
func detectRateLimit(stdout, stderr string) (limited bool, retryAfter time.Duration) {
	errTail, outTail := tail(stderr, stderrWindow), tail(stdout, stdoutWindow)
	limited = limitPhrases.MatchString(errTail) || statusCode.MatchString(errTail) || limitPhrases.MatchString(outTail)
	if !limited {
		return false, 0
	}
	return true, parseRetryAfter(errTail + "\n" + outTail)
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// parseRetryAfter understands "Retry-After: 120" and phrases such as
// "try again in 7 minutes" or "retry after 1 hour 5 min".
func parseRetryAfter(text string) time.Duration {
	if m := retryHeader.FindStringSubmatch(text); m != nil {
		if seconds, err := strconv.Atoi(m[1]); err == nil {
			return time.Duration(seconds) * time.Second
		}
	}
	m := retryPhrase.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	var total time.Duration
	for _, piece := range durationPiece.FindAllStringSubmatch(m[1], -1) {
		n, err := strconv.Atoi(piece[1])
		if err != nil {
			continue
		}
		switch strings.ToLower(piece[2])[0] {
		case 'h':
			total += time.Duration(n) * time.Hour
		case 'm':
			total += time.Duration(n) * time.Minute
		case 's':
			total += time.Duration(n) * time.Second
		}
	}
	return total
}
