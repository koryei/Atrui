package harness

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func validRequest(agent Agent) Request {
	return Request{
		TicketID: "T-1",
		Prompt:   "Add retry logic to the uploader and keep the change small.",
		Agent:    agent,
		WorkDir:  "/work/T-1",
		SeatID:   "dev-01",
		SeatHome: "/seats/dev-01",
	}
}

func TestExecuteTicketRunsBothBuiltInAgents(t *testing.T) {
	h := New()
	for _, agent := range []Agent{AgentCodex, AgentClaude} {
		result, err := h.ExecuteTicket(context.Background(), validRequest(agent))
		if err != nil {
			t.Fatalf("%s: %v", agent, err)
		}
		if !result.Success || !strings.Contains(result.Summary, string(agent)) {
			t.Errorf("%s: result = %+v", agent, result)
		}
	}
}

func TestAgentsAreListedSorted(t *testing.T) {
	got := New().Agents()
	if !slices.Equal(got, []Agent{AgentClaude, AgentCodex}) {
		t.Errorf("Agents() = %v", got)
	}
}

func TestUnknownAgentIsRejected(t *testing.T) {
	_, err := New().ExecuteTicket(context.Background(), validRequest("gemini"))
	if !errors.Is(err, ErrUnknownAgent) {
		t.Errorf("err = %v, want ErrUnknownAgent", err)
	}
}

func TestInvalidRequestIsRejected(t *testing.T) {
	missingHome := validRequest(AgentCodex)
	missingHome.SeatHome = ""
	missingPrompt := validRequest(AgentCodex)
	missingPrompt.Prompt = "  "

	for name, req := range map[string]Request{"seat home": missingHome, "prompt": missingPrompt} {
		_, err := New().ExecuteTicket(context.Background(), req)
		if !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("missing %s: err = %v, want ErrInvalidRequest", name, err)
		}
	}
}

func TestSeatHomeIsIsolatedPerAgent(t *testing.T) {
	req := validRequest(AgentCodex)

	codex := buildCodexCommand(req)
	if !slices.Contains(codex.Env, "CODEX_HOME=/seats/dev-01") || codex.Args[0] != "exec" {
		t.Errorf("codex command = %+v", codex)
	}
	claude := buildClaudeCommand(req)
	if !slices.Contains(claude.Env, "CLAUDE_CONFIG_DIR=/seats/dev-01") || claude.Args[0] != "-p" {
		t.Errorf("claude command = %+v", claude)
	}
}

func TestCommandStringHidesLongPrompts(t *testing.T) {
	got := buildCodexCommand(validRequest(AgentCodex)).String()
	if strings.Contains(got, "retry logic") || !strings.Contains(got, "chars>") {
		t.Errorf("String() = %q, want the prompt replaced by its length", got)
	}
}

func TestCustomAdapterPlugsIn(t *testing.T) {
	h := NewWith(stubAdapter{})
	if _, err := h.ExecuteTicket(context.Background(), validRequest("stub")); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ExecuteTicket(context.Background(), validRequest(AgentCodex)); !errors.Is(err, ErrUnknownAgent) {
		t.Errorf("codex should not be registered: err = %v", err)
	}
}

type stubAdapter struct{}

func (stubAdapter) Agent() Agent { return "stub" }
func (stubAdapter) Execute(context.Context, Request) (Result, error) {
	return Result{Success: true}, nil
}
