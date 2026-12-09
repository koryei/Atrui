package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/pool"
)

// runStatus prints a short summary of the seats, connected API accounts,
// goals, and the ticket board.
func runStatus(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("status", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	_, _, _ = loadDotEnv(*dir)
	p, board, closePool, err := openStatusTargets(*dir)
	if err != nil {
		return err
	}
	defer closePool()

	var tickets []blackboard.Ticket
	if board != nil {
		tickets, err = board.ListTickets()
		if err != nil {
			return err
		}
	}

	seats := p.ListSeats()
	accounts := p.ListAccounts()
	if len(seats) > 0 || len(accounts) == 0 {
		printSeatSummary(stdout, seats)
	}
	if len(accounts) > 0 {
		printAccountSummary(stdout, accounts, time.Now())
	}
	printTicketSummary(stdout, tickets)
	if goals, err := newGoalLog(*dir).list(); err == nil {
		printGoalSummary(stdout, goals, tickets)
	}
	printMoneySummary(stdout, time.Now())
	if sock, err := bus.DefaultSocketPath(); err == nil {
		printIPCSummary(stdout, sock)
	}
	if board == nil {
		fmt.Fprintln(stdout, "Next:    nothing can start right now")
		return nil
	}
	return printNextTicket(stdout, board)
}

// openStatusTargets opens both the pool and ticket board when initialized, and
// falls back to opening just the pool when `atrui connect` ran without `init`.
func openStatusTargets(dir string) (pool.Pool, blackboard.Board, func() error, error) {
	a, err := newApp(dir, false)
	if err == nil {
		return a.pool, a.board, a.Close, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil, err
	}
	roster := filepath.Join(dir, swarmDirName, "seats.yaml")
	if _, statErr := os.Stat(roster); statErr != nil {
		return nil, nil, nil, err
	}
	p, poolErr := pool.Open(roster, pool.OpenOptions{
		DBPath:         filepath.Join(dir, stateDirName, "pool.db"),
		HeldRunCostUSD: heldRunCostUSD,
	})
	if poolErr != nil {
		return nil, nil, nil, withInitHint(poolErr)
	}
	return p, nil, p.Close, nil
}

func printSeatSummary(w io.Writer, seats []pool.Seat) {
	byState := map[pool.State]int{}
	for _, s := range seats {
		byState[s.State]++
	}
	fmt.Fprintf(w, "Seats:   %d total | %d ready | %d busy | %d cooling down\n",
		len(seats), byState[pool.StateReady], byState[pool.StateBusy], byState[pool.StateCooldown])
}

func printAccountSummary(w io.Writer, accounts []pool.Account, now time.Time) {
	byState := map[pool.State]int{}
	for _, a := range accounts {
		byState[a.State]++
	}
	fmt.Fprintf(w, "Accounts: %d total | %d ready | %d busy | %d cooling down | %d budget paused\n",
		len(accounts), byState[pool.StateReady], byState[pool.StateBusy],
		byState[pool.StateCooldown], byState[pool.StateBudgetPaused])
	for _, a := range accounts {
		line := fmt.Sprintf("         %s  %s  $%.2f paid", a.ID, a.State, paidToday(a))
		if a.HeldTodayUSD > 0 {
			line += fmt.Sprintf(", $%.2f held", a.HeldTodayUSD)
		}
		if a.DailyBudgetUSD > 0 {
			line += fmt.Sprintf(" / $%.2f day", a.DailyBudgetUSD)
		}
		if a.State == pool.StateCooldown {
			var parts []string
			if !a.CooldownUntil.IsZero() {
				rem := a.CooldownUntil.Sub(now).Round(time.Second)
				if rem < 0 {
					rem = 0
				}
				parts = append(parts, rem.String())
			}
			if a.CooldownReason != "" {
				parts = append(parts, a.CooldownReason)
			}
			if len(parts) > 0 {
				line += " (cooldown " + strings.Join(parts, ": ") + ")"
			}
		}
		fmt.Fprintln(w, line)
	}
}

func printGoalSummary(w io.Writer, goals []goalRecord, tickets []blackboard.Ticket) {
	if len(goals) == 0 {
		return
	}
	threads := buildThreads("", goals, tickets, nil)
	var open []int
	for i, t := range threads {
		if t.ID != boardThreadID && t.State != threadDone {
			open = append(open, i)
		}
	}
	fmt.Fprintf(w, "Goals:   %d open | %d total\n", len(open), len(goals))
	for _, idx := range open {
		t := threads[idx]
		detail := t.Progress
		if detail == "" {
			detail = t.NeedsYou
		}
		if detail != "" {
			fmt.Fprintf(w, "         %s  %s  %s (%s)\n", t.ID, t.State, t.Title, detail)
		} else {
			fmt.Fprintf(w, "         %s  %s  %s\n", t.ID, t.State, t.Title)
		}
	}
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
