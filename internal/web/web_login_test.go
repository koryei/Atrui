package web

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// sixDigits is what a passcode always looks like: exactly six digits.
var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

func TestPasscodeGeneratesSixDigitsOnFirstOpen(t *testing.T) {
	dir := t.TempDir()

	p, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if code := p.Code(); !sixDigits.MatchString(code) {
		t.Fatalf("Code() = %q, want six digits", code)
	}

	// Opening it again reads the same code rather than making a new one: a
	// person who notes it down keeps it until they rotate it.
	again, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Code() != p.Code() {
		t.Errorf("reopened code %q, want %q", again.Code(), p.Code())
	}
}

func TestPasscodeCheckAcceptsOnlyTheStoredCode(t *testing.T) {
	p, err := NewPasscode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	code := p.Code()

	if !p.Check(code) {
		t.Errorf("Check(%q) = false, want true", code)
	}
	if p.Check("000000") && code != "000000" {
		t.Error("Check accepted a code that is not the stored one")
	}
	// A code pasted from a message still works, with spaces or a "code:" label.
	if !p.Check("  code: " + code + " ") {
		t.Errorf("Check with a pasted label = false, want true")
	}
}

func TestPasscodeRotateReplacesTheCodeAndTheOldOneStopsWorking(t *testing.T) {
	p, err := NewPasscode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := p.Code()

	fresh, err := p.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	if !sixDigits.MatchString(fresh) {
		t.Fatalf("Rotate() = %q, want six digits", fresh)
	}
	if fresh == old {
		t.Errorf("Rotate() returned the old code %q", old)
	}
	if p.Check(old) {
		t.Error("the old code still works after a rotate")
	}
	if !p.Check(fresh) {
		t.Error("the new code does not work")
	}
}

func TestPasscodeOffDisablesTheGate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "passcode"), []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	p, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Off() {
		t.Fatal("Off() = false, want true for a passcode file containing off")
	}
	if p.Code() != "" {
		t.Errorf("Code() = %q while off, want empty", p.Code())
	}
	if p.Check("123456") {
		t.Error("Check accepted a code while the gate is off")
	}
}

func TestPasscodeRejectsNonSixDigitCodesAndKeepsTheFilePrivate(t *testing.T) {
	dir := t.TempDir()
	p, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"12345", "1234567", "abcdef", "", "code:"} {
		if p.Check(bad) {
			t.Errorf("Check(%q) = true, want false", bad)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "passcode"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("passcode file mode = %o, want 600", mode)
	}
}
