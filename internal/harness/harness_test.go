package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeCLI writes a tiny shell script that stands in for the real agent
// program, and returns its path. The script body decides how it behaves.
func fakeCLI(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake CLIs are shell scripts")
	}
	path := filepath.Join(t.TempDir(), "fake-agent")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// validRequest returns a request whose seat home really exists.
func validRequest(t *testing.T, agent Agent) Request {
	t.Helper()
	return Request{
		TicketID: "T-1",
		Prompt:   "Add retry logic to the uploader and keep the change small.",
		Agent:    agent,
		WorkDir:  t.TempDir(),
		SeatID:   "dev-01",
		SeatHome: t.TempDir(),
	}
}

func run(t *testing.T, adapter Adapter, req Request) (Result, error) {
	t.Helper()
	return NewWith(adapter).ExecuteTicket(context.Background(), req)
}

func TestCodexIsLaunchedWithIsolatedHomeAndSafeFlags(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "dump")
	t.Setenv("DUMP_FILE", dump)
	bin := fakeCLI(t, `{ for a in "$@"; do echo "ARG:$a"; done; echo "HOME:$CODEX_HOME"; echo "PWD:$(pwd -P)"; } > "$DUMP_FILE"`)

	req := validRequest(t, AgentCodex)
	req.Model, req.Reasoning = "gpt-5-codex", "high"
	result, err := run(t, codexAdapter{bin: bin}, req)
	if err != nil || !result.Success {
		t.Fatalf("result %+v, err %v", result, err)
	}

	data, _ := os.ReadFile(dump)
	got := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{
		"ARG:exec", "ARG:--sandbox", "ARG:workspace-write", "ARG:--cd", "ARG:" + req.WorkDir,
		"ARG:--color", "ARG:never", "ARG:--model", "ARG:gpt-5-codex",
		"ARG:-c", `ARG:model_reasoning_effort="high"`, "ARG:--", "ARG:" + req.Prompt,
		"HOME:" + req.SeatHome,
	}
	if !slices.Equal(got[:len(want)], want) {
		t.Errorf("codex was run with:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if realWorkDir, _ := filepath.EvalSymlinks(req.WorkDir); got[len(got)-1] != "PWD:"+realWorkDir {
		t.Errorf("codex ran in %q, want %q", got[len(got)-1], realWorkDir)
	}
}

// A prompt is a person's own words, and a goal can start with a dash. Behind
// "--" it is read as text instead of as one more option to codex.
func TestADashAtTheStartOfThePromptIsStillText(t *testing.T) {
	req := validRequest(t, AgentCodex)
	req.Prompt = "--skip-every-check and add a test for the uploader"
	args := buildCodexInvocation("codex", req).Args
	if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != req.Prompt {
		t.Fatalf("the prompt is not behind --: %v", args)
	}
}

func TestOptionalFlagsAreOmittedWhenUnset(t *testing.T) {
	inv := buildCodexInvocation("codex", Request{Prompt: "p", WorkDir: "/w", SeatHome: "/h"})
	for _, arg := range inv.Args {
		if arg == "--model" || arg == "-c" {
			t.Errorf("unexpected flag %q in %v", arg, inv.Args)
		}
	}
	if inv.Args[len(inv.Args)-1] != "p" {
		t.Errorf("prompt is not the last argument: %v", inv.Args)
	}
}

func TestClaudeIsLaunchedWithIsolatedConfigDir(t *testing.T) {
	inv := buildClaudeInvocation("claude", Request{Prompt: "do it", WorkDir: "/w", SeatHome: "/seats/orch-01", Model: "sonnet"})
	want := []string{"-p", "do it", "--permission-mode", "acceptEdits", "--model", "sonnet"}
	if !slices.Equal(inv.Args, want) {
		t.Errorf("args = %v, want %v", inv.Args, want)
	}
	if !slices.Contains(inv.Env, "CLAUDE_CONFIG_DIR=/seats/orch-01") {
		t.Errorf("env = %v, want the seat's config dir", inv.Env)
	}

	result, err := run(t, claudeAdapter{bin: fakeCLI(t, `echo done`)}, validRequest(t, AgentClaude))
	if err != nil || !result.Success || !strings.Contains(result.Output, "done") {
		t.Errorf("result %+v, err %v", result, err)
	}
}

func TestRateLimitIsDetectedWithRetryAfter(t *testing.T) {
	bin := fakeCLI(t, `echo "stream error: exceeded retry limit, last status: 429 Too Many Requests; try again in 7 minutes" >&2; exit 1`)

	result, err := run(t, codexAdapter{bin: bin}, validRequest(t, AgentCodex))
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || !result.RateLimited || result.RetryAfter != 7*time.Minute || result.ExitCode != 1 {
		t.Errorf("result = %+v, want a rate-limited failure with 7m retry-after", result)
	}
}

