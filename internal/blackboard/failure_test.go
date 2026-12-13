package blackboard

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// The words the Remy agent gave when it refused the webhook task.
const remyWords = "AgentRun finished the ticket: 0 file(s) written. I couldn't verify a live delivery or run the acceptance command in this environment. [charge not settled after 3 reads over 10s: AgentRun showed held; the cap is held until it settles]"

func failingTests(line string) error {
	return &AcceptanceError{Cmd: "pnpm test", ExitCode: 1, Output: "starting\n" + line + "\nTip: reuse workers"}
}

func TestAnAgentThatWroteNothingAndSaysItCannotIsImpossible(t *testing.T) {
	err := fmt.Errorf("%w. The agent run reported: %s", ErrNothingToCommit, remyWords)
	got := ClassifyFailure(err, remyWords, "")
	if got.Kind != FailureImpossible || !got.Kind.Stops() {
		t.Fatalf("got %+v, want impossible_task that stops the retries", got)
	}
}

func TestAnEmptyResultWithoutADeclarationKeepsTheRetries(t *testing.T) {
	got := ClassifyFailure(ErrNothingToCommit, "AgentRun finished the ticket: 0 file(s) written. Done.", "")
	if got.Kind != FailureOther || got.Kind.Stops() {
		t.Fatalf("got %+v, want an ordinary failure", got)
	}
}

// The agent saying it could not run tests, while it did write files, is the
// everyday case and must never stop a ticket.
func TestARemarkAboutTestsBesideRealWorkIsNotADeclaration(t *testing.T) {
	err := failingTests("FAIL  webhooks.test.ts > sends once")
	got := ClassifyFailure(err, "AgentRun finished the ticket: 2 file(s) written. I couldn't run the tests myself.", "")
	if got.Kind != FailureOther {
		t.Fatalf("got %+v", got)
	}
}

func TestTheChargeNoteIsNotTheAgentsOpinion(t *testing.T) {
	words := "AgentRun finished the ticket: 0 file(s) written. Done. [charge not settled after 3 reads: it could not be read]"
	if got := ClassifyFailure(ErrNothingToCommit, words, ""); got.Kind != FailureOther {
		t.Fatalf("got %+v, the bookkeeping note counted as a refusal", got)
	}
}

func TestTheSameFailingTestTwiceStops(t *testing.T) {
	first := ClassifyFailure(failingTests("FAIL  a.test.ts > sends once (12ms)"), "", "")
	if first.Kind != FailureOther || first.Signature == "" {
		t.Fatalf("first = %+v", first)
	}
	second := ClassifyFailure(failingTests("FAIL  a.test.ts > sends once (87ms)"), "", first.Signature)
	if second.Kind != FailureTestRepeat || !second.Kind.Stops() {
		t.Fatalf("second = %+v, want test_repeat despite the different timing", second)
	}
}

func TestADifferentFailingTestKeepsTheRetries(t *testing.T) {
	first := ClassifyFailure(failingTests("FAIL  a.test.ts > one"), "", "")
	second := ClassifyFailure(failingTests("FAIL  b.test.ts > two"), "", first.Signature)
	if second.Kind != FailureOther {
		t.Fatalf("second = %+v", second)
	}
}

func TestAMissingProgramIsAnEnvironmentError(t *testing.T) {
	err := &AcceptanceError{Cmd: "npm test --silent", ExitCode: 127, Output: "sh: npm: not found"}
	got := ClassifyFailure(err, "", "")
	if got.Kind != FailureEnvironment || !got.Kind.Stops() {
		t.Fatalf("got %+v", got)
	}
}

func TestHiccupsAreTransientAndNeverCountAsRepeats(t *testing.T) {
	for _, err := range []error{
		errors.New("the agent could not run: Post https://x: connection reset by peer"),
		fmt.Errorf("upload: %w", context.DeadlineExceeded),
		errors.New("provider answered 503 Service Unavailable"),
	} {
		got := ClassifyFailure(err, "", "anything")
		if got.Kind != FailureTransient || got.Kind.Stops() || got.Signature != "" {
			t.Errorf("%v: got %+v", err, got)
		}
	}
}

func TestSignaturesIgnoreNumbersColoursAndTimings(t *testing.T) {
	a := signatureOf("\x1b[31mFAIL\x1b[0m  src/a.test.ts:407  expected 1 got 8 (35ms)")
	b := signatureOf("FAIL  src/a.test.ts:411  expected 2 got 9 (4ms)")
	if a != b {
		t.Errorf("%q != %q", a, b)
	}
}

func TestASignatureCanBeRecoveredFromATicketsNote(t *testing.T) {
	err := failingTests("FAIL  a.test.ts > sends once")
	f := ClassifyFailure(err, "", "")
	note := "attempt 1 failed: acceptance command \"pnpm test\" exited with code 1: FAIL  a.test.ts > sends once\nIts output ended with:\nstarting\nFAIL  a.test.ts > sends once\nTip: reuse workers"
	if got := SignatureOfNote(note); got != f.Signature {
		t.Errorf("note signature %q, want %q", got, f.Signature)
	}
	if SignatureOfNote("") != "" {
		t.Error("an empty note has no signature")
	}
}

func TestEmptyClosingMessageWithToolTraceIsNotImpossible(t *testing.T) {
	words := "the agent finished without a closing message\nturn 2: read_file {\"description\":\"This field cannot be empty\"}"
	got := ClassifyFailure(ErrNothingToCommit, words, "")
	if got.Kind != FailureOther || got.Kind.Stops() {
		t.Fatalf("got %+v, want ordinary retryable FailureOther when agent had no closing message", got)
	}
}
