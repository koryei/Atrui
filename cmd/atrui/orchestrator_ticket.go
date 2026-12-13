package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

// maxNoteLength keeps ticket notes short enough to read in TASKS.jsonl.
const maxNoteLength = 1500

// ticketRun is one attempt at one ticket. It remembers what it is holding (a
// seat, a worktree) so that finish can always give both back, however the
// attempt ends.
type ticketRun struct {
	o        *orchestrator
	ticket   blackboard.Ticket
	workerID int
	model    string
	endpoint string
	seat     pool.Seat
	// lease and route are set instead of seat when the run uses a paid API
	// account (see orchestrator_accounts.go).
	lease *pool.Lease
	route pool.Route
	// spent and turns add up the money and requests used by this run on every
	// account it visited, so the safety limits cannot be reset by switching.
	spent float64
	turns int
	// failedCheck is the agent's last unfixed failing check, if any. A merge
	// is refused while it is set.
	failedCheck string
	// lessonSig is the lesson written for this ticket's latest failure, so
	// that what later helps can be written next to it.
	lessonSig string
	// agentNote is what the agent run reported when it finished: how many files
	// came back, and its own closing words. It is shown when the work then fails
	// to merge, so a person can see what the agent did.
	agentNote string
	// agentSummary holds only the agent's own closing message (without tool
	// output) so failure classification never mistakes read file text for a refusal.
	agentSummary string
	// holding is true while this run owns the seat or account. After a failed
	// hot swap the pool has already taken it back, and releasing it a second
	// time could free it for someone else's job.
	holding bool
	env     *sandbox.Env
	cleanup context.Context // not cancelled by shutdown, so cleanup always finishes

	// timing says how long each stage of this attempt took, and outcome how it
	// ended. finish reports both, so the dashboard can show where time goes.
	timing  attemptTiming
	outcome string
}

// runTicket carries one claimed ticket from workspace to merge.
func (o *orchestrator) runTicket(ctx context.Context, j job, workerID int) {
	r := &ticketRun{
		o: o, ticket: j.ticket, workerID: workerID, seat: j.seat, lease: j.lease, route: j.route,
		holding: true, cleanup: context.WithoutCancel(ctx),
	}
	r.timing.begin()
	defer r.finish()
	r.execute(ctx)
}

func (r *ticketRun) finish() {
	r.announceFinish()
	r.publishTiming()
	r.release()
}

// release gives back the workspace and the seat or account this run holds. It
// is safe to call more than once.
//
// It must run BEFORE a ticket goes back on the queue, not after. Another
// worker can claim a queued ticket within milliseconds; if the old workspace
// (or the old account) is still registered to the ticket at that moment, the
// new run fails at once with "environment already exists" or "already holds
// account". Three such failures in a row used to block a ticket that had never
// actually been tried.
func (r *ticketRun) release() {
	if r.env != nil {
		if err := r.o.env.DestroyEnv(r.cleanup, r.env.ID); err != nil {
			r.o.logf("ticket %s: could not remove its worktree: %v", r.ticket.ID, err)
		}
		r.env = nil
	}
	if r.holding {
		r.holding = false
		if err := r.releaseHeld(); err != nil {
			r.o.logf("ticket %s: could not release %s: %v", r.ticket.ID, r.holder(), err)
		}
	}
}

func (r *ticketRun) execute(ctx context.Context) {
	o, t := r.o, r.ticket
	o.logf("ticket %s: started on %s", t.ID, r.holder())

	// A ticket starts from the branch it will land on. With stage on, that is
	// stage, so the scope check only sees what the agent itself changed.
	endWorkspace := r.timing.stage(&r.timing.workspace)
	env, err := o.env.CreateEnv(ctx, sandbox.Spec{TicketID: t.ID, FileScope: t.FileScope, BaseBranch: o.cfg.Stage})
	endWorkspace()
	switch {
	case err == nil:
		r.env = &env
	case ctx.Err() != nil:
		r.requeue("interrupted by shutdown")
		return
	case errors.Is(err, sandbox.ErrScopeConflict):
		r.requeue("its files are in use by another ticket; will retry")
		return
	default:
		r.fail(ctx, fmt.Errorf("could not prepare a workspace: %w", err))
		return
	}

	r.announceSpawn()
	endAgent := r.timing.stage(&r.timing.agent)
	ok := r.runAgent(ctx)
	endAgent()
	if !ok {
		return
	}
	r.merge(ctx)
}

