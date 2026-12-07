package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/web"
)

// runPasscodeIn runs the command in a folder and returns what it printed.
func runPasscodeIn(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := runPasscode(append([]string{"--dir", dir}, args...), &out, &errOut)
	return out.String(), err
}

func TestPasscodeCommandPrintsTheCode(t *testing.T) {
	dir := t.TempDir()

	out, err := runPasscodeIn(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := web.NewPasscode(filepath.Join(dir, stateDirName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, p.Code()) {
		t.Errorf("printed %q, want it to contain the code %q", out, p.Code())
	}
	if !strings.Contains(out, "http") {
		t.Errorf("printed %q, want the address to type the code at", out)
	}
}

func TestPasscodeNewRotatesAndPrintsSomethingNew(t *testing.T) {
	dir := t.TempDir()
	before, err := runPasscodeIn(t, dir)
	if err != nil {
		t.Fatal(err)
	}

	after, err := runPasscodeIn(t, dir, "new")
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Errorf("passcode new printed the same thing: %q", after)
	}
	p, err := web.NewPasscode(filepath.Join(dir, stateDirName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after, p.Code()) {
		t.Errorf("printed %q, want the new code %q", after, p.Code())
	}
}

func TestPasscodeOffAndOn(t *testing.T) {
	dir := t.TempDir()

	off, err := runPasscodeIn(t, dir, "off")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(off), "off") {
		t.Errorf("passcode off printed %q", off)
	}
	p, err := web.NewPasscode(filepath.Join(dir, stateDirName))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Off() {
		t.Fatal("the gate is still on after passcode off")
	}

	on, err := runPasscodeIn(t, dir, "on")
	if err != nil {
		t.Fatal(err)
	}
	p, err = web.NewPasscode(filepath.Join(dir, stateDirName))
	if err != nil {
		t.Fatal(err)
	}
	if p.Off() {
		t.Fatal("the gate is still off after passcode on")
	}
	if !strings.Contains(on, p.Code()) {
		t.Errorf("passcode on printed %q, want the fresh code %q", on, p.Code())
	}
}

func TestPasscodeRejectsAnUnknownAction(t *testing.T) {
	dir := t.TempDir()
	if _, err := runPasscodeIn(t, dir, "shuffle"); err == nil {
		t.Fatal("an unknown action was accepted")
	}
	if _, err := runPasscodeIn(t, dir, "new", "extra"); err == nil {
		t.Fatal("a trailing argument was accepted")
	}
}
