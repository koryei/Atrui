package pool

import (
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

// registry is the in-memory Pool. The clock is injectable so tests can move
// time forward without sleeping.
type registry struct {
	mu    sync.Mutex
	now   func() time.Time
	order []string // seat IDs in roster order
	seats map[string]*seatState
}

func newRegistry(roster []Seat, now func() time.Time) *registry {
	r := &registry{now: now, seats: make(map[string]*seatState, len(roster))}
	for _, seat := range roster {
		r.order = append(r.order, seat.ID)
		r.seats[seat.ID] = &seatState{seat: seat}
	}
	return r
}

func (r *registry) AcquireSeat(role Role) (Seat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()

	chosen := r.leastUsedFree(role, now)
	if chosen == nil && role != RoleReserve {
		chosen = r.leastUsedFree(RoleReserve, now) // hot-swap to a spare
	}
	if chosen == nil {
		return Seat{}, fmt.Errorf("%w for role %q", ErrNoSeatAvailable, role)
	}

	chosen.forgetOldUses(now)
	chosen.busy = true
	chosen.uses = append(chosen.uses, now)
	return r.snapshot(chosen, now), nil
}

// leastUsedFree picks the free seat of a role that worked least recently-hard,
// so load spreads evenly. Ties go to the earlier seat in the roster.
func (r *registry) leastUsedFree(role Role, now time.Time) *seatState {
	var best *seatState
	for _, id := range r.order {
		s := r.seats[id]
		if s.seat.Role != role || !s.available(now) {
			continue
		}
		if best == nil || s.recentUses(now) < best.recentUses(now) {
			best = s
		}
	}
	return best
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
	s.cooldownUntil = until
	s.cooldownReason = reason
	return nil
}

func (r *registry) ReleaseSeat(seatID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.seats[seatID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownSeat, seatID)
	}
	s.busy = false
	return nil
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
