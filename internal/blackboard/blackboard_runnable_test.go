package blackboard

import (
	"slices"
	"testing"
)

// idsOf is a short way to compare lists of tickets by their IDs.
func idsOf(tickets []Ticket) []string {
	ids := make([]string, 0, len(tickets))
	for _, t := range tickets {
		ids = append(ids, t.ID)
	}
	return ids
}

func TestRunnableTicketsListsEveryStartableTicketInOrder(t *testing.T) {
	// D waits for A, B collides with A once A runs, C is independent.
	board, _ := writeBoard(t, poolTicket, poolTicket2, webTicket, dependentTick)

	all, err := board.RunnableTickets()
	if err != nil {
		t.Fatal(err)
	}
	// Nothing is running yet, so only the dependency rule hides D.
	if got, want := idsOf(all), []string{"A", "B", "C"}; !slices.Equal(got, want) {
		t.Errorf("runnable = %v, want %v", got, want)
	}

	board.MarkStatus("A", StatusInProgress, "")
	all, _ = board.RunnableTickets()
	if got, want := idsOf(all), []string{"C"}; !slices.Equal(got, want) {
		t.Errorf("with A running, runnable = %v, want %v (B collides)", got, want)
	}
}

func TestRunnableTicketsStartsWithTheNextRunnableTicket(t *testing.T) {
	board, _ := writeBoard(t, poolTicket, webTicket)

	all, _ := board.RunnableTickets()
	next, _ := board.NextRunnableTicket()
	if len(all) == 0 || all[0].ID != next.ID {
		t.Errorf("first runnable = %v, next = %s; they must agree", idsOf(all), next.ID)
	}
}

func TestRunnableTicketsIsEmptyNotAnErrorWhenNothingCanStart(t *testing.T) {
	board, _ := writeBoard(t, poolTicket)
	board.MarkStatus("A", StatusInProgress, "")

	all, err := board.RunnableTickets()
	if err != nil || len(all) != 0 {
		t.Errorf("runnable = %v, err %v; want an empty list and no error", idsOf(all), err)
	}
}
