package main

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/koryei/atrui/internal/pool"
)

// runSeats prints one line per seat: who it is, what it is doing, and when a
// resting seat comes back. `atrui seats login <seat-id>` signs a seat in instead.
func runSeats(args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "login" {
		return runSeatsLogin(args[1:], stdout, stderr)
	}
	flags, dir := newFlagSet("seats", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	a, err := newApp(*dir, false)
	if err != nil {
		return err
	}
	defer a.Close()

	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SEAT\tROLE\tPROVIDER\tSTATE\tCOOLDOWN\tUSED (5H)\tHOME")
	for _, seat := range a.pool.ListSeats() {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			seat.ID, seat.Role, seat.Provider, seat.State, cooldownText(seat), seat.UsageInWindow, seat.Home)
	}
	return table.Flush()
}

// cooldownText shows how long a resting seat has left, or a dash if it is not resting.
func cooldownText(seat pool.Seat) string {
	if seat.State != pool.StateCooldown {
		return "-"
	}
	return time.Until(seat.CooldownUntil).Round(time.Second).String() + " left"
}
