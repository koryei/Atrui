package blackboard

import (
	"strings"
	"testing"
)

// What `cargo check --message-format=short` prints for one compiler error. The
// last line is the same for every compiler error in the world.
func cargoShort(code, message string) string {
	return strings.Join([]string{
		"    Checking shapes v0.1.0 (/work/shapes)",
		"src/area.rs:12:5: error[" + code + "]: " + message,
		"error: could not compile `shapes` (lib) due to 1 previous error",
	}, "\n")
}

func cargoFailure(output string) error {
	return &AcceptanceError{Cmd: "cargo test --workspace --message-format=short", ExitCode: 101, Output: output}
}

func TestACompilerErrorIsShownInsteadOfCouldNotCompile(t *testing.T) {
	got := TellingLine(cargoShort("E0425", "cannot find value `radius` in this scope"))
	if !strings.Contains(got, "E0425") || strings.Contains(got, "could not compile") {
		t.Fatalf("telling line = %q, want the compiler error itself", got)
	}
}

func TestACargoTestFailureNamesTheTestThatFailed(t *testing.T) {
	out := strings.Join([]string{
		"running 2 tests",
		"test area::circle ... ok",
		"test area::square ... FAILED",
		"",
		"failures:",
		"---- area::square stdout ----",
		"thread 'area::square' panicked at src/area.rs:30:9:",
		"assertion `left == right` failed",
		"test result: FAILED. 1 passed; 1 failed; 0 ignored",
		"error: test failed, to rerun pass `-p shapes --lib`",
	}, "\n")
	if got := TellingLine(out); got != "test area::square ... FAILED" {
		t.Fatalf("telling line = %q", got)
	}
}

func TestADifferentCompilerErrorCodeIsADifferentFailure(t *testing.T) {
	first := ClassifyFailure(cargoFailure(cargoShort("E0425", "cannot find value `radius` in this scope")), "", "")
	second := ClassifyFailure(cargoFailure(cargoShort("E0308", "mismatched types")), "", first.Signature)
	if second.Kind != FailureOther || first.Signature == second.Signature {
		t.Fatalf("first = %+v, second = %+v: two different errors must not look like a repeat", first, second)
	}
}

func TestTheSameCompilerErrorOnAnotherLineIsARepeat(t *testing.T) {
	first := ClassifyFailure(cargoFailure(cargoShort("E0425", "cannot find value `radius` in this scope")), "", "")
	moved := strings.Replace(cargoShort("E0425", "cannot find value `radius` in this scope"), "12:5", "47:9", 1)
	second := ClassifyFailure(cargoFailure(moved), "", first.Signature)
	if second.Kind != FailureTestRepeat {
		t.Fatalf("second = %+v, want a repeat although the line number moved", second)
	}
}

func TestOtherToolsKeepTheirOwnTellingLine(t *testing.T) {
	out := "building\nFAIL  a.test.ts > sends once\nerror: something unrelated\nTip: reuse workers"
	if got := TellingLine(out); got != "FAIL  a.test.ts > sends once" {
		t.Fatalf("telling line = %q", got)
	}
}
