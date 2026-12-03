package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordingGate notes when places are taken and given back.
type recordingGate struct {
	acquired, released int
	failWith           error
}

func (g *recordingGate) Acquire(context.Context) (func(), error) {
	if g.failWith != nil {
		return nil, g.failWith
	}
	g.acquired++
	return func() { g.released++ }, nil
}

func TestCheckTakesAGatePlaceAndGivesItBack(t *testing.T) {
	dir := t.TempDir()
	gate := &recordingGate{}
	tools := newToolbox(dir, []string{"a.txt"}, "echo ran > ran.txt").withGate(gate)

	out, err := tools.runCheck(context.Background())
	if err != nil || !strings.Contains(out, "check passed") {
		t.Fatalf("check = %q, %v", out, err)
	}
	if gate.acquired != 1 || gate.released != 1 {
		t.Errorf("gate: acquired %d, released %d; want 1 and 1", gate.acquired, gate.released)
	}
}

func TestCheckGivesTheGatePlaceBackEvenWhenItFails(t *testing.T) {
	gate := &recordingGate{}
	tools := newToolbox(t.TempDir(), nil, "exit 3").withGate(gate)

	out, err := tools.runCheck(context.Background())
	if err != nil || !strings.Contains(out, "check FAILED") {
		t.Fatalf("check = %q, %v", out, err)
	}
	if gate.released != 1 {
		t.Errorf("released %d places, want 1", gate.released)
	}
}

func TestCheckDoesNotRunWithoutAGatePlace(t *testing.T) {
	dir := t.TempDir()
	gate := &recordingGate{failWith: errors.New("shutting down")}
	tools := newToolbox(dir, nil, "echo ran > ran.txt").withGate(gate)

	if _, err := tools.runCheck(context.Background()); err == nil {
		t.Fatal("the check should report that it could not get a place")
	}
	if _, err := os.Stat(filepath.Join(dir, "ran.txt")); err == nil {
		t.Error("the check ran although it never got a place")
	}
}

func TestCheckWithoutAGateStillRuns(t *testing.T) {
	tools := newToolbox(t.TempDir(), nil, "true")
	if out, err := tools.runCheck(context.Background()); err != nil || !strings.Contains(out, "check passed") {
		t.Errorf("check = %q, %v", out, err)
	}
}
