package main

import (
	"context"
	"time"

	"github.com/koryei/atrui/internal/web"
)

// Status makes app a web.StatusProvider. This is the one place that translates
// the other packages' types into the dashboard's own view types, which keeps
// the web package independent of them.
func (a *app) Status(ctx context.Context) (web.Status, error) {
	tickets, err := a.board.ListTickets()
	if err != nil {
		return web.Status{}, err
	}
	commits, err := a.board.RecentCommits(10)
	if err != nil {
		return web.Status{}, err
	}

	status := web.Status{GeneratedAt: time.Now()}
	for _, s := range a.pool.ListSeats() {
		status.Seats = append(status.Seats, web.SeatView{
			ID: s.ID, Role: string(s.Role), Provider: string(s.Provider), State: string(s.State),
			CooldownUntil: s.CooldownUntil, CooldownReason: s.CooldownReason, UsageInWindow: s.UsageInWindow,
		})
	}
	for _, t := range tickets {
		status.Tickets = append(status.Tickets, web.TicketView{
			ID: t.ID, Title: t.Title, Role: t.Role, Status: string(t.Status), Attempts: t.Attempts,
		})
	}
	for _, e := range a.env.ListEnvs() {
		status.Worktrees = append(status.Worktrees, web.WorktreeView{
			TicketID: e.TicketID, Path: e.Path, Branch: e.Branch, FileScope: e.FileScope, CreatedAt: e.CreatedAt,
		})
	}
	for _, c := range commits {
		status.Commits = append(status.Commits, web.CommitView{SHA: c.SHA, Subject: c.Subject, TicketID: c.TicketID, At: c.At})
	}

	accounts := a.pool.ListAccounts()
	status.Accounts = accountViews(accounts)
	status.Budget = budgetView(accounts)
	status.Routing = routingViews(accounts)
	status.ActiveRoutes = activeRouteViews(a.pool.ActiveRoutes())
	return status, nil
}