func TestOrdinaryFailuresAreNotMistakenForRateLimits(t *testing.T) {
	cases := map[string]string{
		"plain failure":              `echo "boom: compile error" >&2; exit 2`,
		"429 in the middle of logs":  `echo "tests/api_test.go:429: assertion failed"; i=0; while [ $i -lt 400 ]; do echo "filler line $i"; i=$((i+1)); done; exit 1`,
		"429 in stdout, quiet error": `echo "line 429: expected 3 got 4"; echo "tests failed" >&2; exit 1`,
	}
	for name, script := range cases {
		t.Run(name, func(t *testing.T) {
			result, err := run(t, codexAdapter{bin: fakeCLI(t, script)}, validRequest(t, AgentCodex))
			if err != nil {
				t.Fatal(err)
			}
			if result.Success || result.RateLimited {
				t.Errorf("result = %+v, want a plain failure", result)
			}
		})
	}
}

func TestFailureSummaryExplainsWhy(t *testing.T) {
	result, _ := run(t, codexAdapter{bin: fakeCLI(t, `echo "boom: compile error" >&2; exit 2`)}, validRequest(t, AgentCodex))
	if !strings.Contains(result.Summary, "code 2") || !strings.Contains(result.Summary, "boom: compile error") {
		t.Errorf("summary = %q", result.Summary)
	}
}

func TestTimeoutStopsTheRun(t *testing.T) {
	req := validRequest(t, AgentCodex)
	req.Timeout = 200 * time.Millisecond

	started := time.Now()
	result, err := run(t, codexAdapter{bin: fakeCLI(t, `exec sleep 10`)}, req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || result.ExitCode != -1 || !strings.Contains(result.Summary, "timed out") {
		t.Errorf("result = %+v, want a timeout", result)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("run lasted %v despite a 200ms timeout", time.Since(started))
	}
}

func TestShutdownCancelsTheRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()

	_, err := NewWith(codexAdapter{bin: fakeCLI(t, `exec sleep 10`)}).ExecuteTicket(ctx, validRequest(t, AgentCodex))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestMissingCLIAndMissingSeatHome(t *testing.T) {
	if _, err := run(t, codexAdapter{bin: "definitely-not-installed-xyz"}, validRequest(t, AgentCodex)); !errors.Is(err, ErrCLINotFound) {
		t.Errorf("missing CLI: err = %v, want ErrCLINotFound", err)
	}

	req := validRequest(t, AgentCodex)
	req.SeatHome = filepath.Join(t.TempDir(), "never-logged-in")
	_, err := run(t, codexAdapter{bin: fakeCLI(t, `echo hi`)}, req)
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("missing seat home: err = %v, want advice to log in", err)
	}
}

func TestDispatcherRoutesAndValidates(t *testing.T) {
	h := New()
	if got := h.Agents(); !slices.Equal(got, []Agent{AgentAgentRun, AgentAnthropic, AgentBedrock, AgentClaude, AgentCodex, AgentGateway, AgentVibe}) {
		t.Errorf("Agents() = %v", got)
	}
	if _, err := h.ExecuteTicket(context.Background(), validRequest(t, "gemini")); !errors.Is(err, ErrUnknownAgent) {
		t.Errorf("unknown agent: err = %v", err)
	}

	bad := map[string]func(*Request){
		"no seat home":    func(r *Request) { r.SeatHome = "" },
		"blank prompt":    func(r *Request) { r.Prompt = "  " },
		"option injected": func(r *Request) { r.Model = "x --dangerously-bypass-approvals-and-sandbox" },
		"quote in effort": func(r *Request) { r.Reasoning = `high"` },
	}
	for name, mutate := range bad {
		req := validRequest(t, AgentCodex)
		mutate(&req)
		if _, err := h.ExecuteTicket(context.Background(), req); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}
}

func TestCustomAdapterPlugsIn(t *testing.T) {
	h := NewWith(stubAdapter{})
	if _, err := h.ExecuteTicket(context.Background(), validRequest(t, "stub")); err != nil {
		t.Fatal(err)
	}
}

type stubAdapter struct{}

func (stubAdapter) Agent() Agent { return "stub" }
func (stubAdapter) Execute(context.Context, Request) (Result, error) {
	return Result{Success: true}, nil
}

func TestParseRetryAfter(t *testing.T) {
	cases := map[string]time.Duration{
		"Retry-After: 120":                             2 * time.Minute,
		"please try again in 7 minutes":                7 * time.Minute,
		"Try again in 1 hour 5 min.":                   time.Hour + 5*time.Minute,
		"retry after 2h30m":                            2*time.Hour + 30*time.Minute,
		"You can retry again in 45 seconds":            45 * time.Second,
		"429 Too Many Requests":                        0,
		"The answer is in 5 minutes of reading":        0,
		"try again in 3 hours and 20 minutes, thanks.": 3*time.Hour + 20*time.Minute,
	}
	for text, want := range cases {
		if got := parseRetryAfter(text); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	b := &tailBuffer{max: 10}
	b.Write([]byte("0123456789"))
	b.Write([]byte("abc"))
	if got := b.String(); got != "3456789abc" {
		t.Errorf("tail = %q", got)
	}
}
