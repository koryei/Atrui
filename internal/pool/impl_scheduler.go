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
