package pool

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

// seatState is everything the registry remembers about one seat. Only the
// registry touches it, always while holding the registry lock.
type seatState struct {
	seat           Seat // static fields: ID, Role, Provider, Home
	busy           bool
	cooldownUntil  time.Time
	cooldownReason string
	uses           []time.Time // when the seat was handed out, oldest first
}

func (s *seatState) cooling(now time.Time) bool { return now.Before(s.cooldownUntil) }

func (s *seatState) available(now time.Time) bool { return !s.busy && !s.cooling(now) }

// recentUses counts hand-outs inside the rolling usage window.
func (s *seatState) recentUses(now time.Time) int {
	count := 0
	for _, t := range s.uses {
		if now.Sub(t) < UsageWindow {
			count++
		}
	}
	return count
}

// forgetOldUses drops hand-outs that fell out of the window so the list stays small.
func (s *seatState) forgetOldUses(now time.Time) {
	keep := s.uses[:0]
	for _, t := range s.uses {
		if now.Sub(t) < UsageWindow {
			keep = append(keep, t)
		}
	}
	s.uses = keep
}

// registry is the Pool implementation: all seat state lives in memory, behind
// one lock, which keeps seat hand-out fast. When a store is attached, every
// change is written to it first, so a restart picks up where this run stopped.
// The clock is injectable so tests can move time forward without sleeping.
// Which seat to hand out is decided in impl_scheduler.go.
type registry struct {
	mu    sync.Mutex
	now   func() time.Time
	order []string // seat IDs in roster order
	seats map[string]*seatState
	store *sqliteStore // nil for a purely in-memory pool
	// heldRunCostUSD is OpenOptions.HeldRunCostUSD, kept until the ledger is built.
	heldRunCostUSD float64

	// book is the API-account router and ledger; nil when seats.yaml lists no
	// accounts. ownedDB is the in-memory ledger database of a pool that has no
	// database file, closed together with the registry.
	book    *accountBook
	ownedDB *sql.DB
}

func newRegistry(roster []Seat, now func() time.Time) *registry {
	r := &registry{now: now, seats: make(map[string]*seatState, len(roster))}
	for _, seat := range roster {
		r.order = append(r.order, seat.ID)
		r.seats[seat.ID] = &seatState{seat: seat}
	}
	return r
}

// restore applies state read back from the database. Seats the database does
// not know about keep their fresh defaults.
func (r *registry) restore(saved map[string]persistedSeat) {
	for id, p := range saved {
		if s, ok := r.seats[id]; ok {
			s.busy = p.busy
			s.cooldownUntil = p.cooldownUntil
			s.cooldownReason = p.cooldownReason
			s.uses = p.uses
		}
	}
}

// The three mutations below are the only places a seat's state changes. They
// are called with the lock held. With a store attached, the database write
// comes first: if it fails, memory is left untouched and the error is returned.

func (r *registry) markAcquired(s *seatState, now time.Time) error {
	if r.store != nil {
		if err := r.store.recordAcquire(s.seat.ID, now); err != nil {
			return fmt.Errorf("save seat state: %w", err)
		}
	}
	s.forgetOldUses(now)
	s.busy = true
	s.uses = append(s.uses, now)
	return nil
}

func (r *registry) markCooldown(s *seatState, until time.Time, reason string) error {
	if r.store != nil {
		if err := r.store.recordCooldown(s.seat.ID, until, reason); err != nil {
			return fmt.Errorf("save seat state: %w", err)
		}
	}
	s.cooldownUntil = until
	s.cooldownReason = reason
	return nil
}

func (r *registry) markReleased(s *seatState) error {
	if r.store != nil {
		if err := r.store.recordRelease(s.seat.ID); err != nil {
			return fmt.Errorf("save seat state: %w", err)
		}
	}
	s.busy = false
	return nil
}

func (r *registry) MarkCooldown(seatID string, until time.Time, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.seats[seatID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownSeat, seatID)
	}
	if !until.After(r.now()) {
		return ErrInvalidCooldown
	}
	return r.markCooldown(s, until, reason)
}

func (r *registry) ReleaseSeat(seatID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.seats[seatID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownSeat, seatID)
	}
	return r.markReleased(s)
}

func (r *registry) ListSeats() []Seat {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()

	out := make([]Seat, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.snapshot(r.seats[id], now))
	}
	return out
}

// snapshot builds the public, read-only view of a seat.
func (r *registry) snapshot(s *seatState, now time.Time) Seat {
	view := s.seat
	view.UsageInWindow = s.recentUses(now)
	if n := len(s.uses); n > 0 {
		view.LastUsedAt = s.uses[n-1]
	}
	switch {
	case s.cooling(now):
		view.State = StateCooldown
		view.CooldownUntil = s.cooldownUntil
		view.CooldownReason = s.cooldownReason
	case s.busy:
		view.State = StateBusy
	default:
		view.State = StateReady
	}
	return view
}

// Close releases the database, if there is one. The pool must not be used afterwards.
func (r *registry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var err error
	if r.ownedDB != nil {
		err = r.ownedDB.Close()
	}
	if r.store != nil {
		err = errors.Join(err, r.store.Close())
	}
	return err
}
