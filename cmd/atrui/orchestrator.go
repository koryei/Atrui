package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

// orchestratorConfig holds the knobs of the work loop. Zero values are replaced
// by sensible defaults (see withDefaults), except Workers: 0 means "run no
// tickets", which is how `atrui start --workers 0` serves only the dashboard.
type orchestratorConfig struct {
	// Workers is the most tickets that may run at the same time. Atrui does not
	// start them all at once: it starts one and adds more while tickets are
	// waiting (see orchestrator_scale.go).
	Workers int
	// IdleRetire is how long an extra worker may find nothing to do before it
	// stops. The last worker never stops.
	IdleRetire time.Duration
	// PollInterval is how long an idle worker waits before looking again.
	PollInterval time.Duration
	// TicketTimeout stops one agent run that takes too long.
	TicketTimeout time.Duration
	// DefaultCooldown rests a rate-limited seat when the provider did not say
	// for how long; MaxCooldown caps what the provider asks for.
	DefaultCooldown time.Duration
	MaxCooldown     time.Duration
	// OutageCooldown is the first rest of an account after AgentRun could not
	// answer (502, 503, 504); it doubles for each outage in a row.
	OutageCooldown time.Duration
	// KeyRefusedCooldown is how long an account rests after the provider
	// refused its key (401, 403). A wrong key stays wrong, so it is long.
	KeyRefusedCooldown time.Duration
	// MaxFailovers is how many times one ticket run may switch to another seat.
	MaxFailovers int
	// MaxConcurrentTests is how many acceptance or check commands may run at
	// the same time. Zero means the default (4).
	MaxConcurrentTests int
	// TicketCapUSD is the most one ticket may cost across all its attempts. When
	// its attempts reach it the ticket is blocked instead of tried again. Zero
	// means the default (defaultTicketCapUSD); a negative number turns the cap off.
	TicketCapUSD float64
	// MaxContextTokens, MaxTurns, and MaxRunCostUSD override harness.DefaultLimits
	// for API-account runs when positive. Zero keeps harness.DefaultLimits.
	MaxContextTokens int
	MaxTurns         int
	MaxRunCostUSD    float64
	// NoBreakers disables goalBreaker and projectHold halts for unattended
	// batch runs.
	NoBreakers bool
	// MaxWaves is the most rounds of "audit, plan, build" one goal may take
	// before it stops and asks a person to look. Zero means the default (15).
	MaxWaves int
	// GoalLoopInterval is how often the background loop looks for goals whose
	// wave is over (after a restart, or when a provider was away). Zero means 30s.
	GoalLoopInterval time.Duration
	// PauseRetry is how long a goal waits before asking its reviewer again
	// after a provider could not answer. Zero means 2 minutes.
	PauseRetry time.Duration
	// ReplyPollInterval is how often the chat is checked for human answers.
	ReplyPollInterval time.Duration
	// Drain makes Run return once nothing more can be started, instead of
	// waiting for new tickets forever.
	Drain bool

	// Model settings per agent. Empty means the CLI's own default.
	CodexModel, CodexReasoning string
	ClaudeModel                string

	// Logf receives progress messages. Defaults to standard error.
	Logf func(format string, args ...any)

	// Pass 7 settings (see orchestrator_pass7.go). Each one is off when left
	// at its zero value, so the earlier behaviour stays the default.
	pass7
}

func (c orchestratorConfig) withDefaults() orchestratorConfig {
	if c.PollInterval <= 0 {
		c.PollInterval = 2 * time.Second
	}
	if c.TicketTimeout <= 0 {
		c.TicketTimeout = 30 * time.Minute
	}
	if c.DefaultCooldown <= 0 {
		c.DefaultCooldown = 60 * time.Second
	}
	if c.MaxCooldown <= 0 {
		c.MaxCooldown = 6 * time.Hour
	}
	if c.KeyRefusedCooldown <= 0 {
		c.KeyRefusedCooldown = defaultKeyRefusedCooldown
	}
	if c.OutageCooldown <= 0 {
		c.OutageCooldown = defaultOutageCooldown
	}
	if c.MaxFailovers <= 0 {
		c.MaxFailovers = 5
	}
	if c.MaxConcurrentTests <= 0 {
		c.MaxConcurrentTests = defaultMaxConcurrentTests
	}
	if c.TicketCapUSD == 0 {
		c.TicketCapUSD = defaultTicketCapUSD
	}
	if c.MaxWaves <= 0 {
		c.MaxWaves = defaultMaxWaves
	}
	if c.GoalLoopInterval <= 0 {
		c.GoalLoopInterval = 30 * time.Second
	}
	if c.PauseRetry <= 0 {
		c.PauseRetry = 2 * time.Minute
	}
	if c.IdleRetire <= 0 {
		c.IdleRetire = 30 * time.Second
	}
	if c.ReplyPollInterval <= 0 {
		c.ReplyPollInterval = 15 * time.Second
	}
	if c.Logf == nil {
		c.Logf = log.New(os.Stderr, "atrui: ", log.LstdFlags).Printf
	}
	return c
}

