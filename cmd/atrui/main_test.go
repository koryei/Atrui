package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/pool"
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

func TestStatusDisplaysConnectedAccountsCooldownsAndOpenGoals(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "swarm"), 0o755); err != nil {
		t.Fatal(err)
	}
	const roster = `accounts:
  - id: openai_1
    provider_type: openai_compatible
    base_url: "https://api.openai.com/v1"
    api_key_env: OPENAI_API_KEY
    tiers:
      tier2_openai:
        model: gpt-4.1
        prices: { input_per_mtok: 2, output_per_mtok: 8 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 10
    total_budget_usd: 100
  - id: anthropic_1
    provider_type: anthropic
    base_url: "https://api.anthropic.com/v1"
    api_key_env: ANTHROPIC_API_KEY
    tiers:
      tier2_openai:
        model: claude-sonnet-4-6
        prices: { input_per_mtok: 3, output_per_mtok: 15 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 10
    total_budget_usd: 100
  - id: ollama_1
    provider_type: openai_compatible
    base_url: "http://127.0.0.1:11434/v1"
    tiers:
      tier1_particle:
        model: qwen2.5-coder
        prices: { input_per_mtok: 1, output_per_mtok: 2 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 5
    total_budget_usd: 50
  - id: agentrun_1
    provider_type: agentrun
    base_url: "https://api.agentrun.ai/v2"
    api_key_env: AGENTRUN_KEY_1
    tiers:
      tier1_particle:
        model: particle/particle-1
        prices: { input_per_mtok: 0.1, output_per_mtok: 0.5 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 3
    total_budget_usd: 100
`
	if err := os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte(roster), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed a settled charge, a parked hold, and a cooldown in pool.db.
	p, err := pool.Open(filepath.Join(dir, "swarm", "seats.yaml"), pool.OpenOptions{
		DBPath:         filepath.Join(dir, ".atrui", "pool.db"),
		HeldRunCostUSD: heldRunCostUSD,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Reserve("openai_1", "T-1", pool.TierBrain, 1000, 500)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Settle(pool.Usage{PromptTokens: 1000, CompletionTokens: 500}); err != nil {
		t.Fatal(err)
	}
	runRes, err := p.ReserveRun("agentrun_1", "T-2", pool.TierVolume, 1.00, 1.00)
	if err != nil {
		t.Fatal(err)
	}
	if err := runRes.Park("run_2", pool.Usage{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.FailoverAccount("anthropic_1", pool.Route{TicketID: "T-3", Role: pool.RoleDev}, time.Now().Add(2*time.Minute), "429 rate limit"); !errors.Is(err, pool.ErrNoAccountAvailable) && err != nil {
		t.Fatal(err)
	}
	_ = p.Close()

	// Seed an open goal without TASKS.jsonl (connect-only project) first.
	gl := newGoalLog(dir)
	if err := gl.append(goalRecord{
		ID: "g1", Title: "Add health endpoint", State: goalPlanned,
		Wave: 1, Phase: phaseBuilding, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := gl.append(goalRecord{
		ID: "g2", Title: "Old done goal", State: goalPlanned,
		Wave: 1, Phase: phaseVerified, Completed: time.Now(), Created: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, "status", "--dir", dir)
	if code != 0 {
		t.Fatalf("status failed (%d): %s", code, stderr)
	}
	if strings.Contains(stdout, "Seats:   0 total") {
		t.Errorf("account-mode status should not print `Seats: 0 total`:\n%s", stdout)
	}
	for _, want := range []string{
		"Accounts: 4 total | 3 ready | 0 busy | 1 cooling down | 0 budget paused",
		"openai_1",
		"anthropic_1  cooldown",
		"429 rate limit",
		"ollama_1  ready",
		"agentrun_1  ready",
		"$1.00 held",
		"Goals:   1 open | 2 total",
		"g1  working  Add health endpoint",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status output lacks %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "Old done goal") {
		t.Errorf("completed goal should not appear under open goals:\n%s", stdout)
	}
}
