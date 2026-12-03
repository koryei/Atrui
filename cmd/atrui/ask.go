package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// askTimeout bounds how long a worker waits for the orchestrator's answer.
const askTimeout = 60 * time.Second

// newTicketMarker starts a line in which the orchestrator asks for a
// prerequisite ticket: "NEW_TICKET: title | file1,file2".
const newTicketMarker = "NEW_TICKET:"

const askInstructions = `You are the orchestrator answering a worker's question. Answer in at most 80 words.
If a missing interface must exist first, add one line per prerequisite: NEW_TICKET: <title> | <file1,file2>
(at most two files, and only interface files).`

// askOrchestrator puts a worker's question to the orchestrator model (the
// cheap tier-1 particle-1 account). Prerequisite tickets it asks for are added
// to the board. With no daemon account free it says so at once, so the worker
// can carry on with its best guess instead of waiting.
func (o *orchestrator) askOrchestrator(ctx context.Context, ticketID, question string) (string, error) {
	return o.askParticle(ctx, ticketID, askInstructions, question)
}

// sliceGoal asks the orchestrator to cut a goal into small tickets (one or
// two files each) and adds them to the board.
func (o *orchestrator) sliceGoal(ctx context.Context, goal string) (string, error) {
	return o.askParticle(ctx, "goal", sliceInstructions, goal)
}

const sliceInstructions = `You are the orchestrator. Cut the goal into small tickets, each touching one or two files.
Reply with one line per ticket and nothing else: NEW_TICKET: <title> | <file1,file2>
Put interface files first, so workers can build on them.`

func (o *orchestrator) askParticle(ctx context.Context, ticketID, instructions, question string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()

	route := pool.Route{TicketID: o.ledgerTicket("ask-" + ticketID), Role: pool.RoleOrchestrator, Force: pool.TierVolume, Model: "particle"}
	lease, err := o.pool.AcquireAccount(route)
	if err != nil {
		return "", errors.New("no orchestrator account is free right now; carry on with your best guess")
	}
	defer o.pool.ReleaseAccount(lease.Account.ID, route.TicketID)

	creds, err := credentialsFor(lease.Account, lease.Tier)
	if err != nil {
		return "", err
	}
	q := harness.Question{
		Agent: harness.AgentGateway, Text: question, Context: instructions,
		Endpoint: creds.Endpoint, APIKey: creds.APIKey, Model: creds.Model,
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
		return "", errors.New("the orchestrator account is resting; carry on with your best guess")
	}
	return o.applyAnswer(ticketID, ans.Text), nil
}

// applyAnswer adds the prerequisite tickets named in an answer and returns
// the answer with those lines replaced by a note.
func (o *orchestrator) applyAnswer(asker, text string) string {
	var kept []string
	for i, line := range strings.Split(text, "\n") {
		rest, found := strings.CutPrefix(strings.TrimSpace(line), newTicketMarker)
		if !found {
			kept = append(kept, line)
			continue
		}
		title, files, _ := strings.Cut(rest, "|")
		t := blackboard.Ticket{
			ID: fmt.Sprintf("%s-%d-%d", asker, i+1, time.Now().Unix()), Title: strings.TrimSpace(title),
			Role: "dev", FileScope: splitFiles(files),
		}
		if err := o.board.AddTicket(t); err != nil {
			kept = append(kept, "(could not queue a prerequisite ticket: "+err.Error()+")")
			continue
		}
		kept = append(kept, "(queued prerequisite ticket "+t.ID+": "+t.Title+")")
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func splitFiles(list string) []string {
	var files []string
	for _, f := range strings.Split(list, ",") {
		if f = strings.TrimSpace(f); f != "" {
			files = append(files, f)
		}
	}
	return files
}
