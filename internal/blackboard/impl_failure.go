package blackboard

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

func classifyFailure(err error, agentWords, previous string) Failure {
	var gate *AcceptanceError
	switch {
	case err == nil:
		return Failure{Kind: FailureOther}
	case errors.As(err, &gate):
		return classifyGate(gate, previous)
	case errors.Is(err, ErrNothingToCommit):
		// The agent finished without changing a file. If it also said it could
		// not do the task, that is its answer and asking again will not change it.
		if declaresImpossible(agentWords) {
			return Failure{Kind: FailureImpossible, Signature: "impossible: " + signatureOf(agentWords)}
		}
		return Failure{Kind: FailureOther, Signature: "nothing to commit"}
	case isTransient(err):
		return Failure{Kind: FailureTransient}
	}
	return Failure{Kind: FailureOther, Signature: signatureOf(err.Error())}
}

// classifyGate handles a failed setup or test command.
func classifyGate(gate *AcceptanceError, previous string) Failure {
	if gate.Environment() {
		return Failure{Kind: FailureEnvironment}
	}
	return repeated(Failure{Kind: FailureOther, Signature: signatureOf(tellingLine(gate.Output))}, previous)
}

// repeated turns a failed check into FailureTestRepeat when the same test
// failed in the previous attempt too. Only checks are compared: a different
// kind of failure twice (an agent crash, an empty result) still gets its
// ordinary retries, because a new attempt may behave differently.
func repeated(f Failure, previous string) Failure {
	if f.Signature != "" && f.Signature == previous {
		f.Kind = FailureTestRepeat
	}
	return f
}

// declarations are the ways an agent says it cannot do a task. They are only
// trusted when the agent also changed no files (see classifyFailure), so a
// remark such as "I could not run the tests myself" beside real work is safe.
var declarations = regexp.MustCompile(`\b(cannot|can't|can not|could not|couldn't|unable to|not able to|isn't possible|is not possible|not possible|impossible|no way to|do not have access|don't have access)\b`)

// chargeNote is the bookkeeping sentence AgentRun's adapter appends to a run's
// summary; it says nothing about the task.
var chargeNote = regexp.MustCompile(`(?s)\[charge not settled.*$`)

// toolTraceLine matches the per-turn tool log lines that the gateway appends
// to output; file contents read by read_file are not the agent refusing a task.
var toolTraceLine = regexp.MustCompile(`(?m)^turn \d+:.*$`)

const emptyClosingPrefix = "the agent finished without a closing message"

func declaresImpossible(agentWords string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(chargeNote.ReplaceAllString(agentWords, "")))
	if trimmed == "" || strings.HasPrefix(trimmed, emptyClosingPrefix) {
		return false
	}
	words := toolTraceLine.ReplaceAllString(trimmed, "")
	return declarations.MatchString(words)
}

var transientMarks = []string{
	"connection reset", "connection refused", "temporarily unavailable", "service unavailable",
	"bad gateway", "gateway timeout", "no such host", "i/o timeout", "tls handshake", "unexpected eof",
	"deadline exceeded", "timed out", "timeout",
}

func isTransient(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, mark := range transientMarks {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

var (
	ansiCodes  = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	timings    = regexp.MustCompile(`\(\s*\d+(\.\d+)?\s*(ms|s|m)\s*\)|\b\d+(\.\d+)?\s*(ms|s)\b`)
	digitRuns  = regexp.MustCompile(`\d+`)
	whitespace = regexp.MustCompile(`\s+`)
)

// rustErrorCodes finds a compiler error code such as [e0425]. Its digits are the
// whole point of the line (E0425 and E0308 are different problems), so they are
// turned into letters before all other numbers are blurred away.
var rustErrorCodes = regexp.MustCompile(`\[e(\d{4})\]`)

func rustCodeWord(code string) string {
	var b strings.Builder
	b.WriteString("[ecode-")
	for _, d := range code[2:6] {
		b.WriteRune('a' + (d - '0'))
	}
	b.WriteString("]")
	return b.String()
}

// maxSignature keeps signatures short enough to compare and to store in notes.
const maxSignature = 200

// signatureOf reduces a failure line to what makes it the same failure next
// time: lowercase, without colours, timings, numbers or extra spaces.
func signatureOf(line string) string {
	line = ansiCodes.ReplaceAllString(line, "")
	line = timings.ReplaceAllString(line, "")
	line = rustErrorCodes.ReplaceAllStringFunc(strings.ToLower(line), rustCodeWord)
	line = digitRuns.ReplaceAllString(line, "#")
	line = strings.TrimSpace(whitespace.ReplaceAllString(line, " "))
	if len(line) > maxSignature {
		line = line[:maxSignature]
	}
	return line
}

// signatureOfNote recovers the signature of the failure a ticket's note
// records, so the comparison survives a restart. The note holds the failure's
// text, ending with the output of the check.
func signatureOfNote(note string) string {
	if note == "" {
		return ""
	}
	if line := tellingLine(note); line != "" {
		return signatureOf(line)
	}
	return ""
}
