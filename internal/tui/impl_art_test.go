package tui

import (
	"strings"
	"testing"
)

func TestBannerReturnsStaticWordmark(t *testing.T) {
	got := Banner("ATRUI")
	rows := strings.Split(got, "\n")
	if len(rows) != 6 {
		t.Fatalf("banner rows = %d, want 6:\n%s", len(rows), got)
	}
	if !strings.Contains(rows[0], "_______ _____  _    _ _____") {
		t.Errorf("unexpected wordmark row 0: %q", rows[0])
	}
	if strings.ContainsRune(got, 0x1b) {
		t.Error("banner carries an escape code")
	}
	if Banner("") != "" {
		t.Error("empty banner should be empty")
	}
}

func TestBrailleMarkHasExpectedGeometry(t *testing.T) {
	mark := renderBrailleMark()
	if len(mark) != len(atruiMark) {
		t.Fatalf("mark rows = %d, want %d", len(mark), len(atruiMark))
	}
	joined := strings.Join(atruiMark, "\n")
	if !strings.Contains(joined, "⣿") {
		t.Error("braille mark missing filled cells")
	}
}

func TestColorRampAndBlend(t *testing.T) {
	ramp := hexRamp("#34C46F", "#8A948C", 5)
	if len(ramp) != 5 || ramp[0].Dark != "#34c46f" || ramp[4].Dark != "#8a948c" {
		t.Fatalf("unexpected ramp: %+v", ramp)
	}
	if got := blendHex("not-a-colour", "#8A948C", 0.5); got != "not-a-colour" {
		t.Errorf("blendHex = %q", got)
	}
}
