package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/pool"
)

// runStatus prints a short summary of the seats and the ticket board.
func runStatus(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("status", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	a, err := newApp(*dir, false)
	if err != nil {
		return err
	}
	defer a.Close()
	tickets, err := a.board.ListTickets()
	if err != nil {
		return err
	}

	printSeatSummary(stdout, a.pool.ListSeats())
	printTicketSummary(stdout, tickets)
	printMoneySummary(stdout, time.Now())
	if sock, err := bus.DefaultSocketPath(); err == nil {
		printIPCSummary(stdout, sock)
	}
	return printNextTicket(stdout, a.board)
}

func printSeatSummary(w io.Writer, seats []pool.Seat) {
	byState := map[pool.State]int{}
	for _, s := range seats {
		byState[s.State]++
	}
	fmt.Fprintf(w, "Seats:   %d total | %d ready | %d busy | %d cooling down\n",
		len(seats), byState[pool.StateReady], byState[pool.StateBusy], byState[pool.StateCooldown])
}

func printTicketSummary(w io.Writer, tickets []blackboard.Ticket) {
	byStatus := map[blackboard.Status]int{}
	for _, t := range tickets {
		byStatus[t.Status]++
	}
	fmt.Fprintf(w, "Tickets: %d total | %d todo | %d in progress | %d done | %d blocked\n",
		len(tickets), byStatus[blackboard.StatusTodo], byStatus[blackboard.StatusInProgress],
		byStatus[blackboard.StatusDone], byStatus[blackboard.StatusBlocked])
}

func printNextTicket(w io.Writer, board blackboard.Board) error {
	next, err := board.NextRunnableTicket()
	if errors.Is(err, blackboard.ErrNoRunnableTicket) {
		fmt.Fprintln(w, "Next:    nothing can start right now")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Next:    %s - %s (%s)\n", next.ID, next.Title, next.Role)
	return nil
}
