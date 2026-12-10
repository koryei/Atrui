package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	answer, _, err := o.askParticle(ctx, ticketID, "", askInstructions, question, ticketDefaults{})
	return answer, err
}

// ticketDefaults are fields every ticket planned from one goal starts with.
type ticketDefaults struct {
	// Description is the goal and its reference material.
	Description string
	// AcceptanceCmd is the project's own check, run before a task is merged.
	AcceptanceCmd string
}

// sliceGoal asks the orchestrator to cut a goal into small tickets (one or
// two files each) and adds them to the board.
//
// question is what the orchestrator reads (the goal and anything attached to
// it); defaults are copied onto every ticket so each worker sees the goal and
// the attached material, and every task is checked by the project's own tests.
func (o *orchestrator) sliceGoal(ctx context.Context, thread, question string, defaults ticketDefaults) (string, []string, error) {
	return o.askParticle(ctx, thread, thread, sliceInstructions, question, defaults)
}

const sliceInstructions = `You are the orchestrator. Cut the goal into small tickets, each touching one or two files.
Use the project's existing files and folders where they fit, and any attached reference material.
Reply with one line per ticket and nothing else: NEW_TICKET: <title> | <file1,file2>
Put interface files first, so workers can build on them.

Every ticket must name the exact files it will change, copied from the file list you were given.
A ticket whose files do not exist yet is fine, but its path must sit in a folder that does exist.
Never write a ticket that names no file, and never write a vague one such as "Finish remaining features",
"UI/UX polish", "Improve performance" or "Clean up the code": a worker that is told to polish everything
changes nothing, and the ticket is thrown away. Say which file, and what changes in it.
If the goal is broad, cut it into the smallest pieces that each change one real file.` + "\n" + provableRule

// planGoal asks the orchestrator to cut a goal into tasks, like sliceGoal, but
// returns the tasks instead of queueing them. The caller queues them once the
// project's tests are known to pass, so the plan can be made while those tests
// run without any task starting early.
func (o *orchestrator) planGoal(ctx context.Context, thread, question string, defaults ticketDefaults) ([]blackboard.Ticket, error) {
	var tasks []blackboard.Ticket
	_, _, err := o.ask(ctx, askSpec{
		ticketID: thread, thread: thread, instructions: sliceInstructions, question: question, defaults: defaults,
		tier: pool.TierVolume, model: "particle",
		sink: func(t blackboard.Ticket) error { tasks = append(tasks, t); return nil },
	})
	return tasks, err
}

// askParticle puts a question to the orchestrator. Tickets it asks for are
// added to the board under thread (empty for a worker's question) and their ids
// are returned.
func (o *orchestrator) askParticle(ctx context.Context, ticketID, thread, instructions, question string, defaults ticketDefaults) (string, []string, error) {
	return o.ask(ctx, askSpec{
		ticketID: ticketID, thread: thread, instructions: instructions, question: question, defaults: defaults,
		tier: pool.TierVolume, model: "particle",
	})
}

// askSpec says who is asking what, of which tier of model.
type askSpec struct {
	ticketID, thread, instructions, question string
	defaults                                 ticketDefaults
	tier                                     pool.Tier
	// model, when set, only accepts accounts whose model contains this text.
	model string
	// maxCostUSD and maxAnswerTokens cap the answer; zero keeps the defaults.
	maxCostUSD      float64
	maxAnswerTokens int
	// maxTickets limits how many NEW_TICKET lines are acted on; zero is no limit.
	maxTickets int
	// sink receives each task the answer asks for. Nil puts it on the board at
	// once; a goal's plan collects them instead, so that none is queued before
	// the project's tests are known to pass.
	sink func(blackboard.Ticket) error
}

