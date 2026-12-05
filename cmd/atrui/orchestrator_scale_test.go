package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
)

func TestWorkerCountNeverPassesTheCeilingAndKeepsTheLastWorker(t *testing.T) {
	var c workerCount
	for i := 0; i < 3; i++ {
		if !c.tryStart(3) {
			t.Fatalf("worker %d was refused below the ceiling", i+1)
		}
	}
	if c.tryStart(3) {
		t.Error("a fourth worker started past a ceiling of 3")
	}
	if !c.retire() || !c.retire() {
		t.Error("two surplus workers could not retire")
	}
	if c.retire() {
		t.Error("the last worker retired; nobody would notice new tickets")
	}
	if c.count() != 1 {
		t.Errorf("%d workers alive, want 1", c.count())
	}
}

// fileTicket is a ticket whose agent must create its own file.
func fileTicket(id, file string) blackboard.Ticket {
	t := devTicket(id, file)
	t.AcceptanceCmd = "test -f " + file
	return t
}

// Three tickets are waiting and the ceiling is three. Each "agent" refuses to
// finish until all three run at once, so this only passes when the first
// worker has started the other two on its own.
func TestWorkersGrowWithTheBacklog(t *testing.T) {
	files := map[string]string{"T-1": "one.txt", "T-2": "two.txt", "T-3": "three.txt"}
	f := newSwarm(t, fileTicket("T-1", "one.txt"), fileTicket("T-2", "two.txt"), fileTicket("T-3", "three.txt"))
	f.o.cfg.Workers = 3

	var running, peak atomic.Int32
	var once sync.Once
	allRunning := make(chan struct{})
	f.agent.act = func(_ int, req harness.Request) (harness.Result, error) {
		now := running.Add(1)
		defer running.Add(-1)
		for {
			old := peak.Load()
			if now <= old || peak.CompareAndSwap(old, now) {
				break
			}
		}
		if now == 3 {
			once.Do(func() { close(allRunning) })
		}
		select {
		case <-allRunning:
		case <-time.After(5 * time.Second):
		}
		err := os.WriteFile(filepath.Join(req.WorkDir, files[req.TicketID]), []byte("x\n"), 0o644)
		return harness.Result{Success: err == nil, Summary: "finished"}, err
	}

	f.run()

	if peak.Load() != 3 {
		t.Errorf("at most %d agents ran at once, want 3", peak.Load())
	}
	for id := range files {
		if got := f.ticket(id).Status; got != blackboard.StatusDone {
			t.Errorf("%s is %q, want done", id, got)
		}
	}
}

// With one ticket on the board the crowd must stay small: workers are added for
// waiting tickets, not for the ceiling.
func TestASingleTicketDoesNotStartTheWholeCrowd(t *testing.T) {
	f := newSwarm(t, fileTicket("T-1", "one.txt"))
	f.o.cfg.Workers = 5

	var peakAlive atomic.Int32
	f.agent.act = func(_ int, req harness.Request) (harness.Result, error) {
		peakAlive.Store(int32(f.o.scale.count()))
		err := os.WriteFile(filepath.Join(req.WorkDir, "one.txt"), []byte("x\n"), 0o644)
		return harness.Result{Success: err == nil, Summary: "finished"}, err
	}

	f.run()

	if peakAlive.Load() != 1 {
		t.Errorf("%d agents were alive for one ticket, want 1", peakAlive.Load())
	}
}

// After the work is done the extra workers go home; one stays.
func TestExtraWorkersRetireWhenTheQueueIsQuiet(t *testing.T) {
	f := newSwarm(t, fileTicket("T-1", "one.txt"), fileTicket("T-2", "two.txt"), fileTicket("T-3", "three.txt"))
	f.o.cfg.Workers = 3
	f.o.cfg.Drain = false
	f.o.cfg.IdleRetire = 20 * time.Millisecond
	files := map[string]string{"T-1": "one.txt", "T-2": "two.txt", "T-3": "three.txt"}
	f.agent.act = func(_ int, req harness.Request) (harness.Result, error) {
		time.Sleep(100 * time.Millisecond) // long enough for all three to be running
		err := os.WriteFile(filepath.Join(req.WorkDir, files[req.TicketID]), []byte("x\n"), 0o644)
		return harness.Result{Success: err == nil, Summary: "finished"}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.o.Run(ctx) }()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		allDone := true
		for id := range files {
			if f.ticket(id).Status != blackboard.StatusDone {
				allDone = false
			}
		}
		if allDone && f.o.scale.count() == 1 {
			cancel()
			must(t, <-done)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	t.Fatalf("after the work finished %d agents were still alive, want 1", f.o.scale.count())
}
