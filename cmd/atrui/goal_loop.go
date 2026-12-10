package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/notify"
)

// goalLoopState remembers which goals are being looked at right now and which
// are waiting before they are tried again. It is only memory: everything that
// matters (the wave, the phase) is saved in the goal's record, so a restart
// loses nothing and the loop picks every goal up where it was.
type goalLoopState struct {
	mu      sync.Mutex
	busy    map[string]bool
	retryAt map[string]time.Time
}

// begin claims a goal for one pass. It returns false when another pass already
// has it, so a goal is never audited twice at once.
func (s *goalLoopState) begin(thread string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[thread] {
		return false
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[thread] = true
	return true
}

func (s *goalLoopState) end(thread string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, thread)
}

// waiting is true while a paused goal's rest has not ended.
func (s *goalLoopState) waiting(thread string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Before(s.retryAt[thread])
}

func (s *goalLoopState) rest(thread string, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retryAt == nil {
		s.retryAt = map[string]time.Time{}
	}
	s.retryAt[thread] = until
}

func (s *goalLoopState) clear(thread string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.retryAt, thread)
}

func (s *goalLoopState) prune(open map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for thread := range s.retryAt {
		if !open[thread] {
			delete(s.retryAt, thread)
		}
	}
}

// waveState says whether a wave is over (nothing of the goal is waiting or
// running, and nothing is held back for a person), and how many of its tasks
// merged. A wave that is over with nothing merged still counts as over: the
// caller must stall it, not wait on it forever.
func waveState(tickets []blackboard.Ticket) (settled bool, merged int) {
	for _, t := range tickets {
		switch {
		case t.Status == blackboard.StatusTodo || t.Status == blackboard.StatusInProgress:
			return false, merged
		case t.Status == blackboard.StatusBlocked && strings.HasPrefix(t.Note, pausedNote):
			return false, merged // held back by the breaker until a person replies
		case t.Status == blackboard.StatusDone:
			merged++
		}
	}
	return true, merged
}

func (o *orchestrator) threadTickets(thread string) []blackboard.Ticket {
	var mine []blackboard.Ticket
	for _, t := range o.ticketList() {
		if t.Thread == thread {
			mine = append(mine, t)
		}
	}
	return mine
}

// goalLoop is the background half of the loop: every so often it looks at the
// goals that are open and gives each a pass. This is what carries a goal on
// after a restart, and what resumes one that paused for a provider or a budget.
func (o *orchestrator) goalLoop(ctx context.Context) {
	for {
		sleep(ctx, o.cfg.GoalLoopInterval)
		if ctx.Err() != nil {
			return
		}
		goals, err := newGoalLog(o.repo).list()
		if err != nil {
			continue
		}
		open := make(map[string]bool)
		for _, g := range goals {
			if g.open() {
				open[g.ID] = true
				o.advanceGoal(ctx, g.ID)
			}
		}
		o.loop.prune(open)
	}
}

// advanceGoal gives one goal a pass. When the current wave is over it audits
// the goal; the audit either plans the next wave, or leads to the final quality
// check, which either plans fixes or finishes the goal. Calling it when there
// is nothing to do is harmless.
func (o *orchestrator) advanceGoal(ctx context.Context, thread string) {
	if thread == "" || thread == boardThreadID || o.repo == "" {
		return
	}
	if !o.loop.begin(thread) {
		return
	}
	defer o.loop.end(thread)

	rec, ok := newGoalLog(o.repo).find(thread)
	switch {
	case !ok:
		return // a task written by hand, with no goal behind it
	case !rec.managed():
		o.completeOldGoal(rec) // saved before waves existed
		return
	case !rec.open():
		o.loop.clear(thread)
		return
	case o.loop.waiting(thread, time.Now()):
		return
	}
	tickets := o.threadTickets(thread)
	settled, merged := waveState(tickets)
	if !settled || o.hold.holding() != "" {
		return
	}
	if merged == 0 {
		// Every task got stuck: auditing an unchanged project would either
		// loop or (worse) call an untouched goal complete.
		o.stallGoal(rec, "nothing of this wave could be finished: every task got stuck")
		return
	}
	o.runPass(ctx, rec, tickets)
}

