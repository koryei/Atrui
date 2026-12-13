package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/sandbox"
)

// callLog records the order in which the run touched the workspace and the
// board, which is the whole point of these tests.
type callLog struct{ calls []string }

type recordingEnv struct {
	sandbox.Environment
	log *callLog
}

func (e recordingEnv) DestroyEnv(_ context.Context, id string) error {
	e.log.calls = append(e.log.calls, "destroy "+id)
	return nil
}

type recordingBoard struct {
	blackboard.Board
	log *callLog
}

func (b recordingBoard) Requeue(id, _ string, _ bool) error {
	b.log.calls = append(b.log.calls, "requeue "+id)
	return nil
}

func newReleaseRun(log *callLog) *ticketRun {
	o := &orchestrator{env: recordingEnv{log: log}, board: recordingBoard{log: log}}
	o.cfg.Logf = func(string, ...any) {}
	return &ticketRun{
		o:       o,
		ticket:  blackboard.Ticket{ID: "T-1"},
		env:     &sandbox.Env{ID: "env-1"},
		cleanup: context.Background(),
	}
}

// A ticket that goes back on the queue must already have given up its
// workspace. Otherwise another worker can claim it a moment later and be told
// "environment already exists", which used up all three tries of tickets that
// were never actually attempted.
func TestARequeuedTicketReleasesItsWorkspaceBeforeItCanBeClaimedAgain(t *testing.T) {
	log := &callLog{}
	run := newReleaseRun(log)

	run.requeue("rate limited")

	want := []string{"destroy env-1", "requeue T-1"}
	if !reflect.DeepEqual(log.calls, want) {
		t.Fatalf("calls = %v, want %v (workspace freed first, then the ticket queued)", log.calls, want)
	}
}

// finish runs after requeue, so releasing twice must not remove the workspace
// a second time.
func TestReleasingTwiceRemovesTheWorkspaceOnlyOnce(t *testing.T) {
	log := &callLog{}
	run := newReleaseRun(log)

	run.release()
	run.release()

	if want := []string{"destroy env-1"}; !reflect.DeepEqual(log.calls, want) {
		t.Fatalf("calls = %v, want %v", log.calls, want)
	}
	if run.env != nil {
		t.Error("the run still points at a workspace it has removed")
	}
}
