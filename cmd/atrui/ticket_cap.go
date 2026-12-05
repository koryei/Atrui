package main

import (
	"fmt"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/kpi"
)

// defaultTicketCapUSD is the most one task may cost across all its tries. Real
// runs cost a few cents, so a task that has used fifty cents has failed enough
// times that a person should look at it.
const defaultTicketCapUSD = 0.50

// ticketSpend is what a ticket has cost so far across its attempts: money
// really spent, plus a guess for runs whose charge has not arrived. The guess
// is the usual cost of a run, not the much larger amount set aside for it,
// which would block a task that has cost a few cents.
func (o *orchestrator) ticketSpend(ticketID string) float64 {
	if o.cfg.Bus == nil {
		return 0
	}
	events, err := o.cfg.Bus.Query(bus.Filter{Types: []string{bus.EventRunUsage}, Project: o.cfg.Project, Limit: 10000})
	if err != nil {
		return 0
	}
	settled, held := kpi.TicketCost(events, o.cfg.Project, ticketID)
	return settled + float64(held)*kpi.TypicalRunCost(events)
}

// overTicketCap reports whether the ticket has used up its allowance, and what
// it has cost.
func (o *orchestrator) overTicketCap(ticketID string) (spent float64, over bool) {
	if o.cfg.TicketCapUSD < 0 {
		return 0, false
	}
	spent = o.ticketSpend(ticketID)
	return spent, spent >= o.cfg.TicketCapUSD
}

// stopAtCap blocks a ticket that has cost its whole allowance. Another try
// would add to a bill that has already bought several answers.
func (r *ticketRun) stopAtCap(spent float64, lastFailure string) {
	o, t := r.o, r.ticket
	attempts := o.attemptsOf(t.ID)
	text := shorten(fmt.Sprintf("This task has cost about $%.2f over %d tries (the limit for one task is $%.2f), so it was stopped. Last problem: %s. Reply \"retry\" to give it a fresh start, or send a smaller goal.",
		spent, attempts, o.cfg.TicketCapUSD, firstLine(lastFailure)), maxNoteLength)
	r.outcome = outcomeBlocked
	o.publish(bus.EventTicketFailed, t.ID, firstLine(text), map[string]any{"attempt": attempts, "kind": "over_cap", "stopped": true})
	o.collab(t.ID, orchestratorName, "You", "Stopped: this task has used its money allowance")
	o.logf("ticket %s: stopped at its cost cap ($%.2f of $%.2f)", t.ID, spent, o.cfg.TicketCapUSD)
	if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, "blocked: "+text); err != nil {
		o.logf("ticket %s: could not block it: %v", t.ID, err)
	}
	o.alertBlocked(t, fmt.Sprintf("%q is blocked.\n\n%s", t.Title, text))
}
