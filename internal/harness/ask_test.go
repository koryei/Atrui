package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGatewayAskIsOneRequestWithoutTools(t *testing.T) {
	api := newFakeAPI(t, answer("Make it public."))
	meter := &fakeMeter{}
	h := NewWith(newGatewayAdapter())

	got, err := h.Ask(context.Background(), Question{
		Agent: AgentGateway, Text: "Should Seat be public?", Context: "ticket T-1",
		Endpoint: api.server.URL + "/v1", APIKey: testKey, Model: "particle-1", Meter: meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Make it public." || got.CostUSD <= 0 {
		t.Fatalf("answer = %+v", got)
	}
	reqs := api.requests()
	if len(reqs) != 1 || len(reqs[0].Tools) != 0 {
		t.Fatalf("requests = %+v", reqs)
	}
	if user := *reqs[0].Messages[1].Content; !strings.Contains(user, "ticket T-1") || !strings.Contains(user, "Should Seat be public?") {
		t.Errorf("question text = %q", user)
	}
}

func TestGatewayAskReportsRateLimit(t *testing.T) {
	api := newFakeAPI(t, scripted{status: 429, body: map[string]any{"error": map[string]any{"message": "slow down"}}})
	meter := &fakeMeter{}
	got, err := NewWith(newGatewayAdapter()).Ask(context.Background(), Question{
		Agent: AgentGateway, Text: "q", Endpoint: api.server.URL + "/v1", APIKey: testKey, Model: "m", Meter: meter,
	})
	if err != nil || !got.RateLimited {
		t.Fatalf("answer = %+v, err = %v", got, err)
	}
}

func TestAskRefusesAgentsThatCannotAnswer(t *testing.T) {
	h := NewWith(codexAdapter{bin: "codex"})
	if _, err := h.Ask(context.Background(), Question{Agent: AgentCodex, Text: "q"}); !errors.Is(err, ErrCannotAsk) {
		t.Fatalf("err = %v, want ErrCannotAsk", err)
	}
	if _, err := h.Ask(context.Background(), Question{Agent: "nope", Text: "q"}); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("err = %v, want ErrUnknownAgent", err)
	}
	g := NewWith(newGatewayAdapter())
	if _, err := g.Ask(context.Background(), Question{Agent: AgentGateway, Text: "  "}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("empty question: err = %v", err)
	}
}

func TestAgentRunAskSendsNoProjectFiles(t *testing.T) {
	f := newFakeAgentRun(t)
	a := quickAdapter()
	meter := newRunMeter(t, 5)
	got, err := NewWith(a).Ask(context.Background(), Question{
		Agent: AgentAgentRun, Text: "Which package owns cooldowns?",
		Endpoint: f.endpoint(), APIKey: testKey, Model: "particle/particle-1", RunMeter: meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "I changed the files." {
		t.Fatalf("answer = %+v", got)
	}
	f.snapshot(func() {
		if len(f.uploaded) != 0 {
			t.Errorf("files were uploaded for a question: %v", f.uploaded)
		}
	})
	if len(meter.granted) != 1 || meter.granted[0] != defaultAskCostUSD {
		t.Errorf("caps granted = %v, want one of %v", meter.granted, defaultAskCostUSD)
	}
}

func TestUnresolvedCheck(t *testing.T) {
	cases := map[string]struct {
		exits []int
		want  bool
	}{
		"none":          {nil, false},
		"passed":        {[]int{0}, false},
		"fixed":         {[]int{1, 0}, false},
		"failed last":   {[]int{0, 1}, true},
		"could not run": {[]int{-1}, true},
	}
	for name, c := range cases {
		if got := unresolvedCheck(c.exits) != ""; got != c.want {
			t.Errorf("%s: unresolved = %v, want %v", name, got, c.want)
		}
	}
}

func TestGatewayReportsAFailedCheckThatWasNeverFixed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check uses sh")
	}
	api := newFakeAPI(t, toolsAsk([2]string{"run_check", `{}`}), answer("done"))
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	req.Check = "exit 3"
	res := runGateway(t, req)
	if len(res.CheckExits) != 1 || res.CheckExits[0] != 3 || res.FailedCheck == "" {
		t.Fatalf("exits = %v, failed = %q", res.CheckExits, res.FailedCheck)
	}
}

func TestCLIAgentsGetNonInteractiveSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the agent")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "fake-agent")
	body := "#!/bin/sh\necho \"$CI $GIT_TERMINAL_PROMPT $ATRUI_TICKET\" > " + out + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	inv := buildCodexInvocation(script, Request{Prompt: "p", WorkDir: dir, SeatHome: dir, Env: []string{"ATRUI_TICKET=T-9"}})
	if _, err := runProcess(context.Background(), inv); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if strings.TrimSpace(string(got)) != "1 0 T-9" {
		t.Fatalf("agent saw %q", got)
	}
}

func TestSeatHomeCannotBeOverriddenByRequestEnv(t *testing.T) {
	inv := buildCodexInvocation("codex", Request{Prompt: "p", WorkDir: "/w", SeatHome: "/seat", Env: []string{"CODEX_HOME=/evil"}})
	if last := inv.Env[len(inv.Env)-1]; last != "CODEX_HOME=/seat" {
		t.Fatalf("last env entry = %q", last)
	}
}

// A question whose charge AgentRun has not settled yet says so: its cost is
// the amount held, not what the answer really cost, and a caller (the doctor
// command) must not present the hold as a price.
func TestAgentRunAskSaysWhenTheChargeIsStillHeld(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(int) map[string]any { return runWithCost("held", 1) }
	got, err := NewWith(quickAdapter()).Ask(context.Background(), Question{
		Agent: AgentAgentRun, Text: "Say OK.",
		Endpoint: f.endpoint(), APIKey: testKey, Model: "particle/particle-1", RunMeter: newRunMeter(t, 5),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.ChargePending || got.CostUSD != 1 {
		t.Errorf("ChargePending = %v, cost = %v, want a pending charge holding $1", got.ChargePending, got.CostUSD)
	}
}