// runAgent runs the agent and handles a rate limit by switching seats. It
// returns true when the agent finished successfully; in every other case the
// ticket has already been dealt with (requeued, failed or blocked).
func (r *ticketRun) runAgent(ctx context.Context) bool {
	if r.lease != nil {
		return r.runOnAccount(ctx)
	}
	o, t := r.o, r.ticket

	// A command-line agent cannot report its edits, so they are noticed in
	// its worktree instead.
	watchCtx, stopWatching := context.WithCancel(ctx)
	watched := make(chan struct{})
	// Read the folder now: the run gives its workspace up, clearing r.env,
	// before the watcher has stopped.
	worktree := r.env.Path
	go func() {
		defer close(watched)
		r.watchWorktree(watchCtx, worktree)
	}()
	defer func() { stopWatching(); <-watched }()

	for swaps := 0; ; {
		req := r.request()
		r.model = req.Model
		res, err := o.agents.ExecuteTicket(ctx, req)
		switch {
		case ctx.Err() != nil:
			r.requeue("interrupted by shutdown")
			return false
		case err != nil:
			r.fail(ctx, fmt.Errorf("the agent could not run: %w", err))
			return false
		case res.Success:
			r.failedCheck = res.FailedCheck
			return true
		case !res.RateLimited:
			r.fail(ctx, errors.New(res.Summary+tailOf(res.Output, 800)))
			return false
		}

		// The seat hit its rate limit: rest it, and carry on with another.
		until := time.Now().Add(o.cooldownFor(res.RetryAfter))
		if swaps >= o.cfg.MaxFailovers {
			o.pool.MarkCooldown(r.seat.ID, until, "429 rate limit")
			r.requeue("rate limited again and again; waiting for seats to recover")
			return false
		}
		next, err := o.pool.HotSwap(r.seat.ID, pool.Role(t.Role), until, "429 rate limit")
		switch {
		case err == nil:
			o.logf("ticket %s: seat %s is rate limited until %s; continuing on seat %s",
				t.ID, r.seat.ID, until.Format("15:04:05"), next.ID)
			r.seat = next
			swaps++
		case errors.Is(err, pool.ErrNoSeatAvailable):
			r.holding = false // HotSwap already freed the resting seat
			r.requeue("rate limited and no other seat is free; waiting for one")
			return false
		default:
			r.fail(ctx, fmt.Errorf("could not switch seats: %w", err))
			return false
		}
	}
}

// request builds what the harness needs for one run on the current seat.
func (r *ticketRun) request() harness.Request {
	o := r.o
	req := harness.Request{
		TicketID: r.ticket.ID,
		Title:    r.ticket.Title,
		Prompt:   r.taskPrompt(),
		Agent:    harness.Agent(r.seat.Provider),
		WorkDir:  r.env.Path,
		SeatID:   r.seat.ID,
		SeatHome: r.seat.Home,
		Timeout:  o.cfg.TicketTimeout,
		Env:      o.agentEnv(r.ticket),
	}
	if req.Agent == harness.AgentCodex {
		req.Model, req.Reasoning = o.cfg.CodexModel, o.cfg.CodexReasoning
	} else {
		req.Model = o.cfg.ClaudeModel
	}
	return req
}

// cooldownFor decides how long to rest a rate-limited seat: what the provider
// asked for, or a default, never more than the configured maximum.
func (o *orchestrator) cooldownFor(retryAfter time.Duration) time.Duration {
	d := retryAfter
	if d <= 0 {
		d = o.cfg.DefaultCooldown
	}
	return min(d, o.cfg.MaxCooldown)
}

// merge commits the agent's work, checks it, and lands it on main.
func (r *ticketRun) merge(ctx context.Context) {
	o, t := r.o, r.ticket

	authorName, authorEmail := o.commitAuthor()
	endGate := r.timing.stage(&r.timing.gate)
	merged, err := o.board.CommitAndMerge(ctx, blackboard.MergeRequest{
		TicketID: t.ID, WorktreePath: r.env.Path, Branch: r.env.Branch, Message: o.messageFor(t),
		TestGate: o.testGate, Target: o.cfg.Stage, FailedCheck: r.failedCheck,
		Setup:      projectSetup(r.env.Path),
		AuthorName: authorName, AuthorEmail: authorEmail, CoAuthors: r.commitCoAuthors(),
	})
	endGate()
	if err != nil {
		if ctx.Err() != nil {
			// The merge's last step is a git ref move, so it may have landed
			// just as the shutdown was noticed. Ask git, rather than run (and
			// pay for) the same work again.
			if sha, ok := o.landedCommit(r.env.Branch); ok {
				o.logf("ticket %s: the merge landed before the shutdown; keeping it", t.ID)
				r.finishMerged(ctx, sha)
				return
			}
			r.requeue("interrupted by shutdown")
			return
		}
		var gate *blackboard.AcceptanceError
		if errors.As(err, &gate) && gate.Environment() {
			r.blockForEnvironment(gate)
			return
		}
		err = describeMergeError(err)
		if errors.Is(err, blackboard.ErrNothingToCommit) && r.agentNote != "" {
			err = fmt.Errorf("%w. The agent run reported: %s", err, shorten(r.agentNote, 700))
		}
		r.fail(ctx, err)
		return
	}

	r.finishMerged(ctx, merged.CommitSHA)
}

