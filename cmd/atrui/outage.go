package main

import (
	"sync"
	"time"
)

// When AgentRun cannot answer at all (HTTP 502, 503 or 504) even after the
// adapter's own short retries, the ticket is not at fault, so it is put back on
// the queue without losing an attempt, and the account is rested. The rest
// grows each time the same account fails again in a row, so a longer outage is
// not hammered every few seconds, and shrinks back to the start after one
// success.
const (
	// defaultOutageCooldown is the first rest, before it starts doubling.
	defaultOutageCooldown = 30 * time.Second
	// maxOutageCooldown is the longest an outage alone rests an account.
	maxOutageCooldown = 10 * time.Minute
)

// defaultKeyRefusedCooldown is how long an account rests after AgentRun
// refused its key. Most often the key is still the placeholder from
// .env.example; the account is tried again after an hour in case it was fixed.
const defaultKeyRefusedCooldown = time.Hour

// outageTracker counts, per account, how many outages in a row it has met.
// The zero value is ready to use.
type outageTracker struct {
	mu     sync.Mutex
	streak map[string]int
}

// another records one more outage for the account and returns how many in a
// row there have now been (1 for the first).
func (t *outageTracker) another(account string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.streak == nil {
		t.streak = map[string]int{}
	}
	t.streak[account]++
	return t.streak[account]
}

// recovered forgets the account's outages after it worked again.
func (t *outageTracker) recovered(account string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.streak, account)
}

// outageCooldown is how long to rest an account after its n-th outage in a
// row: the first rest, doubled each time, but at least what the provider
// advised and never more than the caps.
func (o *orchestrator) outageCooldown(n int, advised time.Duration) time.Duration {
	d := o.cfg.OutageCooldown << min(n-1, 10)
	d = max(d, advised)
	return min(d, maxOutageCooldown, o.cfg.MaxCooldown)
}
