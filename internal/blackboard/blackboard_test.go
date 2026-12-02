package blackboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeBoard saves JSONL lines to a temp file and opens it.
func writeBoard(t *testing.T, lines ...string) (Board, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "TASKS.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	board, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return board, path
}

const (
	poolTicket    = `{"id":"A","title":"pool","role":"dev","file_scope":["internal/pool/"]}`
	poolTicket2   = `{"id":"B","title":"pool again","role":"dev","file_scope":["internal/pool/seat.go"]}`
	webTicket     = `{"id":"C","title":"web","role":"design","file_scope":["internal/web/"]}`
	dependentTick = `{"id":"D","title":"after A","role":"qa","file_scope":["docs/"],"depends_on":["A"]}`
)

func TestOpenShippedStarterTickets(t *testing.T) {
	board, err := Open("../../swarm/TASKS.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	tickets, _ := board.ListTickets()
	if len(tickets) != 5 {
		t.Fatalf("starter tickets = %d, want 5", len(tickets))
	}
	next, err := board.NextRunnableTicket()
	if err != nil || next.ID != "T-001" {
		t.Errorf("next = %+v, err %v; want T-001", next, err)
	}
}

func TestNextRunnableSkipsUnfinishedDependencies(t *testing.T) {
	board, _ := writeBoard(t, dependentTick, poolTicket)

	next, err := board.NextRunnableTicket()
	if err != nil || next.ID != "A" {
		t.Fatalf("next = %+v, err %v; want A (D must wait)", next, err)
	}
	board.MarkStatus("A", StatusDone, "")

	next, err = board.NextRunnableTicket()
	if err != nil || next.ID != "D" {
		t.Errorf("next = %+v, err %v; want D after A is done", next, err)
	}
}

func TestNextRunnableAvoidsScopeCollisions(t *testing.T) {
	board, _ := writeBoard(t, poolTicket, poolTicket2, webTicket)
	board.MarkStatus("A", StatusInProgress, "")

	next, err := board.NextRunnableTicket()
	if err != nil || next.ID != "C" {
		t.Fatalf("next = %+v, err %v; want C (B collides with A)", next, err)
	}
	board.MarkStatus("C", StatusInProgress, "")

	if _, err := board.NextRunnableTicket(); !errors.Is(err, ErrNoRunnableTicket) {
		t.Errorf("err = %v, want ErrNoRunnableTicket", err)
	}
}

func TestMarkStatusPersistsAndCountsAttempts(t *testing.T) {
	board, path := writeBoard(t, poolTicket)

	if err := board.MarkStatus("A", StatusInProgress, "started"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tickets, _ := reopened.ListTickets()
	if got := tickets[0]; got.Status != StatusInProgress || got.Attempts != 1 || got.Note != "started" {
		t.Errorf("after reopen = %+v", got)
	}
}

func TestMarkStatusRejectsBadInput(t *testing.T) {
	board, _ := writeBoard(t, poolTicket)

	if err := board.MarkStatus("nope", StatusDone, ""); !errors.Is(err, ErrUnknownTicket) {
		t.Errorf("unknown ticket: err = %v", err)
	}
	if err := board.MarkStatus("A", "weird", ""); !errors.Is(err, ErrInvalidStatus) {
		t.Errorf("bad status: err = %v", err)
	}
}

func TestOpenRejectsBrokenBoards(t *testing.T) {
	cases := map[string][]string{
		"bad json":        {poolTicket, `{not json`},
		"duplicate id":    {poolTicket, poolTicket},
		"unknown dep":     {`{"id":"A","title":"t","role":"dev","file_scope":["x/"],"depends_on":["ghost"]}`},
		"no file scope":   {`{"id":"A","title":"t","role":"dev"}`},
		"unknown field":   {`{"id":"A","title":"t","role":"dev","file_scope":["x/"],"colour":"red"}`},
		"unknown status":  {`{"id":"A","title":"t","role":"dev","file_scope":["x/"],"status":"maybe"}`},
		"missing title":   {`{"id":"A","role":"dev","file_scope":["x/"]}`},
		"missing ticket":  {`{"title":"t","role":"dev","file_scope":["x/"]}`},
		"role is missing": {`{"id":"A","title":"t","file_scope":["x/"]}`},
	}
	for name, lines := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "TASKS.jsonl")
			os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
			if _, err := Open(path); err == nil {
				t.Error("expected an error, got nil")
			}
		})
	}
}

func TestBadLineErrorNamesTheLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TASKS.jsonl")
	os.WriteFile(path, []byte(poolTicket+"\n\n{oops\n"), 0o644)

	_, err := Open(path)
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("err = %v, want it to mention line 3", err)
	}
}

func TestGitOperationsAreStubbed(t *testing.T) {
	board, _ := writeBoard(t, poolTicket)

	if _, err := board.CommitAndMerge(context.Background(), MergeRequest{TicketID: "A"}); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("CommitAndMerge err = %v", err)
	}
	if err := board.RevertCommit(context.Background(), "abc123"); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("RevertCommit err = %v", err)
	}
	if commits, err := board.RecentCommits(5); err != nil || len(commits) != 0 {
		t.Errorf("RecentCommits = %v, %v; want empty", commits, err)
	}
}