// orchestrator is the work loop. It is the only code that knows how the six
// packages fit together at run time; each of them only sees its own contract.
//
//	blackboard -> pool -> sandbox -> harness -> blackboard   (a ticket's life)
//	harness -> pool -> notify                                (rate limits, humans)
type orchestrator struct {
	pool     pool.Pool
	board    blackboard.Board
	env      sandbox.Environment
	agents   harness.Harness
	notifier notify.Notifier
	cfg      orchestratorConfig

	// testGate keeps parallel `go test` runs within MaxConcurrentTests, however
	// many workers there are. Nil (as in some tests) means no limit.
	testGate *testGate

	// accountMode is true when the roster lists paid API accounts. Every ticket
	// then runs through them (cheap tier first, see pool.Route) and the
	// command-line seats are not used.
	accountMode bool

	// scale counts the workers that are alive; they grow and shrink with the work.
	scale workerCount

	// claimMu makes "pick a ticket, take a seat, mark it started" one step, so
	// two workers can never claim the same ticket or the same seat.
	claimMu sync.Mutex

	replies replyTracker

	// waste warns when too much money buys work that never merges.
	waste wasteWatch

	// hold stops the project's workers after repeated environment failures.
	hold projectHold

	// chat answers a line a person typed in a chat channel, so a question
	// asked from a phone gets the same plain answer as one asked in the
	// terminal. Nil means the channel can only steer, not converse.
	chat func(ctx context.Context, text string) (string, bool, error)

	// pause stops the project's workers because a person asked them to stop.
	// It is separate from hold, which is Atrui's own decision after repeated
	// failures: a person pausing and a computer failing are different things,
	// and the screen says which one happened.
	pause humanPause

	// breaker pauses a goal whose first tasks fail the same way.
	breaker goalBreaker

	// loop remembers which goals the wave loop is looking at right now.
	loop goalLoopState

	// verifier runs the project's full tests on stage before it is pushed, for
	// projects whose tasks get the quick check (see stage_verify.go).
	verifier stageVerifier
	// verifyDirMu serializes access to the shared .atrui/verify checkout across
	// stage verification (fullSuiteAt) and goal QA (runQAChecks).
	verifyDirMu sync.Mutex
	// failures remembers what each ticket's last failed attempt looked like.
	failures failureMemory

	// outages counts, per account, the times in a row AgentRun could not answer.
	outages outageTracker

	// repo is the project's main checkout, for the git and gh commands that
	// move the stage branch.
	repo string
	// finished holds the commit messages agents gave with "atrui done".
	finished doneMessages
	// stage counts green merges onto the stage branch since the last
	// promotion, and keeps stage pushes one at a time.
	stage stageState

	// trunk is the branch finished work is promoted into: the project's
	// default branch, which is "main" in most projects but "master" in older
	// ones. It is worked out once, the first time a stage step needs it,
	// because it never changes during a run.
	trunkOnce sync.Once
	trunk     string

	// target is a daily spending target set while running (see setDailyTarget).
	targetMu sync.Mutex
	target   *float64

	// ctx is the daemon's own context, set at the start of Run for the work it
	// starts elsewhere (the stage verifier), so a shutdown reaches it too.
	ctx context.Context
	// background counts the goroutines Run starts outside its workers (the
	// goal loop, the verifier), so Run can wait for them before cleanup.
	background sync.WaitGroup
}

func newOrchestrator(a *app, cfg orchestratorConfig) *orchestrator {
	cfg = cfg.withDefaults()
	gate, _ := newTestGate(cfg.MaxConcurrentTests) // cannot fail: withDefaults made it at least 1
	return &orchestrator{
		pool: a.pool, board: a.board, env: a.env, agents: a.harness, notifier: a.notifier,
		cfg:         cfg,
		testGate:    gate,
		accountMode: len(a.pool.ListAccounts()) > 0,
		repo:        a.dir,
	}
}

func (o *orchestrator) logf(format string, args ...any) { o.cfg.Logf(format, args...) }

// Run works through the ticket board until ctx ends (or, with Drain, until
// nothing more can be started). On the way out it removes every worktree it
// created, so no folders or branches are left behind.
func (o *orchestrator) Run(ctx context.Context) error {
	// Kept for the work started outside this call's own goroutines (the
	// verifier), which must stop when the daemon does rather than run on for
	// up to 45 more minutes.
	o.ctx = ctx
	defer o.background.Wait()
	if err := o.recoverInterrupted(); err != nil {
		return err
	}
	o.recoverGoals()
	if err := o.prepareStage(ctx); err != nil {
		if ctx.Err() == nil {
			return err
		}
		// The daemon was asked to stop while the stage branch was still being
		// prepared. Nothing has started yet, so this is a clean shutdown rather
		// than a stage failure, and only the worktrees need removing.
		return o.destroyWorktrees(ctx)
	}

	var workers sync.WaitGroup
	if o.cfg.Workers > 0 {
		o.startWorker(ctx, &workers) // the rest follow when tickets are waiting
	}

	if !o.cfg.Drain {
		o.background.Add(1)
		go func() { defer o.background.Done(); o.goalLoop(ctx) }()
	}

	replyCtx, stopReplies := context.WithCancel(ctx)
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		o.watchReplies(replyCtx)
	}()

	if o.cfg.Workers == 0 {
		<-ctx.Done()
	}
	workers.Wait()
	stopReplies()
	<-watcherDone
	o.background.Wait()

	return o.destroyWorktrees(ctx)
}