// completeOldGoal is how goals saved before waves finish: when their last task
// has merged.
func (o *orchestrator) completeOldGoal(rec goalRecord) {
	for _, t := range o.threadTickets(rec.ID) {
		if t.Status != blackboard.StatusDone {
			return
		}
	}
	first := false
	rec, err := newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) {
		if r.Completed.IsZero() {
			r.Completed, first = time.Now(), true
		}
	})
	if err != nil || !first {
		return
	}
	o.finishGoal(rec)
}

// finishGoal tells the feed a goal is complete and starts its preview.
func (o *orchestrator) finishGoal(rec goalRecord) {
	o.publish(bus.EventGoalCompleted, "", rec.Title, map[string]any{"thread": rec.ID, "tasks": rec.Tasks, "waves": max(rec.Wave, 1)})
	if o.cfg.PreviewCmd != "" || o.cfg.PreviewURL != "" {
		parent := o.ctx
		if parent == nil {
			parent = context.Background()
		}
		o.background.Add(1)
		go func() {
			defer o.background.Done()
			o.makePreviewCtx(parent, rec)
		}()
	}
}

// setPhase saves what a goal is doing, and returns the saved record.
func (o *orchestrator) setPhase(rec goalRecord, phase, note string) goalRecord {
	updated, err := newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) {
		// Cancelled is final: a pass that was still running when a person
		// pressed cancel must not bring the goal back to life.
		if r.Phase == phaseCancelled {
			return
		}
		r.Phase, r.PhaseNote = phase, note
	})
	if err != nil {
		o.logf("goal %s: could not save its phase: %v", rec.ID, err)
		return rec
	}
	return updated
}

// goalCancelled says whether a goal has been cancelled since a record was read.
func (o *orchestrator) goalCancelled(id string) bool {
	rec, ok := newGoalLog(o.repo).find(id)
	return ok && rec.Phase == phaseCancelled
}

// runPass is one audit-and-review pass over a goal whose wave is over.
func (o *orchestrator) runPass(ctx context.Context, rec goalRecord, tickets []blackboard.Ticket) {
	branch := ifEmptyString(o.cfg.Stage, o.baseBranch(ctx))
	tipOut, err := o.run(ctx, "git", "rev-parse", branch)
	if err != nil {
		o.logf("goal %s: could not read %s to audit it: %v", rec.ID, branch, err)
		return
	}
	tip := strings.TrimSpace(tipOut)
	if rec.Wave > 1 && mergedInWave(tickets, rec.Wave) == 0 {
		o.stallGoal(rec, fmt.Sprintf("wave %d built nothing: every task of it got stuck", rec.Wave))
		return
	}

	rec = o.setPhase(rec, phaseAuditing, "")
	o.publish(eventGoalAudit, "", fmt.Sprintf("Wave %d is done: checking what is still missing", max(rec.Wave, 1)), map[string]any{"thread": rec.ID, "wave": rec.Wave})

	facts := o.gatherFacts(ctx, rec, tickets, tip)
	if ctx.Err() != nil {
		return
	}
	// A person may have cancelled the goal while the build and tests ran;
	// nothing else in this pass may spend money or queue work.
	if o.goalCancelled(rec.ID) {
		return
	}
	if facts.err != nil {
		o.waitGoal(rec, "the project's build and tests could not be run here: "+shorten(firstLine(facts.err.Error()), 120))
		return
	}

	// 1. A build or test that fails is a gap whatever else is true.
	if facts.checks.failed() {
		o.reviewAndQueue(ctx, rec, tickets, "fix", qaInstructions, facts.text(), facts, "the build or tests fail")
		return
	}
	// 2. Is anything the goal asked for missing?
	verdict, tasks, err := o.review(ctx, rec, "audit", auditInstructions, facts.text(), facts.defaults)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil && err != errReviewerAway:
		o.waitGoal(rec, pauseReason(err))
		return
	case err == nil && (verdict == "GAPS" || len(tasks) > 0):
		o.queueWave(rec, tickets, tasks, facts.defaults, "the audit found gaps")
		return
	case err == nil && verdict != "COMPLETE":
		o.unclearAnswer(rec)
		return
	}
	// 3. The final quality check.
	o.finalCheck(ctx, rec, tickets, facts, err == errReviewerAway)
}