// ask puts a question to an account of the chosen tier and queues any tickets
// the answer asks for.
func (o *orchestrator) ask(ctx context.Context, spec askSpec) (string, []string, error) {
	ticketID, thread, instructions, question, defaults := spec.ticketID, spec.thread, spec.instructions, spec.question, spec.defaults
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()

	route := pool.Route{TicketID: o.ledgerTicket("ask-" + ticketID), Role: pool.RoleOrchestrator, Force: spec.tier, Model: spec.model}
	lease, err := o.pool.AcquireAccount(route)
	if err != nil {
		return "", nil, errors.New("no orchestrator account is free right now; carry on with your best guess")
	}
	defer o.pool.ReleaseAccount(lease.Account.ID, route.TicketID)

	creds, err := credentialsFor(lease.Account, lease.Tier)
	if err != nil {
		return "", nil, err
	}
	q := harness.Question{
		Agent: harness.AgentGateway, Text: question, Context: instructions,
		Endpoint: creds.Endpoint, APIKey: creds.APIKey, SecretKey: creds.SecretKey, SessionToken: creds.SessionToken, Model: creds.Model,
		MaxCostUSD: spec.maxCostUSD, MaxAnswerTokens: spec.maxAnswerTokens,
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
		return "", nil, fmt.Errorf("the orchestrator could not answer: %w", err)
	case ans.RateLimited || ans.BudgetExhausted:
		return "", nil, errors.New("the orchestrator account is resting; carry on with your best guess")
	}
	text, queued := o.applyAnswerTo(spec.sink, ticketID, thread, defaults, limitTickets(ans.Text, spec.maxTickets))
	return text, queued, nil
}

// applyAnswer adds the prerequisite tickets named in an answer and returns
// the answer with those lines replaced by a note.
func (o *orchestrator) applyAnswer(asker, thread string, defaults ticketDefaults, text string) (string, []string) {
	return o.applyAnswerTo(nil, asker, thread, defaults, text)
}

// applyAnswerTo is applyAnswer with a choice of where each task goes: sink, or
// the board when sink is nil.
func (o *orchestrator) applyAnswerTo(sink func(blackboard.Ticket) error, asker, thread string, defaults ticketDefaults, text string) (string, []string) {
	if sink == nil {
		sink = o.board.AddTicket
	}
	text, checks := splitPersonChecks(text)
	var kept, queued []string
	for i, line := range strings.Split(text, "\n") {
		rest, found := strings.CutPrefix(strings.TrimSpace(line), newTicketMarker)
		if !found {
			kept = append(kept, line)
			continue
		}
		title, files, _ := strings.Cut(rest, "|")
		if thread != "" && needsPerson(title) {
			// A task that asks an agent to prove something live can never pass
			// its gate; it goes on the person's list instead of the queue.
			checks = append(checks, strings.TrimSpace(title))
			kept = append(kept, "(left for a person: "+strings.TrimSpace(title)+")")
			continue
		}
		scope := splitFiles(files)
		if len(scope) == 0 {
			// A task with no files cannot write anything: every write would be
			// outside its scope, so it would run, cost money and be thrown
			// away. Dropping it here is the cheap version of that.
			kept = append(kept, "(dropped a task that named no file: "+strings.TrimSpace(title)+")")
			continue
		}
		t := blackboard.Ticket{
			ID: fmt.Sprintf("%s-%d-%d", asker, i+1, time.Now().Unix()), Title: strings.TrimSpace(title),
			Role: "dev", FileScope: scope, Thread: thread,
			Description: defaults.Description, AcceptanceCmd: defaults.AcceptanceCmd,
		}
		if err := sink(t); err != nil {
			kept = append(kept, "(could not queue a prerequisite ticket: "+err.Error()+")")
			continue
		}
		queued = append(queued, t.ID)
		kept = append(kept, "(queued prerequisite ticket "+t.ID+": "+t.Title+")")
	}
	if thread != "" {
		o.addChecks(thread, checks)
	}
	return strings.TrimSpace(strings.Join(kept, "\n")), queued
}

// addChecks puts things only a person can check on the goal's list and tells
// the feed about each, once.
func (o *orchestrator) addChecks(thread string, checks []string) {
	if len(checks) == 0 {
		return
	}
	var fresh []string
	_, err := newGoalLog(o.repo).update(thread, func(r *goalRecord) {
		for _, c := range checks {
			if !slices.Contains(r.Checks, c) {
				r.Checks = append(r.Checks, c)
				fresh = append(fresh, c)
			}
		}
	})
	if err != nil {
		fresh = checks // an unknown goal: still tell the person
	}
	for _, c := range fresh {
		o.publish(eventGoalChecklist, "", c, map[string]any{"thread": thread})
	}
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

// limitTickets drops every NEW_TICKET line after the first max of them (all are
// kept when max is zero), so a question that should add one task cannot add many.
func limitTickets(answer string, max int) string {
	if max <= 0 {
		return answer
	}
	var kept []string
	seen := 0
	for _, line := range strings.Split(answer, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), newTicketMarker) {
			if seen++; seen > max {
				continue
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
