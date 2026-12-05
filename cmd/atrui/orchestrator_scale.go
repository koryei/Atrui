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
}

// tryStart reserves a place for one more worker, if the ceiling allows it.
func (c *workerCount) tryStart(ceiling int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive >= ceiling {
		return false
	}
	c.alive++
	return true
}

// retire gives a place back, but only when more than one worker is alive: the
// last worker always stays, so new tickets are still noticed.
func (c *workerCount) retire() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive <= 1 {
		return false
	}
	c.alive--
	return true
}

// leave gives a place back when a worker stops for any other reason.
func (c *workerCount) leave() {
	c.mu.Lock()
	defer c.mu.Unlock()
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
	if !o.scale.tryStart(o.cfg.Workers) {
		return false
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		o.worker(ctx, wg)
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