// mergedInWave counts the tasks of one wave that merged.
func mergedInWave(tickets []blackboard.Ticket, wave int) int {
	n := 0
	for _, t := range tickets {
		if t.Status == blackboard.StatusDone && max(t.Wave, 1) == wave {
			n++
		}
	}
	return n
}

// finalCheck is what stands between "all tasks merged" and "complete": leftover
// placeholders, unused components, warnings and a last strict review. Any
// problem becomes tasks for one more wave; a clean goal is finished.
func (o *orchestrator) finalCheck(ctx context.Context, rec goalRecord, tickets []blackboard.Ticket, facts goalFacts, reviewerAway bool) {
	rec = o.setPhase(rec, phaseQA, "")
	o.publish(eventGoalQA, "", "Nothing looks missing: running the final quality check", map[string]any{"thread": rec.ID, "wave": rec.Wave})

	if found := append(append([]leftover{}, facts.leftovers...), facts.unused...); len(found) > 0 {
		o.queueWave(rec, tickets, leftoverTickets(found, maxWaveTasks), facts.defaults, "leftover placeholders or unused components")
		return
	}
	if len(facts.warnings) > 0 && rec.FixWaves < maxWarningWaves && !reviewerAway {
		o.addFixWave(rec)
		o.reviewAndQueue(ctx, rec, tickets, "warnings", qaInstructions, facts.text()+"\nWarnings to clear:\n- "+strings.Join(facts.warnings, "\n- ")+"\n", facts, "the build or tests print warnings")
		return
	}
	if reviewerAway {
		o.verifyGoal(rec) // the project's own checks all passed and no reviewer exists
		return
	}
	verdict, tasks, err := o.review(ctx, rec, "qa", qaInstructions, facts.text(), facts.defaults)
	switch {
	case ctx.Err() != nil:
		return
	case err == errReviewerAway:
		o.verifyGoal(rec)
	case err != nil:
		o.waitGoal(rec, pauseReason(err))
	case verdict == "FAIL" || len(tasks) > 0:
		o.queueWave(rec, tickets, tasks, facts.defaults, "the quality review found problems")
	case verdict == "PASS":
		o.verifyGoal(rec)
	default:
		o.unclearAnswer(rec)
	}
}

// maxWarningWaves is how many rounds may be spent only on warnings. Some are not
// the project's to fix, so the loop does not chase them forever.
const maxWarningWaves = 2

func (o *orchestrator) addFixWave(rec goalRecord) {
	_, _ = newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) { r.FixWaves++ })
}

// reviewAndQueue asks the reviewer to turn a failure into tasks and queues them.
// Without a reviewer a failing build cannot be planned around, so the goal waits
// for a person.
func (o *orchestrator) reviewAndQueue(ctx context.Context, rec goalRecord, tickets []blackboard.Ticket, label, instructions, text string, facts goalFacts, why string) {
	verdict, tasks, err := o.review(ctx, rec, label, instructions, text, facts.defaults)
	switch {
	case ctx.Err() != nil:
		return
	case err == errReviewerAway:
		o.stallGoal(rec, why+", and no provider is available to plan the fix")
	case err != nil:
		o.waitGoal(rec, pauseReason(err))
	case len(tasks) == 0:
		_ = verdict
		o.stallGoal(rec, why+", but the reviewer could not name a task to fix it")
	default:
		o.queueWave(rec, tickets, tasks, facts.defaults, why)
	}
}

// unclearAnswer handles a reviewer answer with no readable verdict: try again on
// the next pass, and give up after three.
func (o *orchestrator) unclearAnswer(rec goalRecord) {
	updated, _ := newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) { r.Unclear++ })
	if updated.Unclear >= 3 {
		o.stallGoal(rec, "the reviewer's answer could not be understood three times in a row")
		return
	}
	o.waitGoal(rec, "the reviewer's answer was unclear")
}

