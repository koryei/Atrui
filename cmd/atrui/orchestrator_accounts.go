package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/pool"
)

// This file is the "paid API account" half of the work loop. When the roster
// lists accounts, every ticket is run through them instead of through command
// line seats:
//
//	routine ticket            -> cheap volume tier (vibe_1 first, then agentrun_*)
//	retry or orchestrator job -> brain tier (agentrun_* only)
//
// Everything that decides WHICH account lives in the pool package. This file
// only asks the pool for one, runs the ticket on it, and reports back.

// claimOnAccount takes the next ticket that has an account free for it, and
// marks the ticket started.
//
// It looks past a ticket whose tier is full or resting. Without that, one
// retried ticket waiting for a brain-tier account would hold up every cheap
// ticket queued behind it, and the cheap accounts would sit idle.
func (o *orchestrator) claimOnAccount() (job, claimResult) {
	tickets, err := o.board.RunnableTickets()
	if err != nil {
		o.logf("cannot read the ticket board: %v", err)
		return job{}, claimNothing
	}
	if len(tickets) == 0 {
		if o.anyInProgress() {
			return job{}, claimNothing
		}
		return job{}, claimDrained
	}

	for _, ticket := range tickets {
		// Attempts counts earlier starts, so it is the number of failures so far.
		route := o.routeFor(ticket)
		lease, err := o.pool.AcquireAccount(route)
		if err != nil {
			if !errors.Is(err, pool.ErrNoAccountAvailable) {
				o.logf("cannot pick an account for ticket %s: %v", ticket.ID, err)
			}
			continue
		}

		note := fmt.Sprintf("started on account %s (%s)", lease.Account.ID, lease.Tier)
		if err := o.board.MarkStatus(ticket.ID, blackboard.StatusInProgress, note); err != nil {
			o.pool.ReleaseAccount(lease.Account.ID, route.TicketID)
			o.logf("cannot start ticket %s: %v", ticket.ID, err)
			return job{}, claimNothing
		}
		o.publish(bus.EventTicketStarted, ticket.ID, ticket.Title, nil)
		return job{ticket: ticket, lease: &lease, route: route}, claimed
	}
	return job{}, claimNothing
}

// holder names what a run is using, for log lines.
func (r *ticketRun) holder() string {
	if r.lease != nil {
		return fmt.Sprintf("account %s (%s)", r.lease.Account.ID, r.lease.Tier)
	}
	return fmt.Sprintf("seat %s (%s)", r.seat.ID, r.seat.Role)
}

// releaseHeld gives back whatever this run took: an account or a seat.
func (r *ticketRun) releaseHeld() error {
	if r.lease != nil {
		return r.o.pool.ReleaseAccount(r.lease.Account.ID, r.route.TicketID)
	}
	return r.o.pool.ReleaseSeat(r.seat.ID)
}

// runOnAccount runs the agent on the leased account. When the account hits a
// rate limit or runs out of daily budget, the pool parks it and hands over the
// next healthy account in the same tier, and the run carries on there.
//
// The safety limits (turns and money) are shared by the whole run, so
// switching accounts never hands the agent a fresh allowance.
//
// It returns true when the agent finished; otherwise the ticket has already
// been dealt with (requeued, failed or blocked).
func (r *ticketRun) runOnAccount(ctx context.Context) bool {
	o, t := r.o, r.ticket

	for failovers := 0; ; {
		limits, tripped := r.limitsLeft()
		if tripped != "" {
			r.stopRunaway(ctx, tripped)
			return false
		}
		req, err := r.accountRequest(limits)
		if err != nil {
			r.fail(ctx, err)
			return false
		}
		r.model = req.Model
		r.endpoint = req.Endpoint

		res, err := o.agents.ExecuteTicket(ctx, req)
		r.spent += res.CostUSD
		r.turns += res.Turns
		if res.CostUSD > 0 {
			// A run that failed or was stopped still cost money. Recording every
			// priced run, not only the good ones, is what lets the figures say
			// how much was wasted.
			r.publishUsage(res)
		}

		switch {
		case ctx.Err() != nil:
			r.requeue("interrupted by shutdown")
			return false
		case err != nil:
			r.fail(ctx, fmt.Errorf("the agent could not run: %w", err))
			return false
		case res.Success:
			o.outages.recovered(r.lease.Account.ID)
			r.failedCheck = res.FailedCheck
			r.agentSummary = strings.TrimSpace(res.Summary)
			r.agentNote = strings.TrimSpace(res.Summary + " " + tailOf(res.Output, 400))
			o.logf("ticket %s: agent finished on %s: %d requests, %d tokens in, %d out, $%.4f (%s)",
				t.ID, r.holder(), r.turns, res.Usage.PromptTokens, res.Usage.CompletionTokens, r.spent, shorten(firstLine(res.Summary), 600))
			return true
		case res.Tripped != "":
			r.stopRunaway(ctx, res.Tripped)
			return false
		case !res.RateLimited && !res.BudgetExhausted && !res.Unavailable && !res.KeyRefused:
			r.fail(ctx, errors.New(res.Summary+tailOf(res.Output, 800)))
			return false
		}

		if !r.moveToNextAccount(ctx, res, failovers) {
			return false
		}
		failovers++
	}
}

