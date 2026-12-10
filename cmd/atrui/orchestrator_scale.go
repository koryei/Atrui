package main

import (
	"context"
	"sync"
)

// workerCount keeps track of how many agents ("workers") are alive right now.
//
// Atrui does not start every worker on day one. It starts one, and the
// workers grow with the work: each time a worker picks up a ticket and more
// tickets are still waiting, extra workers are started (up to the ceiling set
// by --workers). When the queue goes quiet, the extra workers retire after a
// while, so a small job never keeps a crowd of idle agents around.
//
// The count is guarded by a lock because workers start and stop on their own.
type workerCount struct {
	mu    sync.Mutex
	alive int
	inUse map[int]bool
}

// tryStart reserves a place for one more worker, if the ceiling allows it.
func (c *workerCount) tryStart(ceiling int) bool {
	_, ok := c.tryStartSlot(ceiling)
	return ok
}

// tryStartSlot reserves the lowest available 1-based worker slot up to ceiling.
func (c *workerCount) tryStartSlot(ceiling int) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive >= ceiling {
		return 0, false
	}
	if c.inUse == nil {
		c.inUse = make(map[int]bool)
	}
	slot := 1
	for c.inUse[slot] {
		slot++
	}
	c.inUse[slot] = true
	c.alive++
	return slot, true
}

// retire gives a place back, but only when more than one worker is alive: the
// last worker always stays, so new tickets are still noticed.
func (c *workerCount) retire() bool {
	return c.retireSlot(0)
}

func (c *workerCount) retireSlot(slot int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive <= 1 {
		return false
	}
	if slot > 0 {
		delete(c.inUse, slot)
	}
	c.alive--
	return true
}

// leave gives a place back when a worker stops for any other reason.
func (c *workerCount) leave() {
	c.leaveSlot(0)
}

func (c *workerCount) leaveSlot(slot int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slot > 0 {
		delete(c.inUse, slot)
	}
	c.alive--
}

// count says how many workers are alive.
func (c *workerCount) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.alive
}

// startWorker starts one worker if the ceiling allows it. It reports whether a
// worker was started.
func (o *orchestrator) startWorker(ctx context.Context, wg *sync.WaitGroup) bool {
	slot, ok := o.scale.tryStartSlot(o.cfg.Workers)
	if !ok {
		return false
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		o.worker(ctx, wg, slot)
	}()
	return true
}

// growWithBacklog starts one extra worker for every ticket that is still
// waiting, up to the ceiling. A worker calls it right after it has taken a
// ticket, so the crowd grows the moment there is more to do than hands.
func (o *orchestrator) growWithBacklog(ctx context.Context, wg *sync.WaitGroup) {
	waiting, err := o.board.RunnableTickets()
	if err != nil {
		return
	}
	started := 0
	for range waiting {
		if !o.startWorker(ctx, wg) {
			break
		}
		started++
	}
	if started > 0 {
		o.logf("%d tickets are waiting: %d more agents started (%d working now, at most %d)",
			len(waiting), started, o.scale.count(), o.cfg.Workers)
	}
}