// waitGoal rests a goal until a provider can be asked again. Nothing is lost:
// the goal keeps its wave and tasks, and the background loop tries again.
func (o *orchestrator) waitGoal(rec goalRecord, why string) {
	already := rec.Phase == phasePaused && rec.PhaseNote == why
	o.setPhase(rec, phasePaused, why)
	o.loop.rest(rec.ID, time.Now().Add(o.cfg.PauseRetry))
	o.logf("goal %s: paused: %s", rec.ID, why)
	if !already {
		o.publish(eventGoalWaiting, "", "Paused: "+why+". It continues by itself.", map[string]any{"thread": rec.ID})
	}
}

// stallGoal stops the loop for a goal that needs a person, and says why.
func (o *orchestrator) stallGoal(rec goalRecord, why string) {
	o.loop.clear(rec.ID)
	o.setPhase(rec, phaseStalled, why)
	o.logf("goal %s: stopped: %s", rec.ID, why)
	o.publish(eventGoalStalled, "", "Stopped: "+why, map[string]any{"thread": rec.ID})
	ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
	defer cancel()
	// The alert names the same three choices the terminal offers, so a person
	// reading it on a phone knows what to do when they get back to the machine
	// rather than being told to go and look at something.
	message := fmt.Sprintf("The goal %q stopped after %s: %s.\n\nIn the terminal, press 1 to retry the stuck task, 2 to skip it and let the goal carry on, or 3 to cancel the goal.", rec.Title, plural(max(rec.Wave, 1), "wave"), why)
	if _, err := o.notifier.AlertHuman(ctx, notify.Alert{Kind: notify.KindTicketFailed, Message: message}); err != nil {
		o.logf("could not send the alert about goal %s: %v", rec.ID, err)
	}
}

// verifyGoal marks a goal complete: it was audited, nothing was missing and it
// passed the final quality check.
func (o *orchestrator) verifyGoal(rec goalRecord) {
	o.loop.clear(rec.ID)
	first := false
	done, err := newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) {
		if r.Phase == phaseCancelled {
			return
		}
		if r.Completed.IsZero() {
			r.Completed, r.Phase, r.PhaseNote, first = time.Now(), phaseVerified, "", true
		}
	})
	if err != nil || !first {
		return
	}
	o.finishGoal(done)
	o.checkMilestone()
}

// queueWave starts the next wave: it checks that the goal is not going in
// circles, numbers the tasks, adds them to the board and records the wave.
func (o *orchestrator) queueWave(rec goalRecord, tickets []blackboard.Ticket, tasks []blackboard.Ticket, defaults ticketDefaults, why string) {
	if o.goalCancelled(rec.ID) {
		return
	}
	next := max(rec.Wave, 1) + 1
	tasks = o.freshTasks(tickets, tasks)
	switch {
	case len(tasks) == 0:
		o.stallGoal(rec, why+", but every task it asked for is already done")
		return
	case next > o.cfg.MaxWaves:
		o.stallGoal(rec, fmt.Sprintf("it reached the limit of %d waves and %s", o.cfg.MaxWaves, why))
		return
	}
	fingerprint := waveFingerprint(tasks)
	if fingerprint == rec.LastWave {
		o.stallGoal(rec, "the same tasks keep coming back ("+why+")")
		return
	}
	var prepared []blackboard.Ticket
	for i, t := range tasks {
		if t.ID == "" {
			t.ID = fmt.Sprintf("%s-w%d-%d", rec.ID, next, i+1)
		}
		t.Thread, t.Wave, t.Tier = rec.ID, next, rec.Tier
		if t.Role == "" {
			t.Role = "dev"
		}
		if t.Description == "" {
			t.Description = defaults.Description
		}
		t.Description += fmt.Sprintf("\n\nThis task is part of wave %d of the goal: it exists because %s.", next, why)
		if t.AcceptanceCmd == "" {
			t.AcceptanceCmd = defaults.AcceptanceCmd
		}
		prepared = append(prepared, t)
	}
	ids := queueTasks(o, prepared, "")
	if len(ids) == 0 {
		o.stallGoal(rec, "the next wave's tasks could not be queued")
		return
	}
	o.retireBlocked(tickets, next)
	updated, _ := newGoalLog(o.repo).update(rec.ID, func(r *goalRecord) {
		r.Wave, r.Phase, r.PhaseNote, r.LastWave, r.Unclear, r.Tasks = next, phaseBuilding, "", fingerprint, 0, r.Tasks+len(ids)
	})
	o.publish(eventGoalWave, "", fmt.Sprintf("Wave %d: %s to close the gaps (%s)", next, plural(len(ids), "more task"), why), map[string]any{"thread": updated.ID, "wave": next, "tasks": len(ids)})
}

