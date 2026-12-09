package blackboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

// Atrui's own board (swarm/TASKS.jsonl) is real work for real agents, so its
// structure is checked: no ticket may be impossible to start, and every ticket
// must say how its work is accepted.
func TestShippedBoardIsAWorkableDependencyGraph(t *testing.T) {
	board, err := Open("../../swarm/TASKS.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	tickets, _ := board.ListTickets()
	if len(tickets) != 15 {
		t.Fatalf("tickets = %d, want the 15 for Atrui v1.0", len(tickets))
	}

	position := map[string]int{}
	for i, tk := range tickets {
		if _, dup := position[tk.ID]; dup {
			t.Fatalf("ticket id %s appears twice", tk.ID)
		}
		position[tk.ID] = i
		switch {
		case tk.Status != StatusTodo || tk.Attempts != 0:
			t.Errorf("%s starts as %s with %d attempts, want a fresh todo", tk.ID, tk.Status, tk.Attempts)
		case strings.TrimSpace(tk.AcceptanceCmd) == "":
			t.Errorf("%s has no acceptance command, so nothing would check its work", tk.ID)
		case len(tk.FileScope) == 0:
			t.Errorf("%s has no file scope", tk.ID)
		case len(tk.Description) < 100:
			t.Errorf("%s has too short a description for an agent to work from", tk.ID)
		}
	}
	// Every dependency exists and comes earlier in the file, so there can be no cycle.
	for _, tk := range tickets {
		for _, dep := range tk.DependsOn {
			if at, ok := position[dep]; !ok || at >= position[tk.ID] {
				t.Errorf("%s depends on %s, which is missing or listed later", tk.ID, dep)
			}
		}
	}

	// Work can start straight away, in parallel, on tickets that do not collide.
	ready, err := board.RunnableTickets()
	if err != nil || len(ready) == 0 || ready[0].ID != "T-001" {
		t.Fatalf("runnable = %v, err %v; want the board to start with T-001", idsOf(ready), err)
	}
}

// The example tickets are what `atrui init` gives a brand-new project.
func TestExampleTicketsOpen(t *testing.T) {
	board, err := Open("../../swarm/TASKS.example.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	tickets, _ := board.ListTickets()
	if len(tickets) != 3 {
		t.Fatalf("example tickets = %d, want 3", len(tickets))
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

func TestMarkStatusKeepsTicketsAddedByHandMeanwhile(t *testing.T) {
	board, path := writeBoard(t, poolTicket)

	// A human (or the orchestrator) appends a ticket while the daemon is running.
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	file.WriteString(webTicket + "\n")
	file.Close()

	if err := board.MarkStatus("A", StatusDone, ""); err != nil {
		t.Fatal(err)
	}
	tickets, _ := board.ListTickets()
	if len(tickets) != 2 || tickets[1].ID != "C" || tickets[0].Status != StatusDone {
		t.Errorf("tickets = %+v; the hand-added ticket must survive", tickets)
	}
}

func TestBrokenFileIsReportedNotOverwritten(t *testing.T) {
	board, path := writeBoard(t, poolTicket)
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	file.WriteString("{half-typed\n")
	file.Close()
	before, _ := os.ReadFile(path)

	if err := board.MarkStatus("A", StatusDone, ""); err == nil {
		t.Fatal("expected an error while the file is invalid")
	}
	if _, err := board.NextRunnableTicket(); err == nil {
		t.Error("expected an error from NextRunnableTicket too")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("the file was changed despite the error:\n%s", after)
	}
}

func TestConcurrentUpdatesAreNotLost(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf(`{"id":"T%d","title":"t","role":"dev","file_scope":["d%d/"]}`, i, i))
	}
	board, _ := writeBoard(t, lines...)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := board.MarkStatus(fmt.Sprintf("T%d", i), StatusDone, "ok"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	tickets, _ := board.ListTickets()
	for _, tk := range tickets {
		if tk.Status != StatusDone {
			t.Errorf("ticket %s is %s; an update was lost", tk.ID, tk.Status)
		}
	}
}

func TestRequeueGivesTheAttemptBackOrResets(t *testing.T) {
	board, _ := writeBoard(t, poolTicket)
	board.MarkStatus("A", StatusInProgress, "")
	board.MarkStatus("A", StatusInProgress, "")

	if err := board.Requeue("A", "429, retrying elsewhere", false); err != nil {
		t.Fatal(err)
	}
	tickets, _ := board.ListTickets()
	if got := tickets[0]; got.Status != StatusTodo || got.Attempts != 1 || got.Note != "429, retrying elsewhere" {
		t.Errorf("after requeue = %+v, want todo with one attempt left", got)
	}

	board.Requeue("A", "human said retry", true)
	if tickets, _ = board.ListTickets(); tickets[0].Attempts != 0 {
		t.Errorf("attempts = %d, want 0 after a reset", tickets[0].Attempts)
	}
	if err := board.Requeue("nope", "", false); !errors.Is(err, ErrUnknownTicket) {
		t.Errorf("unknown ticket: err = %v", err)
	}
}

func TestParseStatusZ(t *testing.T) {
	out := " M pkg/a.go\x00?? pkg/new file.txt\x00R  pkg/new-name.go\x00pkg/old-name.go\x00"
	got := parseStatusZ(out)
	want := []string{"pkg/a.go", "pkg/new file.txt", "pkg/new-name.go", "pkg/old-name.go"}
	if !slices.Equal(got, want) {
		t.Errorf("parseStatusZ = %q, want %q", got, want)
	}
}

func TestOpenRejectsUnsafeFileScopeEntries(t *testing.T) {
	bad := []string{
		"../secret.go",
		"a/../b.go",
		".",
		"./a.go",
		"/etc/passwd",
		"-rf",
		"a//b.go",
		"a b.go",
		"$(id).go",
		"`id`.go",
		"a;rm -rf /",
		"a\nb.go",
		"a\rb.go",
		"a\\b.go",
		"a(b).go",
		"a#b.go",
		"a'b.go",
	}
	for _, entry := range bad {
		if ValidScopePath(entry) {
			t.Errorf("ValidScopePath(%q) = true, want false", entry)
		}
		line := fmt.Sprintf(`{"id":"A","title":"t","role":"dev","file_scope":[%q]}`, entry)
		path := filepath.Join(t.TempDir(), "TASKS.jsonl")
		if err := os.WriteFile(path, []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); !errors.Is(err, ErrInvalidFileScope) {
			t.Errorf("Open(%q) err = %v, want ErrInvalidFileScope", entry, err)
		}
	}

	good := []string{"README.md", "internal/pool/", "src/routes/@user/+page.svelte", ".env.example", "a-b_c.go"}
	for _, entry := range good {
		if !ValidScopePath(entry) {
			t.Errorf("ValidScopePath(%q) = false, want true", entry)
		}
	}
}
