package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/koryei/atrui/internal/chat"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// chatAsker is the conversation's one model call. It asks the cheap tier, which
// is what makes talking to the orchestrator cost a fraction of a cent instead
// of a goal's worth of work: particle-1 answers a chat line for well under a
// thousandth of a dollar, and the answer is capped so a runaway reply cannot
// cost more.
type chatAsker struct{ orch *orchestrator }

func (a chatAsker) Ask(ctx context.Context, p chat.Prompt) (string, error) {
	return a.orch.askPlain(ctx, p)
}

// askPlain puts one question to the cheap tier and returns the answer as text.
//
// Unlike ask it never queues a ticket. The prompt bar's conversation is talk,
// not work: a line that should start a goal says so in its own answer, and the
// caller starts it with the person's own words. Keeping the two apart is what
// stops "why is the build slow?" from quietly adding a task called "why is the
// build slow?".
func (o *orchestrator) askPlain(ctx context.Context, p chat.Prompt) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()

	route := pool.Route{
		TicketID: o.ledgerTicket("chat"),
		Role:     pool.RoleOrchestrator,
		Force:    pool.TierVolume,
		Model:    "particle",
	}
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
		Agent: harness.AgentGateway, Text: p.Question, Context: p.Instructions,
		Endpoint: creds.Endpoint, APIKey: creds.APIKey, SecretKey: creds.SecretKey, SessionToken: creds.SessionToken, Model: creds.Model,
		MaxCostUSD: p.MaxCostUSD, MaxAnswerTokens: p.MaxAnswerTokens,
	}
	if lease.Account.ProviderType == pool.ProviderBedrock {
		q.Agent = harness.AgentBedrock
	}
	if lease.Account.ProviderType == pool.ProviderAgentRun {
		q.Agent = harness.AgentAgentRun
		q.RunMeter = ledgerRunMeter{ledger: o.pool, accountID: lease.Account.ID, ticketID: route.TicketID, tier: lease.Tier}
	} else {
		q.Meter = ledgerMeter{ledger: o.pool, accountID: lease.Account.ID, ticketID: route.TicketID, tier: lease.Tier}
	}

	ans, err := o.agents.Ask(ctx, q)
	switch {
	case err != nil:
		return "", fmt.Errorf("the orchestrator could not answer: %w", err)
	case ans.RateLimited || ans.BudgetExhausted:
		return "", errors.New("the account is resting")
	}
	return ans.Text, nil
}