// moveToNextAccount parks the failed account and switches the run to the next
// healthy one. It returns false when the ticket was put back on the queue.
func (r *ticketRun) moveToNextAccount(ctx context.Context, res harness.Result, failovers int) bool {
	o, t, failed := r.o, r.ticket, r.lease.Account.ID

	// A budget refusal passes the zero time: the pool parks that account until
	// the next UTC midnight on its own.
	var until time.Time
	reason := "daily budget reached"
	switch {
	case res.KeyRefused:
		// A wrong key is not the ticket's fault either, and trying it again
		// in a minute would only fail again.
		until = time.Now().Add(o.cfg.KeyRefusedCooldown)
		reason = "provider refused the key (check " + r.lease.Account.APIKeyEnv + " in .env)"
	case res.Unavailable:
		// The ticket is not at fault and nothing was spent: rest the account
		// for longer each time it happens again (see outage.go).
		n := o.outages.another(failed)
		until = time.Now().Add(o.outageCooldown(n, res.RetryAfter))
		reason = "provider unavailable (outage " + strconv.Itoa(n) + " in a row)"
	case !res.BudgetExhausted:
		until = time.Now().Add(o.cooldownFor(res.RetryAfter))
		reason = "429 rate limit"
	}

	next, err := o.pool.FailoverAccount(failed, r.route, until, reason)
	switch {
	case errors.Is(err, pool.ErrNoAccountAvailable):
		r.holding = false // the pool already freed the failed account
		r.requeue(reason + " and no other account is free; waiting for one")
		return false
	case err != nil:
		r.fail(ctx, fmt.Errorf("could not switch accounts: %w", err))
		return false
	}

	r.lease = &next // from here finish() releases the new account
	if failovers >= o.cfg.MaxFailovers {
		r.requeue("switched accounts too many times; waiting for them to recover")
		return false
	}
	o.logf("ticket %s: account %s stopped (%s); continuing on %s", t.ID, failed, reason, r.holder())
	return true
}