// destroyWorktrees removes every worktree this run created. The cleanup keeps
// going after the run's context ends, because a folder left behind halfway
// through a start is worse than the few seconds the removal takes.
func (o *orchestrator) destroyWorktrees(ctx context.Context) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := o.env.DestroyAll(cleanup); err != nil {
		return fmt.Errorf("clean up worktrees: %w", err)
	}
	return nil
}

// recoverInterrupted handles tickets still marked in_progress when we start:
// the previous run must have died, so nobody is working on them. They go back
// on the queue without costing an attempt.
func (o *orchestrator) recoverInterrupted() error {
	tickets, err := o.board.ListTickets()
	if err != nil {
		return fmt.Errorf("read the ticket board: %w", err)
	}
	for _, t := range tickets {
		if t.Status != blackboard.StatusInProgress {
			continue
		}
		if err := o.board.Requeue(t.ID, "recovered after the previous run stopped", false); err != nil {
			return err
		}
		o.logf("ticket %s was left in progress by a previous run; put back on the queue", t.ID)
	}
	return nil
}

type claimResult int

const (
	claimed      claimResult = iota // a ticket and a seat were taken
	claimNothing                    // nothing to do right now
	claimDrained                    // nothing to do, and nothing in flight that could create work
)

// job is a claimed ticket and what it runs on: a command-line seat, or (in
// account mode) a lease on a paid API account together with its route.
type job struct {
	ticket blackboard.Ticket
	seat   pool.Seat
	lease  *pool.Lease
	route  pool.Route
}

func (o *orchestrator) worker(ctx context.Context, workers *sync.WaitGroup, workerID int) {
	counted := true // false once retireSlot() has already given this worker's place back
	defer func() {
		if counted {
			o.scale.leaveSlot(workerID)
		}
	}()

	idleSince := time.Now()
	for ctx.Err() == nil {
		j, result := o.claim()
		switch result {
		case claimed:
			o.growWithBacklog(ctx, workers)
			o.runTicket(ctx, j, workerID)
			idleSince = time.Now()
			continue
		case claimDrained:
			if o.cfg.Drain {
				return
			}
		}
		// Nothing to do. An extra worker that has been idle for a while goes
		// home; the last one stays to notice new tickets.
		if time.Since(idleSince) >= o.cfg.IdleRetire && o.scale.retireSlot(workerID) {
			counted = false
			o.logf("the queue is quiet: one agent stopped (%d working now)", o.scale.count())
			return
		}
		sleep(ctx, o.cfg.PollInterval)
	}
}

// claim takes the next runnable ticket together with a seat of the right role,
// and marks the ticket started. If no seat is free the ticket is left alone.
func (o *orchestrator) claim() (job, claimResult) {
	o.claimMu.Lock()
	defer o.claimMu.Unlock()

	if o.hold.holding() != "" {
		if o.cfg.Drain {
			return job{}, claimDrained // a one-off run ends instead of waiting for a person
		}
		return job{}, claimNothing
	}
	if o.pause.paused() != "" {
		if o.cfg.Drain {
			return job{}, claimDrained
		}
		return job{}, claimNothing
	}
	if o.accountMode {
		return o.claimOnAccount()
	}

	ticket, err := o.board.NextRunnableTicket()
	switch {
	case errors.Is(err, blackboard.ErrNoRunnableTicket):
		if o.anyInProgress() {
			return job{}, claimNothing
		}
		return job{}, claimDrained
	case err != nil:
		o.logf("cannot read the ticket board: %v", err)
		return job{}, claimNothing
	}

	seat, err := o.pool.AcquireSeat(pool.Role(ticket.Role))
	if err != nil {
		if !errors.Is(err, pool.ErrNoSeatAvailable) {
			o.logf("cannot take a seat for ticket %s: %v", ticket.ID, err)
		}
		return job{}, claimNothing // every suitable seat is busy or resting; try again later
	}
	if err := o.board.MarkStatus(ticket.ID, blackboard.StatusInProgress, "started on seat "+seat.ID); err != nil {
		o.pool.ReleaseSeat(seat.ID)
		o.logf("cannot start ticket %s: %v", ticket.ID, err)
		return job{}, claimNothing
	}
	o.publish(bus.EventTicketStarted, ticket.ID, ticket.Title, nil)
	return job{ticket: ticket, seat: seat}, claimed
}

func (o *orchestrator) anyInProgress() bool {
	tickets, err := o.board.ListTickets()
	if err != nil {
		return true // cannot tell, so assume work is still in flight
	}
	for _, t := range tickets {
		if t.Status == blackboard.StatusInProgress {
			return true
		}
	}
	return false
}

// sleep waits for d, or less if ctx ends first.
func sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
