package main

import (
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
)

func TestDefaultCooldownIsSixtySeconds(t *testing.T) {
	cfg := (orchestratorConfig{}).withDefaults()
	if cfg.DefaultCooldown != 60*time.Second {
		t.Errorf("DefaultCooldown = %v, want 60s", cfg.DefaultCooldown)
	}
}

func TestRunLimitsApplyConfigOverrides(t *testing.T) {
	o := &orchestrator{
		cfg: orchestratorConfig{
			MaxContextTokens: 3_500_000,
			MaxTurns:         40,
			MaxRunCostUSD:    500,
		},
	}
	got := o.runLimits()
	if got.MaxContextTokens != 3_500_000 || got.MaxTurns != 40 || got.MaxCostUSD != 500 {
		t.Fatalf("runLimits() = %+v, want 3500000 / 40 / 500", got)
	}

	r := &ticketRun{o: o, turns: 5, spent: 12.5}
	left, tripped := r.limitsLeft()
	if tripped != "" {
		t.Fatalf("unexpected trip %q", tripped)
	}
	if left.MaxContextTokens != 3_500_000 || left.MaxTurns != 35 || left.MaxCostUSD != 487.5 {
		t.Errorf("limitsLeft() = %+v, want 3500000 / 35 / 487.5", left)
	}
}

func TestStartAcceptsLargeContextAndNoBreakersFlags(t *testing.T) {
	dir := accountProject(t)
	t.Setenv("VIBE_API_KEY", "k0")
	t.Setenv("AGENTRUN_API_KEY_1", "k1")
	t.Setenv("AGENTRUN_API_KEY_2", "k2")

	code, stdout, stderr := runCLI(t, "start", "--dir", dir, "--once", "--addr", "127.0.0.1:0",
		"--max-context", "3500000", "--max-turns", "40", "--max-run-cost", "500",
		"--no-breakers", "--max-concurrent-tests", "4")
	if code != 0 {
		t.Fatalf("start exited %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "tests at once: 4") {
		t.Errorf("stdout missing test gate confirmation:\n%s", stdout)
	}

	for _, bad := range [][]string{
		{"--max-context", "-1"},
		{"--max-turns", "-1"},
		{"--max-run-cost", "-5"},
	} {
		args := append([]string{"start", "--dir", dir}, bad...)
		if code, _, _ := runCLI(t, args...); code != 2 {
			t.Errorf("args %v exited %d, want 2", bad, code)
		}
	}
}

func TestNoBreakersBypassesGoalBreaker(t *testing.T) {
	var tickets []blackboard.Ticket
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		tk := scopedTicket(id)
		tk.Thread = "g1"
		tickets = append(tickets, tk)
	}
	f := newAccountSwarm(t, tickets...)
	f.o.repo = f.repo
	f.o.cfg.NoBreakers = true
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g1", Title: "Goal", State: goalPlanned}))
	f.agent.act = func(int, harness.Request) (harness.Result, error) {
		return harness.Result{Success: true, Summary: refusal}, nil
	}
	f.run()

	// With --no-breakers, T-3 must still run rather than being left untouched as todo.
	if got := f.ticket("T-3"); got.Attempts == 0 {
		t.Fatalf("T-3 had 0 attempts (status=%s); expected --no-breakers to run it", got.Status)
	}
}

func TestNoBreakersBypassesProjectHold(t *testing.T) {
	var tickets []blackboard.Ticket
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		tk := scopedTicket(id)
		tk.AcceptanceCmd = "echo 'sh: npm: not found' >&2; exit 127"
		tickets = append(tickets, tk)
	}
	f := newAccountSwarm(t, tickets...)
	f.o.cfg.NoBreakers = true
	f.run()

	if held := f.o.hold.holding(); held != "" {
		t.Fatalf("projectHold = %q, want empty with --no-breakers", held)
	}
	if got := f.ticket("T-3"); got.Attempts == 0 {
		t.Fatalf("T-3 had 0 attempts (status=%s); expected --no-breakers to keep running", got.Status)
	}
}

