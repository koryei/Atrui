package main

import (
	"context"
	"fmt"
)

// defaultMaxConcurrentTests is how many acceptance and check commands (for
// example `go test -race ./...`) may run at the same moment. A race-enabled Go
// test run can use several gigabytes, so with two dozen workers on one 16 GB
// machine the tests must queue instead of all starting together.
const defaultMaxConcurrentTests = 4

// testGate is a counting semaphore: a fixed number of places that test
// commands must hold while they run. It satisfies both harness.Gate and
// blackboard.Gate, which is how one limit covers every kind of test run.
type testGate struct {
	places chan struct{}
}

func newTestGate(places int) (*testGate, error) {
	if places < 1 {
		return nil, fmt.Errorf("at least 1 test must be allowed to run at a time, got %d", places)
	}
	return &testGate{places: make(chan struct{}, places)}, nil
}

// Acquire waits for a free place and returns the function that gives it back.
// A nil gate has no limit. If ctx ends while waiting, no place is taken.
func (g *testGate) Acquire(ctx context.Context) (func(), error) {
	if g == nil {
		return func() {}, nil
	}
	select {
	case g.places <- struct{}{}:
		return func() { <-g.places }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
