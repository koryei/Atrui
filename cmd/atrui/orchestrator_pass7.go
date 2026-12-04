package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/pool"
)

// pass7 holds the Pass 7 settings of the work loop. Every field is off at its
// zero value, which keeps the Pass 6 behaviour: merge straight into main,
// cheap tier first, no event log, no shared prompt prefix.
type pass7 struct {
	// Project names the project. When set, money is booked as
	// "<project>/<ticket>" so the project's own daily budget applies, and
	// every event is tagged with it.
	Project string
	// Bus receives an event for every run, merge and failure. Nil: no events.
	Bus bus.Bus
	// SocketPath is handed to agents (ATRUI_SOCK) so their "atrui" commands
	// reach this daemon.
	SocketPath string

	// Stage is the integration branch finished tickets land on, for example
	// "stage". Empty: tickets land on main, as before.
	Stage string
	// Remote is where stage is pushed after every green merge ("origin").
	// Empty: stage is not pushed.
	Remote string
	// PromoteEvery promotes stage to main after this many green merges.
	// Zero: never.
	PromoteEvery int
	// PromoteMode is "pr" (open a pull request with gh; the default) or
	// "merge" (open it and merge it with gh). Nothing is ever pushed to main
	// directly.
	PromoteMode string

	// WorkerTier and WorkerModel send routine tickets to one tier and model
	// family (tier 2, "sol"). EscalateModel ("astra") is used for complex
	// tickets in moonshot mode, or while spending is behind DailyTargetUSD.
	WorkerTier     pool.Tier
	WorkerModel    string
	EscalateModel  string
	Moonshot       bool
	DailyTargetUSD float64
	// WorkerCompletionTokens caps each answer of a worker (2048 in Pass 7).
	WorkerCompletionTokens int

	// PreviewCmd and PreviewURL show a finished goal's work somewhere a person
	// can try it (see orchestrator_goal.go). Both empty: no preview.
	PreviewCmd string
	PreviewURL string

	// Groundbox is the hook for sending QA tickets to Groundbox sandboxes.
	// Groundbox (ticket T-010) is not built, so this is read but not acted
	// on: QA tickets run like any other ticket. When it exists, routeFor is
	// where QA tickets get their own destination.
	Groundbox bool

	// SystemPrefix is the frozen prompt prefix for gateway runs (see
	// prefix.go). Empty: the gateway's own short instructions.
	SystemPrefix string

	// Run executes git and gh. Nil means the real programs; tests swap it.
	Run cmdRunner
}

// cmdRunner runs a program in a folder and returns what it printed.
type cmdRunner func(ctx context.Context, dir, name string, args ...string) (string, error)

// execRunner is the real cmdRunner. Git is told never to ask for a password.
func execRunner(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s failed: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(tailOf(string(out), 400)))
	}
	return string(out), nil
}

func (o *orchestrator) run(ctx context.Context, name string, args ...string) (string, error) {
	if o.cfg.Run != nil {
		return o.cfg.Run(ctx, o.repo, name, args...)
	}
	return execRunner(ctx, o.repo, name, args...)
}

// publish adds an event to the log, tagged with the project. A failure to log
// never stops a ticket; it is only reported.
func (o *orchestrator) publish(evType, ticketID, message string, data map[string]any) {
	if o.cfg.Bus == nil {
		return
	}
	_, err := o.cfg.Bus.Publish(bus.Event{Type: evType, Project: o.cfg.Project, Ticket: ticketID, Message: message, Data: data})
	if err != nil {
		o.logf("could not log a %s event: %v", evType, err)
	}
}

// ledgerTicket is the id money is booked under: "<project>/<ticket>" when the
// daemon knows its project, so the project's daily budget applies.
func (o *orchestrator) ledgerTicket(id string) string {
	if o.cfg.Project == "" {
		return id
	}
	return o.cfg.Project + "/" + id
}

// ---- routing --------------------------------------------------------------

