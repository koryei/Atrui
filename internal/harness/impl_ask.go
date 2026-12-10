package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// A Question is how a worker that is stuck reaches the orchestrator: one
// short exchange, no tools, no files changed. Both paid adapters can answer.

const (
	defaultAskTokens  = 600
	defaultAskCostUSD = 1.00 // the hosted minimum for one run; only the real cost is billed
	// askInstructions keep the orchestrator's answer short and decisive, so
	// the worker that asked can carry on at once.
	askInstructions = `You are the orchestrator of a team of coding agents. A worker is asking you a question about its ticket. Answer in at most five short lines: a clear decision, and if a missing piece must be built first, say which interface or file. Never ask a question back.`
)

// askPrompt joins the background and the question.
func askPrompt(q Question) string {
	if c := strings.TrimSpace(q.Context); c != "" {
		return "Background:\n" + c + "\n\nQuestion:\n" + strings.TrimSpace(q.Text)
	}
	return strings.TrimSpace(q.Text)
}

// Ask implements Asker for the gateway: one chat completion without tools,
// paid for through the question's Meter.
func (g gatewayAdapter) Ask(ctx context.Context, q Question) (Answer, error) {
	return askWith(ctx, q, &chatClient{http: g.client, endpoint: q.Endpoint, key: q.APIKey})
}

// askWith is one question over any completer, paid for through the question's
// Meter.
func askWith(ctx context.Context, q Question, client completer) (Answer, error) {
	if q.Meter == nil {
		return Answer{}, fmt.Errorf("%w: a meter is required", ErrInvalidRequest)
	}
	if err := checkEndpoint(q.Endpoint); err != nil {
		return Answer{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	maxTokens := q.MaxAnswerTokens
	if maxTokens <= 0 {
		maxTokens = defaultAskTokens
	}
	msgs := []chatMessage{
		{Role: "system", Content: text(askInstructions)},
		{Role: "user", Content: text(askPrompt(q))},
	}
	reservation, err := q.Meter.Reserve(conversationTokens(msgs, 0), maxTokens)
	switch {
	case errors.Is(err, ErrBudgetExhausted):
		return Answer{BudgetExhausted: true}, nil
	case err != nil:
		return Answer{}, fmt.Errorf("reserve budget: %w", err)
	}

	reply, err := client.complete(ctx, chatRequest{Model: q.Model, Messages: msgs, MaxAnswerTokens: maxTokens})
	if err != nil {
		reservation.Cancel()
		var api *apiError
		if errors.As(err, &api) && api.RateLimited {
			return Answer{RateLimited: true}, nil
		}
		return Answer{}, err
	}
	cost, err := reservation.Settle(reply.Usage)
	if err != nil {
		return Answer{}, fmt.Errorf("record spending: %w", err)
	}
	answer := ""
	if reply.Message.Content != nil {
		answer = strings.TrimSpace(*reply.Message.Content)
	}
	return Answer{Text: answer, Usage: reply.Usage, CostUSD: cost}, nil
}

// Ask implements Asker for AgentRun. AgentRun only offers whole runs, so the
// question becomes a small run on an empty work folder: no project file is
// sent, none can come back, and the run's cap is the question's MaxCostUSD.
func (a *agentRunAdapter) Ask(ctx context.Context, q Question) (Answer, error) {
	if q.RunMeter == nil {
		return Answer{}, fmt.Errorf("%w: a run meter is required", ErrInvalidRequest)
	}
	empty, err := os.MkdirTemp("", "atrui-ask-")
	if err != nil {
		return Answer{}, fmt.Errorf("create an empty work folder: %w", err)
	}
	defer os.RemoveAll(empty)

	capUSD := q.MaxCostUSD
	if capUSD <= 0 {
		capUSD = defaultAskCostUSD
	}
	res, err := a.Execute(ctx, Request{
		TicketID: "ask", Title: "question", Agent: AgentAgentRun,
		Prompt:  askInstructions + "\n\n" + askPrompt(q),
		WorkDir: empty, Endpoint: q.Endpoint, APIKey: q.APIKey, Model: q.Model,
		RunMeter: q.RunMeter, Limits: Limits{MaxCostUSD: capUSD},
	})
	if err != nil {
		return Answer{}, err
	}
	answer := Answer{Usage: res.Usage, CostUSD: res.CostUSD, RateLimited: res.RateLimited, BudgetExhausted: res.BudgetExhausted, ChargePending: res.ChargePending}
	if res.Success {
		answer.Text = strings.TrimSpace(res.Output)
	} else if !res.RateLimited && !res.BudgetExhausted {
		return answer, fmt.Errorf("the question could not be answered: %s", res.Summary)
	}
	return answer, nil
}
