package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGateNeverLetsMoreThanItsPlacesRunAtOnce(t *testing.T) {
	gate, err := newTestGate(4)
	must(t, err)

	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ { // 24 workers all wanting to run tests
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := gate.Acquire(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			now := running.Add(1)
			for {
				seen := peak.Load()
				if now <= seen || peak.CompareAndSwap(seen, now) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			running.Add(-1)
		}()
	}
	wg.Wait()

	if got := peak.Load(); got != 4 {
		t.Errorf("at most %d tests ran at once, want exactly 4 (the limit, and it should be reached)", got)
	}
}

func TestGatePlacesAreReusedAfterRelease(t *testing.T) {
	gate, _ := newTestGate(1)
	for i := 0; i < 3; i++ {
		release, err := gate.Acquire(context.Background())
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		release()
	}
}

func TestGateWaitEndsWhenTheContextEndsAndTakesNoPlace(t *testing.T) {
	gate, _ := newTestGate(1)
	release, _ := gate.Acquire(context.Background()) // the only place is taken

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := gate.Acquire(ctx); err == nil {
		t.Fatal("a waiting acquire should fail once its context ends")
	}
	release()
	// The cancelled wait must not have swallowed the place.
	again, err := gate.Acquire(context.Background())
	if err != nil {
		t.Fatalf("the place should be free again: %v", err)
	}
	again()
}

func TestNilGateHasNoLimitAndTheGateRefusesZeroPlaces(t *testing.T) {
	var none *testGate
	release, err := none.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := newTestGate(0); err == nil {
		t.Error("a gate with no places would block every test forever; it should be refused")
	}
}
