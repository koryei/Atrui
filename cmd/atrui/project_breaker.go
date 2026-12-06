package main

import (
	"fmt"
	"sync"
)

// repeatsBeforeHold is how many environment failures in a row, with the same
// cause and no success between them, hold a project's workers.
const repeatsBeforeHold = 2

// projectHold stops a project's workers from starting new tasks once its
// computer has proved it cannot run the tests. Every further task would only
// fail the same way and cost money, whatever goal it belongs to.
type projectHold struct {
	mu     sync.Mutex
	last   string // cause of the latest environment failure; "" after a success
	count  int
	reason string // set while the workers are held
}

// failedHere records an environment failure (cause names the command and how
// it ended) and reports whether the project is now held.
func (h *projectHold) failedHere(cause string) (nowHeld bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.reason != "" {
		return false
	}
	if cause == h.last {
		h.count++
	} else {
		h.last, h.count = cause, 1
	}
	if h.count >= repeatsBeforeHold {
		h.reason = cause
		return true
	}
	return false
}

// worked records a merged task: whatever failed before, this computer can run
// the tests, so the count starts again.
func (h *projectHold) worked() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last, h.count = "", 0
}

// holding says why the workers are held, or "" when they are not.
func (h *projectHold) holding() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reason
}

// release lets the workers carry on, and reports whether they were held.
func (h *projectHold) release() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.reason != ""
	h.reason, h.last, h.count = "", "", 0
	return was
}

// environmentCause names an environment failure so that two can be compared.
func environmentCause(command string, exitCode int) string {
	return fmt.Sprintf("%s (exit code %d)", command, exitCode)
}

// humanPause stops a project's workers because a person asked them to stop.
//
// It is kept apart from projectHold, which is Atrui's own decision after the
// same environment failure twice. The two look the same to a worker — no new
// task starts — but they mean different things to a person, and the screen says
// which one happened so nobody wonders why the queue is quiet.
type humanPause struct {
	mu     sync.Mutex
	reason string // set while a person has paused the workers
}

// pause stops the workers and reports whether they were already stopped.
func (p *humanPause) pause(reason string) (already bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	already = p.reason != ""
	p.reason = reason
	return already
}

// resume lets the workers carry on, and reports whether they were paused.
func (p *humanPause) resume() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.reason != ""
	p.reason = ""
	return was
}

// paused says why the workers are paused, or "" when they are not.
func (p *humanPause) paused() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reason
}
