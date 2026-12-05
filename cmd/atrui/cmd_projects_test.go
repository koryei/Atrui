package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/kpi"
	"github.com/koryei/atrui/internal/projects"
)

func TestProjectsListsPurposeStackAndMoney(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# shop\n\nA small web shop for hand made candles.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module shop\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := []projects.Project{{Name: "shop", Path: dir, Mode: projects.ModeStandard}}
	sc := kpi.Scorecard{Commits: 4, CostPerCommitUSD: 0.02,
		MoneyByProject: map[string]kpi.Money{"shop": {MergedUSD: 0.08, WastedUSD: 0.02, HeldUSD: 1}}}

	var out bytes.Buffer
	writeProjects(&out, list, sc)

	for _, want := range []string{"1 project\n", "candles", "Go", "Goals: 0", "$0.10 spent ($0.08 on commits, $0.02 wasted), $1.00 set aside", "4 commits"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestProjectsWithNoneRegisteredSaysHowToAddOne(t *testing.T) {
	var out bytes.Buffer
	writeProjects(&out, nil, kpi.Scorecard{})
	if !strings.Contains(out.String(), "atrui project add") {
		t.Errorf("got %q", out.String())
	}
}
