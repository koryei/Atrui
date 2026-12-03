package blackboard

import (
	"fmt"
	"strings"
)

// AddTicket appends one ticket to the board. The whole board is validated with
// the new ticket in it, so a duplicate id or a dependency on a ticket that does
// not exist is refused and the file is left exactly as it was.
func (s *store) AddTicket(t Ticket) error {
	t = cloneTicket(t)
	t.ID = strings.TrimSpace(t.ID)
	t.Status = StatusTodo
	t.Attempts = 0

	s.mu.Lock()
	defer s.mu.Unlock()

	tickets, err := readTickets(s.path)
	if err != nil {
		return err
	}
	updated, err := validateTickets(append(tickets, t))
	if err != nil {
		return fmt.Errorf("add ticket: %w", err)
	}
	return writeTickets(s.path, updated)
}