func TestCommitCoAuthorsFormatsOrchidWorkerAndSubQModel(t *testing.T) {
	if got := workerCoAuthor("Orchid", "dev", 7); got != "Orchid Builder 07 <builder-07@atrui.tech>" {
		t.Errorf("dev workerCoAuthor = %q", got)
	}
	if got := workerCoAuthor("Orchid", "qa", 12); got != "Orchid QA 12 <qa-12@atrui.tech>" {
		t.Errorf("qa workerCoAuthor = %q", got)
	}
	if got := workerCoAuthor("Orchid", "", 0); got != "Orchid Builder 01 <builder-01@atrui.tech>" {
		t.Errorf("default workerCoAuthor = %q", got)
	}

	for _, model := range []string{"subq-savant-1.4", "subq-savant-1-4", "SubQ/Savant-1.4"} {
		if got := modelCoAuthor(model, "https://api.subq.ai/v1", "subq_1", ""); got != "SubQ Savant 1.4 <savant-1.4@subq.ai>" {
			t.Errorf("modelCoAuthor(%q) = %q, want SubQ Savant 1.4 <savant-1.4@subq.ai>", model, got)
		}
	}

	var c workerCount
	s1, ok1 := c.tryStartSlot(3)
	s2, ok2 := c.tryStartSlot(3)
	s3, ok3 := c.tryStartSlot(3)
	if !ok1 || !ok2 || !ok3 || s1 != 1 || s2 != 2 || s3 != 3 {
		t.Fatalf("slots = (%d,%v) (%d,%v) (%d,%v), want 1,2,3", s1, ok1, s2, ok2, s3, ok3)
	}
	if !c.retireSlot(s2) {
		t.Fatal("retireSlot(2) = false")
	}
	reused, ok := c.tryStartSlot(3)
	if !ok || reused != 2 {
		t.Fatalf("reused slot = (%d,%v), want (2,true)", reused, ok)
	}
}

func TestStartAcceptsOrchidUnattendedFlagsAndDefault1_5MContext(t *testing.T) {
	if harness.DefaultLimits.MaxContextTokens != 1_500_000 {
		t.Fatalf("DefaultLimits.MaxContextTokens = %d, want 1500000", harness.DefaultLimits.MaxContextTokens)
	}
	dir := accountProject(t)
	t.Setenv("VIBE_API_KEY", "k0")
	t.Setenv("AGENTRUN_API_KEY_1", "k1")
	t.Setenv("AGENTRUN_API_KEY_2", "k2")

	code, stdout, stderr := runCLI(t, "start", "--dir", dir, "--once", "--addr", "127.0.0.1:0",
		"--workers", "40", "--max-concurrent-tests", "6", "--ticket-cap", "-1", "--no-breakers")
	if code != 0 {
		t.Fatalf("start exited %d: %s", code, stderr)
	}
	for _, want := range []string{"workers: 40", "tests at once: 6"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}
}

func TestCommitMessageAndShortenHandleVeryLongSlugs(t *testing.T) {
	if got := shorten("anything", 0); got != "" {
		t.Fatalf("shorten(0) = %q, want empty", got)
	}
	if got := shorten("anything", -4); got != "" {
		t.Fatalf("shorten(-4) = %q, want empty", got)
	}
	tk := blackboard.Ticket{
		ID:        "apisguru-apis-extremely-long-enterprise-service-provider-domain-name-v2026-openapi-sdk-mcp",
		Title:     "Add zero-dependency TypeScript SDK and semantic MCP server for extremely long OpenAPI service",
		FileScope: []string{"packages/apisguru-apis-extremely-long-enterprise-service-provider-domain-name-v2026-openapi/src/index.ts"},
	}
	msg := commitMessage(tk)
	if len(msg) > maxSubjectLength {
		t.Fatalf("commitMessage len = %d (%q), want <= %d", len(msg), msg, maxSubjectLength)
	}
}

func TestStartAcceptsCooldownFlag(t *testing.T) {
	dir := accountProject(t)
	t.Setenv("VIBE_API_KEY", "k0")
	t.Setenv("AGENTRUN_API_KEY_1", "k1")
	t.Setenv("AGENTRUN_API_KEY_2", "k2")

	code, _, stderr := runCLI(t, "start", "--dir", dir, "--once", "--addr", "127.0.0.1:0",
		"--cooldown", "10s", "--no-breakers")
	if code != 0 {
		t.Fatalf("start --cooldown 10s exited %d: %s", code, stderr)
	}
}
