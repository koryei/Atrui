package relay

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// clock is a stopwatch the tests can move forward by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestBook() (*pairBook, *clock) {
	c := &clock{t: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	return newPairBook(c.now), c
}

func TestACodeIsSixDigitsAndWorksOnce(t *testing.T) {
	book, _ := newTestBook()
	code, _, err := book.create("room-a", "invite-token", 0)
	if err != nil || !codePattern.MatchString(code) {
		t.Fatalf("code %q, err %v: want six digits", code, err)
	}
	room, token, err := book.redeem(code, "visitor")
	if err != nil || room != "room-a" || token != "invite-token" {
		t.Fatalf("got %q %q %v", room, token, err)
	}
	if _, _, err := book.redeem(code, "visitor"); !errors.Is(err, errBadCode) {
		t.Fatalf("a used code must not work again, got %v", err)
	}
}

func TestACodeRunsOutAfterTenMinutes(t *testing.T) {
	book, clk := newTestBook()
	code, expiresIn, _ := book.create("room-a", "t", 0)
	if expiresIn != PairingTTL {
		t.Fatalf("expires in %v, want %v", expiresIn, PairingTTL)
	}
	clk.advance(PairingTTL - time.Second)
	if _, _, err := book.redeem(code, "v"); err != nil {
		t.Fatalf("a code must still work just before it runs out: %v", err)
	}
	code, _, _ = book.create("room-a", "t", 0)
	clk.advance(PairingTTL)
	if _, _, err := book.redeem(code, "v"); !errors.Is(err, errBadCode) {
		t.Fatalf("an old code must not work, got %v", err)
	}
}

func TestACodeCanAskForLessTimeButNeverMore(t *testing.T) {
	book, _ := newTestBook()
	if _, got, _ := book.create("r", "t", time.Minute); got != time.Minute {
		t.Errorf("asked for 1m, got %v", got)
	}
	if _, got, _ := book.create("r", "t", 24*time.Hour); got != PairingTTL {
		t.Errorf("asked for 24h, got %v, want the %v cap", got, PairingTTL)
	}
}

func TestOneVisitorGuessingWrongIsSlowedDown(t *testing.T) {
	book, clk := newTestBook()
	code, _, _ := book.create("room-a", "t", 0)
	for range wrongPerVisitor {
		if _, _, err := book.redeem("000000", "guesser"); !errors.Is(err, errBadCode) {
			t.Fatalf("got %v", err)
		}
	}
	// Even the right code is refused while the visitor is being slowed down.
	if _, _, err := book.redeem(code, "guesser"); !errors.Is(err, errTooManyTry) {
		t.Fatalf("got %v, want a slow-down", err)
	}
	// Someone else is not affected.
	if _, _, err := book.redeem(code, "honest"); err != nil {
		t.Fatalf("an honest visitor was blocked: %v", err)
	}
	clk.advance(wrongPerVisitorFor + time.Second)
	if _, _, err := book.redeem("111111", "guesser"); !errors.Is(err, errBadCode) {
		t.Fatalf("after the wait the visitor may try again, got %v", err)
	}
}

func TestGuessingFromManyAddressesSlowsEveryoneDown(t *testing.T) {
	book, clk := newTestBook()
	for i := range wrongInTotal {
		book.redeem("000000", "visitor-"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	code, _, _ := book.create("room-a", "t", 0)
	if _, _, err := book.redeem(code, "someone-new"); !errors.Is(err, errTooManyTry) {
		t.Fatalf("got %v, want the whole relay to slow down", err)
	}
	clk.advance(wrongInTotalFor + time.Second)
	if _, _, err := book.redeem(code, "someone-new"); err != nil {
		t.Fatalf("the relay should recover after a minute: %v", err)
	}
}

func TestARoomCannotFillTheRelayWithCodes(t *testing.T) {
	book, _ := newTestBook()
	for range maxCodesPerRoom {
		if _, _, err := book.create("room-a", "t", 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := book.create("room-a", "t", 0); !errors.Is(err, errTooManyNew) {
		t.Fatalf("got %v, want a limit", err)
	}
	if _, _, err := book.create("room-b", "t", 0); err != nil {
		t.Fatalf("another room should still get codes: %v", err)
	}
}

func TestCodesKeepTheirLeadingZeros(t *testing.T) {
	for range 200 {
		code, err := newCode()
		if err != nil || len(code) != 6 || strings.Trim(code, "0123456789") != "" {
			t.Fatalf("bad code %q (%v)", code, err)
		}
	}
}