// routeFor decides which accounts may run a ticket. Without Pass 7 settings
// the pool's own rule applies (cheap tier first). With them, routine work goes
// to the worker model and complex work may be escalated; the orchestrator's
// own work keeps the pool's rule.
func (o *orchestrator) routeFor(t blackboard.Ticket) pool.Route {
	r := pool.Route{TicketID: o.ledgerTicket(t.ID), Role: pool.Role(t.Role), Retries: t.Attempts}
	if o.cfg.WorkerTier == "" || r.Role == pool.RoleOrchestrator {
		return r
	}
	r.Force, r.Model = o.cfg.WorkerTier, o.cfg.WorkerModel
	if o.escalate(t) {
		r.Model = o.cfg.EscalateModel
	}
	return r
}

// escalate says whether a ticket should go to the stronger model: only
// tickets marked complex, and only in moonshot mode or while the day's
// spending is behind its target pace ("catch-up").
func (o *orchestrator) escalate(t blackboard.Ticket) bool {
	if o.cfg.EscalateModel == "" || !t.Complex {
		return false
	}
	return o.cfg.Moonshot || o.behindPace(time.Now())
}

// behindPace compares today's spending with the share of DailyTargetUSD that
// the part of the UTC day already gone would suggest.
func (o *orchestrator) behindPace(now time.Time) bool {
	if o.dailyTarget() <= 0 {
		return false
	}
	var spent float64
	for _, a := range o.pool.ListAccounts() {
		spent += a.SpentTodayUSD
	}
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	share := now.Sub(midnight).Hours() / 24
	return spent < o.dailyTarget()*share
}

// reasoningFor picks how hard a worker thinks: high for complex tickets and
// retries, medium otherwise. Empty without Pass 7 settings.
func (o *orchestrator) reasoningFor(t blackboard.Ticket) string {
	if o.cfg.WorkerTier == "" {
		return ""
	}
	if t.Complex || t.Attempts >= 1 {
		return "high"
	}
	return "medium"
}

// agentEnv tells an agent who it is working for, so its own "atrui" commands
// (done, lock, ping) reach this daemon about the right ticket.
func (o *orchestrator) agentEnv(t blackboard.Ticket) []string {
	env := []string{"ATRUI_TICKET=" + t.ID}
	if o.cfg.Project != "" {
		env = append(env, "ATRUI_PROJECT="+o.cfg.Project)
	}
	if o.cfg.SocketPath != "" {
		env = append(env, "ATRUI_SOCK="+o.cfg.SocketPath)
	}
	return env
}

// cacheKeyFor groups runs that share a prompt prefix: one key per project and
// package, for example "atrui/demo/internal/pool".
func (o *orchestrator) cacheKeyFor(t blackboard.Ticket) string {
	if o.cfg.SystemPrefix == "" {
		return ""
	}
	pkg := "root"
	if len(t.FileScope) > 0 {
		first := strings.TrimSuffix(t.FileScope[0], "/")
		if path.Ext(first) != "" {
			first = path.Dir(first)
		}
		if first != "" && first != "." {
			pkg = first
		}
	}
	project := o.cfg.Project
	if project == "" {
		project = "default"
	}
	return "atrui/" + project + "/" + pkg
}

// ---- "atrui done" messages ------------------------------------------------

// doneMessages remembers the commit message an agent gave with "atrui done",
// for the merge that follows when its run ends.
type doneMessages struct {
	mu   sync.Mutex
	byID map[string]string
}

func (d *doneMessages) set(ticketID, message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.byID == nil {
		d.byID = map[string]string{}
	}
	d.byID[ticketID] = message
}

func (d *doneMessages) take(ticketID string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	msg := d.byID[ticketID]
	delete(d.byID, ticketID)
	return msg
}

// messageFor is the commit message for a ticket: the agent's own (from
// "atrui done"), when it gave a valid one, or one made from the ticket.
func (o *orchestrator) messageFor(t blackboard.Ticket) string {
	if msg := o.finished.take(t.ID); msg != "" {
		return msg
	}
	return commitMessage(t)
}

// setDailyTarget changes the project's daily spending target while running
// (the ":budget" command). The work loop reads it on every routing decision.
func (o *orchestrator) setDailyTarget(usd float64) {
	o.targetMu.Lock()
	defer o.targetMu.Unlock()
	o.target = &usd
}

// dailyTarget is the target in force: the one set at run time, else the config's.
func (o *orchestrator) dailyTarget() float64 {
	o.targetMu.Lock()
	defer o.targetMu.Unlock()
	if o.target != nil {
		return *o.target
	}
	return o.cfg.DailyTargetUSD
}
