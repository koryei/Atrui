package main

import (
	"context"
	"io"
	"log"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// defaultChargeCheckEvery is how often runs still waiting for their real cost
// are looked at. AgentRun settles a charge within a few minutes, so a check
// every half minute is plenty and costs next to nothing.
const defaultChargeCheckEvery = 30 * time.Second

// chargeChecker asks a service what a finished run really cost.
type chargeChecker func(ctx context.Context, endpoint, key, runID string) (harness.Charge, error)

// chargeReconciler settles runs whose cost was not known when they ended.
//
// A finished AgentRun run first shows its whole spending cap as "held" and
// only later shows the real, much smaller charge. Instead of making a ticket
// wait for that, the ledger keeps the cap booked (the safe direction to be
// wrong in) and this loop replaces it with the real figure as soon as
// AgentRun reports it. What is waiting is stored in the ledger, so it also
// survives a restart.
type chargeReconciler struct {
	ledger   pool.Ledger
	accounts func() []pool.Account
	check    chargeChecker
	every    time.Duration
	log      *log.Logger
	// onSettled, when set, is told each run's real cost once it is booked, so
	// the feed, the swarm and the scorecard can show it.
	onSettled func(p pool.ParkedCharge, usd float64)

	mu     sync.Mutex
	warned map[string]bool // runs already reported as unreachable, to keep the log short
}

func newChargeReconciler(ledger pool.Ledger, accounts func() []pool.Account, out io.Writer) *chargeReconciler {
	return &chargeReconciler{
		ledger: ledger, accounts: accounts, check: harness.CheckCharge,
		every: defaultChargeCheckEvery, log: log.New(out, "atrui: ", log.LstdFlags),
		warned: map[string]bool{},
	}
}

// run checks straight away and then on every tick, until ctx ends.
func (r *chargeReconciler) run(ctx context.Context) {
	r.settleAll(ctx)
	ticker := time.NewTicker(r.every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.settleAll(ctx)
		}
	}
}

// settleAll looks at every waiting run once and settles those AgentRun has
// settled. It returns how many it settled. A run it cannot reach stays booked
// at its cap and is tried again next time.
func (r *chargeReconciler) settleAll(ctx context.Context) int {
	waiting, err := r.ledger.Parked()
	if err != nil {
		r.log.Printf("could not list runs waiting for their cost: %v", err)
		return 0
	}
	r.pruneWarned(waiting)
	byID := map[string]pool.Account{}
	for _, a := range r.accounts() {
		byID[a.ID] = a
	}
	settled := 0
	for _, p := range waiting {
		if ctx.Err() != nil {
			break
		}
		if r.settleOne(ctx, p, byID) {
			settled++
		}
	}
	return settled
}

func (r *chargeReconciler) settleOne(ctx context.Context, p pool.ParkedCharge, accounts map[string]pool.Account) bool {
	account, ok := accounts[p.AccountID]
	if !ok {
		return false // the account left the roster; its cap simply stays booked
	}
	creds, err := credentialsFor(account, p.Tier)
	if err != nil {
		r.warnOnce(p, "cannot check the cost of run %s: %v", p.Ref, err)
		return false
	}
	charge, err := r.check(ctx, creds.Endpoint, creds.APIKey, p.Ref)
	if err != nil {
		r.warnOnce(p, "cannot check the cost of run %s yet: %v", p.Ref, err)
		return false
	}
	if !charge.Final {
		return false
	}
	if err := r.ledger.SettleParked(p.ID, charge.USD); err != nil {
		r.warnOnce(p, "could not book the cost of run %s: %v", p.Ref, err)
		return false
	}
	r.clearWarned(p.Ref)
	r.log.Printf("ticket %s: cost settled on account %s: $%.4f (the $%.4f cap was held until now)", p.TicketID, p.AccountID, charge.USD, p.CapUSD)
	if r.onSettled != nil {
		r.onSettled(p, charge.USD)
	}
	return true
}

func (r *chargeReconciler) pruneWarned(waiting []pool.ParkedCharge) {
	active := make(map[string]bool, len(waiting))
	for _, p := range waiting {
		active[p.Ref] = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for ref := range r.warned {
		if !active[ref] {
			delete(r.warned, ref)
		}
	}
}

func (r *chargeReconciler) clearWarned(ref string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.warned, ref)
}

func (r *chargeReconciler) warnOnce(p pool.ParkedCharge, format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.warned[p.Ref] {
		return
	}
	r.warned[p.Ref] = true
	r.log.Printf(format, args...)
}
