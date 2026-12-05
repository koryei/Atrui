package relay

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// A six-digit code has only a million possibilities, so on its own it is easy
// to guess. It is made safe by three limits, which all live here:
//
//   - it works once, and only for ten minutes;
//   - one visitor may get a few codes wrong, then must wait;
//   - the relay as a whole slows down when many wrong codes arrive at once, so
//     guessing from many addresses does not help either.
const (
	maxCodesPerRoom    = 20
	maxCodesInTotal    = 1000
	wrongPerVisitor    = 5
	wrongPerVisitorFor = 10 * time.Minute
	wrongInTotal       = 30
	wrongInTotalFor    = time.Minute
)

var (
	errBadCode    = errors.New("that code did not work")
	errTooManyTry = errors.New("too many wrong codes, try again in a little while")
	errTooManyNew = errors.New("too many codes are open right now")
)

type pairEntry struct {
	room, token string
	expires     time.Time
}

// pairBook remembers the codes that are open right now.
type pairBook struct {
	now func() time.Time

	mu       sync.Mutex
	codes    map[string]pairEntry
	byVisit  map[string][]time.Time // wrong tries by each visitor
	everyone []time.Time            // wrong tries by all visitors
}

func newPairBook(now func() time.Time) *pairBook {
	return &pairBook{now: now, codes: map[string]pairEntry{}, byVisit: map[string][]time.Time{}}
}

// create opens a code for a room's invite token. ttl is capped at PairingTTL.
func (b *pairBook) create(room, token string, ttl time.Duration) (code string, expiresIn time.Duration, err error) {
	if ttl <= 0 || ttl > PairingTTL {
		ttl = PairingTTL
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.forgetExpiredLocked()

	if len(b.codes) >= maxCodesInTotal || b.countLocked(room) >= maxCodesPerRoom {
		return "", 0, errTooManyNew
	}
	for range 50 { // a clash is rare, but never hand out a code that is already open
		code, err = newCode()
		if err != nil {
			return "", 0, err
		}
		if _, taken := b.codes[code]; !taken {
			b.codes[code] = pairEntry{room: room, token: token, expires: b.now().Add(ttl)}
			return code, ttl, nil
		}
	}
	return "", 0, errTooManyNew
}

// redeem uses a code up. visitor says who is asking (for the guessing limits).
func (b *pairBook) redeem(code, visitor string) (room, token string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.forgetExpiredLocked()

	if len(recent(b.byVisit[visitor], now, wrongPerVisitorFor)) >= wrongPerVisitor ||
		len(recent(b.everyone, now, wrongInTotalFor)) >= wrongInTotal {
		return "", "", errTooManyTry
	}
	entry, ok := b.codes[code]
	if !ok {
		b.byVisit[visitor] = append(recent(b.byVisit[visitor], now, wrongPerVisitorFor), now)
		b.everyone = append(recent(b.everyone, now, wrongInTotalFor), now)
		return "", "", errBadCode
	}
	delete(b.codes, code) // one use only
	return entry.room, entry.token, nil
}

func (b *pairBook) forgetExpiredLocked() {
	now := b.now()
	for code, e := range b.codes {
		if !now.Before(e.expires) {
			delete(b.codes, code)
		}
	}
	for visitor, tries := range b.byVisit {
		if kept := recent(tries, now, wrongPerVisitorFor); len(kept) == 0 {
			delete(b.byVisit, visitor)
		} else {
			b.byVisit[visitor] = kept
		}
	}
}

func (b *pairBook) countLocked(room string) int {
	n := 0
	for _, e := range b.codes {
		if e.room == room {
			n++
		}
	}
	return n
}

// recent keeps the times that fall inside the window.
func recent(times []time.Time, now time.Time, window time.Duration) []time.Time {
	kept := times[:0:0]
	for _, t := range times {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	return kept
}

// newCode picks six digits at random, with leading zeros allowed.
func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