// landedCommit says whether a branch's work is already in the target branch,
// which is what a merge interrupted at its last step leaves behind.
func (o *orchestrator) landedCommit(branch string) (string, bool) {
	if branch == "" {
		return "", false
	}
	target := ifEmptyString(o.cfg.Stage, "main")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := o.run(ctx, "git", "merge-base", "--is-ancestor", branch, target); err != nil {
		return "", false
	}
	out, err := o.run(ctx, "git", "rev-parse", branch)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(out), true
}

// finishMerged is the bookkeeping after a ticket's work is on the target
// branch. Marking it done is retried: a ticket left in progress has no worker,
// and the daemon would never think it had drained.
func (r *ticketRun) finishMerged(ctx context.Context, commit string) {
	o, t := r.o, r.ticket
	sha := commit[:min(7, len(commit))]
	for try := 0; ; try++ {
		err := o.board.MarkStatus(t.ID, blackboard.StatusDone, "merged as "+sha)
		if err == nil {
			break
		}
		if try == 2 {
			o.logf("ticket %s: merged as %s but could not be marked done: %v", t.ID, sha, err)
			break
		}
		o.logf("ticket %s: could not be marked done (try %d): %v", t.ID, try+1, err)
		time.Sleep(time.Duration(try+1) * 250 * time.Millisecond)
	}
	o.learnFromRecovery(t.ID, o.attemptsOf(t.ID)) // before the failure is forgotten
	o.failures.forget(t.ID)
	o.hold.worked()
	o.noteResult(t, "")
	o.logf("ticket %s: done, merged as %s", t.ID, sha)
	r.outcome = outcomeMerged
	o.publishMerged(ctx, r, commit)
	o.afterStageMerge(r.cleanup)
	o.checkGoal(ctx, t)
	o.checkMilestone()
}

// describeMergeError turns a merge failure into something an agent (on the next
// attempt) and a human can act on.
func describeMergeError(err error) error {
	var acceptance *blackboard.AcceptanceError
	if errors.As(err, &acceptance) {
		// The last line of output goes on the first line, because that is the
		// only part the feed shows, and it usually says what went wrong.
		return fmt.Errorf("%w%s. Its output ended with:\n%s", acceptance, lastOutputLine(acceptance.Output), tailOf(acceptance.Output, 1000))
	}
	return err
}

// lastOutputLine is ": <the most telling line a command printed>", or nothing
// when it printed nothing, ready to follow a sentence.
//
// The last line is often a tip or a summary footer (vitest ends with a hint
// about worker reuse), so a line that names a failure wins over it. The feed
// shows only this line, so it has to be the useful one.
func lastOutputLine(output string) string {
	if line := blackboard.TellingLine(output); line != "" {
		return ": " + shorten(line, 160)
	}
	return ""
}

// blockForEnvironment stops a ticket whose tests cannot run on this computer.
// Another try, by this or any other agent, would only spend money and fail the
// same way, so the ticket is blocked at once and a person is asked to fix the
// computer. Replying "retry" puts it back on the queue afterwards.
func (r *ticketRun) blockForEnvironment(failure *blackboard.AcceptanceError) {
	o, t := r.o, r.ticket
	what := "the tests"
	if failure.Setup {
		what = "the step that prepares the project"
	}
	text := fmt.Sprintf("This computer could not run %s (%q exited with code %d%s). Install what it needs, then reply \"retry\" and this task starts again. No more tries were spent on it.",
		what, failure.Cmd, failure.ExitCode, lastOutputLine(failure.Output))
	text = shorten(text, maxNoteLength)

	o.publish(bus.EventTicketFailed, t.ID, firstLine(text), map[string]any{"attempt": o.attemptsOf(t.ID), "environment": true, "kind": string(blackboard.FailureEnvironment)})
	o.collab(t.ID, orchestratorName, "You", "Stopped: this computer cannot run the tests")
	o.logf("ticket %s: %s", t.ID, text)
	r.outcome = outcomeBlocked
	if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, "blocked: "+text); err != nil {
		o.logf("ticket %s: could not block it: %v", t.ID, err)
	}
	if !o.cfg.NoBreakers {
		o.alertBlocked(t, fmt.Sprintf("%q is blocked.\n\n%s", t.Title, text))
	}
	o.noteResult(t, failureWay(blackboard.Failure{Kind: blackboard.FailureEnvironment}))
	if !o.cfg.NoBreakers && o.hold.failedHere(environmentCause(failure.Cmd, failure.ExitCode)) {
		o.holdProject(t, environmentCause(failure.Cmd, failure.ExitCode))
	}
}

