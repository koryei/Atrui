package blackboard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// store is the Board. TASKS.jsonl on disk is the single source of truth: every
// operation reads the file fresh and every change is written straight back.
//
// Nothing is cached on purpose. The file is meant to be shared: a human, or an
// orchestrator agent, can append tickets while the daemon runs, and those
// edits must never be overwritten by a stale in-memory copy. If the file is
// briefly invalid (someone is mid-edit), the operation fails with a clear error
// and the file is left exactly as it was.
type store struct {
	mu   sync.Mutex // one change to the file at a time
	path string

	repo       string     // main git checkout, or "" if the board cannot merge
	mainBranch string     // branch that finished work is merged into
	mergeMu    sync.Mutex // merges and reverts happen one at a time
}

// readTickets parses a TASKS.jsonl file. A blank line is ignored; a malformed
// line is reported with its line number.
func readTickets(path string) ([]Ticket, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open ticket file: %w", err)
	}
	defer file.Close()

	var tickets []Ticket
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024) // tickets can have long descriptions
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		var t Ticket
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&t); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, line, err)
		}
		tickets = append(tickets, t)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read ticket file: %w", err)
	}
	return validateTickets(tickets)
}

// validateTickets fills in defaults and rejects boards that can never work,
// such as duplicate IDs or a dependency on a ticket that does not exist.
func validateTickets(tickets []Ticket) ([]Ticket, error) {
	ids := make(map[string]bool, len(tickets))
	for i := range tickets {
		t := &tickets[i]
		if t.Status == "" {
			t.Status = StatusTodo
		}
		switch {
		case t.ID == "":
			return nil, fmt.Errorf("ticket #%d has no id", i+1)
		case ids[t.ID]:
			return nil, fmt.Errorf("duplicate ticket id %q", t.ID)
		case strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.Role) == "":
			return nil, fmt.Errorf("ticket %s needs a title and a role", t.ID)
		case len(t.FileScope) == 0:
			return nil, fmt.Errorf("ticket %s needs a file_scope", t.ID)
		case !validStatus(t.Status):
			return nil, fmt.Errorf("ticket %s: %w %q", t.ID, ErrInvalidStatus, t.Status)
		}
		for _, p := range t.FileScope {
			if !ValidScopePath(p) {
				return nil, fmt.Errorf("ticket %s: %w %q", t.ID, ErrInvalidFileScope, p)
			}
		}
		ids[t.ID] = true
	}
	for _, t := range tickets {
		for _, dep := range t.DependsOn {
			if !ids[dep] {
				return nil, fmt.Errorf("ticket %s depends on unknown ticket %q", t.ID, dep)
			}
		}
	}
	return tickets, nil
}

func validStatus(s Status) bool {
	switch s {
	case StatusTodo, StatusInProgress, StatusDone, StatusBlocked:
		return true
	}
	return false
}

func (s *store) NextRunnableTicket() (Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tickets, err := readTickets(s.path)
	if err != nil {
		return Ticket{}, err
	}
	if t, ok := firstRunnable(tickets); ok {
		return t, nil
	}
	return Ticket{}, ErrNoRunnableTicket
}

func (s *store) RunnableTickets() ([]Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tickets, err := readTickets(s.path)
	if err != nil {
		return nil, err
	}
	return runnable(tickets), nil
}

func (s *store) MarkStatus(id string, status Status, note string) error {
	if !validStatus(status) {
		return fmt.Errorf("%w %q", ErrInvalidStatus, status)
	}
	return s.update(id, func(t *Ticket) {
		t.Status = status
		t.Note = note
		if status == StatusInProgress {
			t.Attempts++
		}
	})
}

func (s *store) ListTickets() ([]Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return readTickets(s.path)
}

// update re-reads the file, applies one change to one ticket, and saves it
// back, all while holding the lock.
func (s *store) update(id string, change func(*Ticket)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tickets, err := readTickets(s.path)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(tickets, func(t Ticket) bool { return t.ID == id })
	if index < 0 {
		return fmt.Errorf("%w: %q", ErrUnknownTicket, id)
	}
	change(&tickets[index])
	return writeTickets(s.path, tickets)
}

// writeTickets saves the board by writing a temporary file and renaming it
// over the real one, so a crash can never leave a half-written TASKS.jsonl.
func writeTickets(path string, tickets []Ticket) error {
	var buf bytes.Buffer
	for _, t := range tickets {
		line, err := json.Marshal(t)
		if err != nil {
			return fmt.Errorf("encode ticket %s: %w", t.ID, err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".tasks-*.tmp")
	if err != nil {
		return fmt.Errorf("save ticket file: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename

	_, writeErr := tmp.Write(buf.Bytes())
	var syncErr error
	if writeErr == nil {
		syncErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("save ticket file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save ticket file: %w", err)
	}
	return nil
}

func cloneTicket(t Ticket) Ticket {
	t.FileScope = slices.Clone(t.FileScope)
	t.DependsOn = slices.Clone(t.DependsOn)
	return t
}

// Requeue puts a ticket back on the queue as todo.
func (s *store) Requeue(id, note string, resetAttempts bool) error {
	return s.update(id, func(t *Ticket) {
		t.Status = StatusTodo
		t.Note = note
		if resetAttempts {
			t.Attempts = 0
		} else if t.Attempts > 0 {
			t.Attempts-- // the attempt was not the ticket's fault; give it back
		}
	})
}
