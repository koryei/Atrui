package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"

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

	// Tiered turns on the Pass 7 worker settings: how hard a worker thinks and
	// how long its answers may be. Which model a ticket runs on is decided by
	// the pool's routing rule (pool.Route.Tier), not by these settings.
	Tiered bool
	// Moonshot marks a project where complex tickets go straight to the
	// strongest model (tier3_astra).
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

	// ProjectBrief says what the project is for (see package profile). It is
	// added to the instructions of AgentRun runs, which do not use SystemPrefix.
	ProjectBrief string

	// FullCheck is the project's whole test command, run once on the stage
	// branch before it is pushed. It is set only for a project whose tasks get
	// the quick check (see quickgate.go); empty means every task already ran the
	// full command and stage is pushed after each merge. FullSetup prepares a
	// checkout to run it (installing dependencies, for example).
	FullCheck string
	FullSetup string
	// FullSuite runs FullCheck on one commit and returns what it printed. Nil
	// means the real thing, in a long-lived checkout of the project; tests swap it.
	FullSuite func(ctx context.Context, sha string) (string, error)

	// QARun builds the project and runs its whole test suite on one commit, for
	// the goal audit and final quality check. Nil means the real thing; tests
	// swap it.
	QARun func(ctx context.Context, sha string) (qaChecks, error)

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

// routeFor tells the pool what a ticket is, and the pool's routing rule
// (pool.Route.Tier) picks the tier:
//
//   - a normal first attempt runs on tier1_particle (the cheap model);
//   - high-complexity or architecture work, and a second attempt, run on
//     tier2_openai (Sol);
//   - a third attempt, or complex work in a moonshot project, runs on
//     tier3_astra (Astra), which is kept for those cases only.
func (o *orchestrator) routeFor(t blackboard.Ticket) pool.Route {
	return pool.Route{
		TicketID: o.ledgerTicket(t.ID),
		Role:     pool.Role(t.Role),
		// Attempts counts earlier starts, so it is the number of failures so far.
		Retries:  t.Attempts,
		Complex:  isHighComplexity(t),
		Moonshot: o.cfg.Moonshot,
		Pin:      o.pinFor(t),
	}
}

// isHighComplexity says whether a ticket is hard enough to skip the cheap
// model: it was marked complex, or it is an architecture ("arch") ticket.
func isHighComplexity(t blackboard.Ticket) bool {
	return t.Complex || strings.EqualFold(t.Role, "arch")
}

// reasoningFor picks how hard a worker thinks: high for complex tickets and
// retries, medium otherwise. Empty without Pass 7 settings.
func (o *orchestrator) reasoningFor(t blackboard.Ticket) string {
	if !o.cfg.Tiered {
		return ""
	}
	if isHighComplexity(t) || t.Attempts >= 1 || o.pinFor(t) == pool.TierAstra {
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