// requeue puts the ticket back without counting the attempt against it.
func (r *ticketRun) requeue(note string) {
	r.outcome = outcomeRequeued
	r.release() // before the ticket can be claimed again; see release
	r.o.logf("ticket %s: back on the queue (%s)", r.ticket.ID, note)
	if err := r.o.board.Requeue(r.ticket.ID, note, false); err != nil {
		r.o.logf("ticket %s: could not requeue: %v", r.ticket.ID, err)
	}
}

// fail records a failed attempt. The ticket goes back on the queue until it has
// failed blackboard.MaxAttempts times in a row; then it is blocked and a human
// is asked for help.
func (r *ticketRun) fail(ctx context.Context, reason error) {
	o, t := r.o, r.ticket
	attempts := o.attemptsOf(t.ID)
	agentWords := r.agentSummary
	if agentWords == "" {
		agentWords = r.agentNote
	}
	failure := blackboard.ClassifyFailure(reason, agentWords, o.previousSignature(t, attempts))
	o.failures.remember(t.ID, failure.Signature)
	r.learn(failure, reason)
	if failure.Kind.Stops() {
		// Another try cannot change the answer: say so and stop spending.
		r.stopRetrying(ctx, failure.Kind, explainStop(failure.Kind, reason, r.agentNote))
		o.noteResult(t, failureWay(failure))
		return
	}

	if attempts < blackboard.MaxAttempts {
		// Another try is about to be allowed: not if this task has already cost
		// its whole allowance.
		if spent, over := o.overTicketCap(t.ID); over {
			r.stopAtCap(spent, reason.Error())
			o.noteResult(t, failureWay(failure))
			return
		}
	}

	r.outcome = outcomeFailed
	if attempts >= blackboard.MaxAttempts {
		r.outcome = outcomeBlocked
	}
	text := shorten(reason.Error(), maxNoteLength)
	o.publish(bus.EventTicketFailed, t.ID, firstLine(text), map[string]any{"attempt": attempts, "kind": string(failure.Kind)})
	if attempts < blackboard.MaxAttempts {
		o.collab(t.ID, orchestratorName, agentName(t.ID), fmt.Sprintf("Sent back for another try (attempt %d of %d)", attempts+1, blackboard.MaxAttempts))
	} else {
		o.collab(t.ID, orchestratorName, "You", fmt.Sprintf("Stopped after %d tries and asked for help", attempts))
	}

	if attempts < blackboard.MaxAttempts {
		r.release() // before the ticket can be claimed again; see release
		o.logf("ticket %s: attempt %d of %d failed: %s", t.ID, attempts, blackboard.MaxAttempts, firstLine(text))
		if err := o.board.MarkStatus(t.ID, blackboard.StatusTodo, fmt.Sprintf("attempt %d failed: %s", attempts, text)); err != nil {
			o.logf("ticket %s: could not record the failure: %v", t.ID, err)
		}
		return
	}

	o.logf("ticket %s: failed %d times; blocking it and asking a human", t.ID, attempts)
	note := fmt.Sprintf("blocked after %d failed attempts. Last error: %s", attempts, text)
	if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, note); err != nil {
		o.logf("ticket %s: could not block it: %v", t.ID, err)
	}
	if !o.cfg.NoBreakers {
		o.askHumanAboutFailure(t, attempts, text)
	}
	o.noteResult(t, failureWay(failure))
}

// attemptsOf reads how many times a ticket has been started, fresh from the
// board. A claim has already counted the current attempt.
func (o *orchestrator) attemptsOf(id string) int {
	if o.board == nil {
		return 1
	}
	tickets, err := o.board.ListTickets()
	if err != nil {
		return 1
	}
	for _, t := range tickets {
		if t.ID == id {
			return t.Attempts
		}
	}
	return 1
}

// tailOf returns the last max bytes of text, cut on a character boundary and
// prefixed with a newline so it can be appended to a sentence.
func tailOf(text string, max int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if len(text) > max {
		text = text[len(text)-max:]
		for !utf8.ValidString(text) && len(text) > 0 {
			text = text[1:]
		}
		text = "..." + text
	}
	return "\n" + text
}

// shorten cuts text to at most max bytes, on a character boundary.
func shorten(text string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(text) <= max {
		return text
	}
	text = text[:max]
	for !utf8.ValidString(text) && len(text) > 0 {
		text = text[:len(text)-1]
	}
	return text + "..."
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}