// handledMark ends the note of a stuck task whose work a later wave took over,
// so later audits do not list it again.
const handledMark = " [taken over by a later wave]"

// retireBlocked marks the stuck tasks of earlier waves as taken over.
func (o *orchestrator) retireBlocked(tickets []blackboard.Ticket, wave int) {
	for _, t := range tickets {
		if t.Status == blackboard.StatusBlocked && !strings.HasSuffix(t.Note, handledMark) {
			note := shorten(strings.TrimSuffix(t.Note, handledMark), maxNoteLength-len(handledMark)) + handledMark
			if err := o.board.MarkStatus(t.ID, blackboard.StatusBlocked, note); err != nil {
				o.logf("ticket %s: could not mark it as taken over: %v", t.ID, err)
			}
		}
	}
}

// freshTasks drops tasks whose title is the same as one already done.
func (o *orchestrator) freshTasks(existing, proposed []blackboard.Ticket) []blackboard.Ticket {
	done := map[string]bool{}
	for _, t := range existing {
		if t.Status == blackboard.StatusDone {
			done[normalTitle(t.Title)] = true
		}
	}
	var fresh []blackboard.Ticket
	seen := map[string]bool{}
	for _, t := range proposed {
		key := normalTitle(t.Title)
		if key == "" || done[key] || seen[key] {
			continue
		}
		seen[key] = true
		fresh = append(fresh, t)
	}
	return fresh
}

func normalTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// waveFingerprint identifies a set of tasks by their titles, in any order.
func waveFingerprint(tasks []blackboard.Ticket) string {
	titles := make([]string, 0, len(tasks))
	for _, t := range tasks {
		titles = append(titles, normalTitle(t.Title))
	}
	sort.Strings(titles)
	return strings.Join(titles, "|")
}

// defaultMaxWaves is how many rounds a goal may take before it stops.
const defaultMaxWaves = 15

// goalsOpen is true while any goal is still going through its waves.
func (o *orchestrator) goalsOpen() bool {
	goals, err := newGoalLog(o.repo).list()
	if err != nil {
		return false
	}
	for _, g := range goals {
		if g.open() {
			return true
		}
	}
	return false
}

// recoverGoals runs once when the daemon starts. Goals that were being worked on
// need nothing here: each one's wave, phase and tasks are saved on disk
// (.atrui/goals.jsonl and the ticket board), and the background loop carries
// them on from there. A goal that was still being planned is different: the
// plan lived only in memory and is gone, so it is closed with a plain sentence
// and the person sends it again.
func (o *orchestrator) recoverGoals() {
	log := newGoalLog(o.repo)
	goals, err := log.list()
	if err != nil {
		o.logf("could not read the goals to recover them: %v", err)
		return
	}
	for _, g := range goals {
		if g.State != goalPlanning {
			continue
		}
		if _, err := log.update(g.ID, func(r *goalRecord) {
			r.State, r.Error = goalFailed, "Atrui stopped before it finished planning this goal. Send it again."
		}); err != nil {
			o.logf("could not close the unfinished plan of goal %s: %v", g.ID, err)
			continue
		}
		o.logf("goal %s was still being planned when the previous run stopped; it must be sent again", g.ID)
	}
	if open := o.openGoalCount(); open > 0 {
		o.logf("%s still being built: Atrui carries on from where it stopped", plural(open, "goal")+" "+map[bool]string{true: "is", false: "are"}[open == 1])
	}
}

func (o *orchestrator) openGoalCount() int {
	goals, err := newGoalLog(o.repo).list()
	if err != nil {
		return 0
	}
	n := 0
	for _, g := range goals {
		if g.open() {
			n++
		}
	}
	return n
}
