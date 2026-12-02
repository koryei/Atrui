package pool

import (
	"fmt"
	"time"
)

// This file decides which seat gets the next job. The rules are:
//  1. Prefer a free seat of the role that was asked for, choosing the one that
//     has worked least in the last five hours so load spreads evenly.
//  2. If every seat of that role is busy or resting, promote a free reserve
//     seat instead (the "hot swap").
//  3. If there is nothing at all, report ErrNoSeatAvailable.
//
// Everything here happens in memory under one lock, so promotion is
// effectively instant (microseconds), even when the database write is added.

func (r *registry) AcquireSeat(role Role) (Seat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.acquireLocked(role, r.now())
}

// acquireLocked is AcquireSeat for callers that already hold the lock.
func (r *registry) acquireLocked(role Role, now time.Time) (Seat, error) {
	chosen := r.leastUsedFree(role, now)
	if chosen == nil && role != RoleReserve {
		chosen = r.leastUsedFree(RoleReserve, now)
	}
	if chosen == nil {
		return Seat{}, fmt.Errorf("%w for role %q", ErrNoSeatAvailable, role)
	}
	if err := r.markAcquired(chosen, now); err != nil {
		return Seat{}, err
	}
	return r.snapshot(chosen, now), nil
}

// leastUsedFree picks the free seat of a role that has worked least in the
// usage window. Ties go to the earlier seat in the roster.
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

// HotSwap handles a seat that just hit its rate limit. In one step it parks the
// failing seat until `until`, frees it, and hands back a replacement for
// `role` (a spare if the role has none left).
//
// The failing seat is parked even when no replacement exists: the caller then
// gets ErrNoSeatAvailable and can put the ticket back on the queue.
func (r *registry) HotSwap(failedSeatID string, role Role, until time.Time, reason string) (Seat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()

	failed, ok := r.seats[failedSeatID]
	if !ok {
		return Seat{}, fmt.Errorf("%w: %q", ErrUnknownSeat, failedSeatID)
	}
	if !until.After(now) {
		return Seat{}, ErrInvalidCooldown
	}
	if err := r.markCooldown(failed, until, reason); err != nil {
		return Seat{}, err
	}
	if err := r.markReleased(failed); err != nil {
		return Seat{}, err
	}
	return r.acquireLocked(role, now)
}
