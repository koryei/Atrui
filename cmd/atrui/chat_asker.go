package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/koryei/atrui/internal/chat"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// chatAsker is the conversation's one model call. It asks the cheapest account
// that can chat, which is what makes talking to the orchestrator cost a
// fraction of a cent instead of a goal's worth of work, and the answer is
// capped so a runaway reply cannot cost more.
type chatAsker struct{ orch *orchestrator }

func (a chatAsker) Ask(ctx context.Context, p chat.Prompt) (string, error) {
	return a.orch.askPlain(ctx, p)
}

// askPlain puts one question to the cheapest chat account and returns the
// answer as text.
//
// Unlike ask it never queues a ticket. The prompt bar's conversation is talk,
// not work: a line that should start a goal says so in its own answer, and the
// caller starts it with the person's own words. Keeping the two apart is what
// stops "why is the build slow?" from quietly adding a task called "why is the
// build slow?".
func (o *orchestrator) askPlain(ctx context.Context, p chat.Prompt) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()

	route := o.chatRoute(o.ledgerTicket("chat"))
	lease, err := o.pool.AcquireAccount(route)
	if err != nil {
		return "", fmt.Errorf("no account is free to answer: %w", err)
	}
	defer o.pool.ReleaseAccount(lease.Account.ID, route.TicketID)

	creds, err := credentialsFor(lease.Account, lease.Tier)
	if err != nil {
		return "", err
	}
	q := harness.Question{
		Text: p.Question, Context: p.Instructions,
		Endpoint: creds.Endpoint, APIKey: creds.APIKey, Model: creds.Model,
		SecretKey: creds.SecretKey, SessionToken: creds.SessionToken,
		MaxCostUSD: p.MaxCostUSD, MaxAnswerTokens: p.MaxAnswerTokens,
	}
	attachQuestionMeter(&q, lease.Account, route.TicketID, lease.Tier, o.pool)

	ans, err := o.agents.Ask(ctx, q)
	switch {
	case err != nil:
		return "", fmt.Errorf("the orchestrator could not answer: %w", err)
	case ans.RateLimited || ans.BudgetExhausted:
		return "", errors.New("the account is resting")
	}
	return ans.Text, nil
}

// chatRoute picks the account a chat line goes to. A direct chat server
// (OpenAI-compatible or Anthropic) answers in well under a second for a
// fraction of a cent, so it always wins; a run-based platform (AgentRun)
// starts a whole run and holds a dollar against the day's budget, so it is
// asked only when no chat server is connected. The model filter is the
// account's own configured model rather than a hardcoded name, so a roster
// without a "particle" model still gets its questions answered.
func (o *orchestrator) chatRoute(ticketID string) pool.Route {
	route := pool.Route{TicketID: ticketID, Role: pool.RoleOrchestrator, Force: pool.TierVolume}
	if tier, model, ok := cheapestChatModel(o.pool.ListAccounts()); ok {
		route.Force, route.Model = tier, model
	}
	return route
}

// cheapestChatModel names the cheapest tier and model a chat line can use.
// Ready accounts win over resting ones, and direct chat servers win over
// run-based platforms.
func cheapestChatModel(accounts []pool.Account) (pool.Tier, string, bool) {
	for _, wantRuns := range []bool{false, true} {
		for _, readyOnly := range []bool{true, false} {
			for _, a := range accounts {
				if runs := a.ProviderType == pool.ProviderAgentRun; runs != wantRuns {
					continue
				}
				if readyOnly && a.State != pool.StateReady {
					continue
				}
				for _, tier := range []pool.Tier{pool.TierVolume, pool.TierBrain, pool.TierAstra} {
					if tm, ok := a.Tiers[tier]; ok {
						return tier, tm.Model, true
					}
				}
			}
		}
	}
	return "", "", false
}

// agentRunOnlyChat is true when every connected account is run-based, so one
// chat question would start a paid run. The conversation then answers what it
// can from the rules before paying (chat.Options.RulesFirst).
func agentRunOnlyChat(accounts []pool.Account) bool {
	if len(accounts) == 0 {
		return false
	}
	for _, a := range accounts {
		if a.ProviderType != pool.ProviderAgentRun {
			return false
		}
	}
	return true
}
