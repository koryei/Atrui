package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// runCLI runs one atrui invocation and captures what it printed.
func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// initProject creates a fresh project folder with the default swarm files.
func initProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if code, _, stderr := runCLI(t, "init", "--dir", dir); code != 0 {
		t.Fatalf("init failed (%d): %s", code, stderr)
	}
	return dir
}

func TestInitCreatesFilesAndNeverOverwrites(t *testing.T) {
	dir := initProject(t)
	roster := filepath.Join(dir, "swarm", "seats.yaml")
	if _, err := os.Stat(filepath.Join(dir, "swarm", "TASKS.jsonl")); err != nil {
		t.Fatal(err)
	}

	// A person edits their roster, then runs init again by accident.
	if err := os.WriteFile(roster, []byte("my edits"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := runCLI(t, "init", "--dir", dir)
	if code != 0 || !strings.Contains(stdout, "kept existing") {
		t.Errorf("second init: code %d, output %q", code, stdout)
	}
	if data, _ := os.ReadFile(roster); string(data) != "my edits" {
		t.Errorf("init overwrote the roster: %q", data)
	}
}

func TestSeatsListsTheWholeRoster(t *testing.T) {
	dir := initProject(t)

	code, stdout, stderr := runCLI(t, "seats", "--dir", dir)
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	// One header row plus 20 seats.
	if lines := strings.Count(strings.TrimSpace(stdout), "\n") + 1; lines != 21 {
		t.Errorf("printed %d lines, want 21:\n%s", lines, stdout)
	}
	for _, want := range []string{"orch-01", "reserve-04", "ready"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output is missing %q", want)
		}
	}
}

func TestStatusSummarisesSeatsAndTickets(t *testing.T) {
	dir := initProject(t)

	code, stdout, stderr := runCLI(t, "status", "--dir", dir)
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	for _, want := range []string{"20 total | 20 ready", "3 total | 3 todo", "T-001"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output is missing %q:\n%s", want, stdout)
		}
	}
}

func TestCommandsExplainAMissingInit(t *testing.T) {
	code, _, stderr := runCLI(t, "seats", "--dir", t.TempDir())
	if code != 1 || !strings.Contains(stderr, "atrui init") {
		t.Errorf("code %d, stderr %q; want exit 1 with an `atrui init` hint", code, stderr)
	}
}

func TestUsageMistakesExitWithTwo(t *testing.T) {
	for name, args := range map[string][]string{
		"no command":      {},
		"unknown command": {"explode"},
		"bad flag":        {"seats", "--nope"},
	} {
		if code, _, _ := runCLI(t, args...); code != 2 {
			t.Errorf("%s: exit code %d, want 2", name, code)
		}
	}
	if code, stdout, _ := runCLI(t, "help"); code != 0 || !strings.Contains(stdout, "Commands:") {
		t.Errorf("help: code %d, output %q", code, stdout)
	}
	_, stdout, _ := runCLI(t, "help")
	for _, want := range []string{"Star this on GitHub", "Made by Aarav Banshiwala / Koryei", "koryei.tech", "aarav.wtf"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help lacks the credit line part %q", want)
		}
	}
}

// syncBuffer lets the test read output while serve is still writing it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestServeStartsDashboardAndStopsCleanly(t *testing.T) {
	dir := initProject(t)
	a, err := newApp(dir, false)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- serve(ctx, a, "127.0.0.1:0", orchestratorConfig{}, &out) }()

	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(out.String(), "Dashboard: http://127.0.0.1:") {
		if time.Now().After(deadline) {
			t.Fatalf("dashboard never announced itself; output so far: %q", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after the context ended")
	}
}

func TestAppStatusBuildsDashboardSnapshot(t *testing.T) {
	a, err := newApp(initProject(t), false)
	if err != nil {
		t.Fatal(err)
	}
	status, err := a.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Seats) != 20 || len(status.Tickets) != 3 {
		t.Errorf("seats %d, tickets %d; want 20 and the 3 example tickets", len(status.Seats), len(status.Tickets))
	}
}

func TestDashboardURLIsClickable(t *testing.T) {
	cases := map[string]string{
		"[::]:3000":      "http://localhost:3000",
		":3000":          "http://localhost:3000",
		"0.0.0.0:3000":   "http://localhost:3000",
		"127.0.0.1:4000": "http://127.0.0.1:4000",
	}
	for in, want := range cases {
		if got := dashboardURL(in); got != want {
			t.Errorf("dashboardURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInitKeepsRunTimeStateOutOfGitWithoutDuplicates(t *testing.T) {
	dir := t.TempDir()
	existing := "node_modules/" // no trailing newline, as editors sometimes leave it
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ { // the second run must not add the line again
		if code, _, stderr := runCLI(t, "init", "--dir", dir); code != 0 {
			t.Fatalf("init failed (%d): %s", code, stderr)
		}
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(data) != "node_modules/\n.atrui/\n" {
		t.Errorf(".gitignore = %q", data)
	}
}