// accountRequest builds one run on the current account. The kind of account
// decides how it is run and paid for:
//
//	openai_compatible  Atrui's own agent loop; every request goes through the ledger
//	bedrock            the same loop over Amazon Bedrock's Converse API
//	agentrun           AgentRun runs the agent itself; one spending cap for the whole run
func (r *ticketRun) accountRequest(limits harness.Limits) (harness.Request, error) {
	o, t, lease := r.o, r.ticket, r.lease

	creds, err := credentialsFor(lease.Account, lease.Tier)
	if err != nil {
		return harness.Request{}, err
	}
	req := harness.Request{
		TicketID:  t.ID,
		Title:     t.Title,
		Prompt:    r.taskPrompt(),
		Agent:     agentForProvider(lease.Account.ProviderType),
		WorkDir:   r.env.Path,
		Timeout:   o.cfg.TicketTimeout,
		Model:     creds.Model,
		Endpoint:  creds.Endpoint,
		APIKey:    creds.APIKey,
		SecretKey: creds.SecretKey, SessionToken: creds.SessionToken,
		FileScope: t.FileScope,
		Check:     t.AcceptanceCmd,
		Limits:    limits,
		TestGate:  o.testGate,

		OnProgress: r.progressSink(),
	}
	o.applyPass7(&req, t)
	accountID := lease.Account.ID

	if lease.Account.ProviderType == pool.ProviderAgentRun {
		if o.cfg.ProjectBrief != "" {
			// AgentRun runs do not see the gateway's frozen prefix, so the
			// agent is told what the project is for in its own instructions.
			req.Prompt = "About this project:\n" + o.cfg.ProjectBrief + "\n\n" + req.Prompt
		}
		req.Agent = harness.AgentAgentRun
		req.RunMeter = ledgerRunMeter{ledger: o.pool, accountID: accountID, ticketID: r.route.TicketID, tier: lease.Tier}
		// AgentRun is told to stop at this much. The roster may set a smaller
		// cap for the tier (run_cap_usd) so that several runs share its budget.
		if runCap := lease.Account.Tiers[lease.Tier].RunCapUSD; runCap > 0 {
			req.Limits.MaxCostUSD = min(limits.MaxCostUSD, runCap)
		}
		return req, nil
	}

	// Every request is paid through the ledger, which is where the daily and
	// total ceilings are enforced.
	req.Meter = ledgerMeter{ledger: o.pool, accountID: accountID, ticketID: r.route.TicketID, tier: lease.Tier}
	return req, nil
}

// runLimits returns the base limits for one API-account run, applying any
// positive config overrides on top of harness.DefaultLimits.
func (o *orchestrator) runLimits() harness.Limits {
	limits := harness.DefaultLimits
	if o.cfg.MaxContextTokens > 0 {
		limits.MaxContextTokens = o.cfg.MaxContextTokens
	}
	if o.cfg.MaxTurns > 0 {
		limits.MaxTurns = o.cfg.MaxTurns
	}
	if o.cfg.MaxRunCostUSD > 0 {
		limits.MaxCostUSD = o.cfg.MaxRunCostUSD
	}
	return limits
}

// limitsLeft is what the run may still use. When nothing is left it names the
// limit that was reached ("turns" or "cost").
func (r *ticketRun) limitsLeft() (harness.Limits, string) {
	limits := r.o.runLimits()
	limits.MaxTurns -= r.turns
	limits.MaxCostUSD -= r.spent
	switch {
	case limits.MaxTurns <= 0:
		return limits, "turns"
	case limits.MaxCostUSD <= 0:
		return limits, "cost"
	}
	return limits, ""
}

// stopRunaway handles a run that hit a safety limit: tell a human (nobody has
// to answer) and count the attempt as failed, so a ticket that keeps running
// away ends up blocked rather than burning money forever.
func (r *ticketRun) stopRunaway(ctx context.Context, limit string) {
	t := r.ticket
	base := r.o.runLimits()
	what := fmt.Sprintf("used more than %d turns", base.MaxTurns)
	if limit == "cost" {
		what = fmt.Sprintf("spent more than $%.2f", base.MaxCostUSD)
	}
	summary := fmt.Sprintf("the run %s (%d requests, $%.4f) and was stopped by the safety limit", what, r.turns, r.spent)

	r.o.alertRunaway(t, summary)
	r.fail(ctx, errors.New(summary))
}

// alertRunaway tells a human a run was stopped. It is a notice, so unlike a
// failure alert it is not tracked for a reply.
func (o *orchestrator) alertRunaway(t blackboard.Ticket, summary string) {
	ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
	defer cancel()

	_, err := o.notifier.AlertHuman(ctx, notify.Alert{
		Kind:     notify.KindRunaway,
		TicketID: t.ID,
		Message:  fmt.Sprintf("%q: %s.", t.Title, summary),
	})
	if err != nil {
		o.logf("ticket %s: could not send the safety-limit alert: %v", t.ID, err)
	}
}
