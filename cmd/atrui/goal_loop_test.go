package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
)

// loopGoal is a goal whose first wave has finished: one task per title is done
// and the goal is waiting to be audited. Builds and tests are stand-ins that
// pass, so each test only decides what the reviewer says.
func loopGoal(t *testing.T, titles ...string) *swarmFixture {
	t.Helper()
	f := newAccountSwarm(t)
	f.o.repo = f.repo
	f.o.cfg.QARun = func(_ context.Context, sha string) (qaChecks, error) {
		return qaChecks{SHA: sha, BuildRan: true, BuildOK: true, TestsRan: true, TestsOK: true}, nil
	}
	for i, title := range titles {
		tk := scopedTicket("T-" + string(rune('1'+i)))
		tk.Title, tk.Thread, tk.Wave = title, "g1", 1
		must(t, f.o.board.AddTicket(tk))
		must(t, f.o.board.MarkStatus(tk.ID, blackboard.StatusDone, "merged"))
	}
	must(t, newGoalLog(f.repo).append(goalRecord{
		ID: "g1", Title: "Build a shop", Text: "Build a shop with a cart", State: goalPlanned,
		Tasks: len(titles), Wave: 1, Phase: phaseBuilding,
	}))
	return f
}

// reviewer scripts the answers: audit and qa questions are told apart by the
// instructions each carries.
func reviewer(f *swarmFixture, audit, qa string) {
	f.agent.ask = func(q harness.Question) (harness.Answer, error) {
		if strings.Contains(q.Context, "You review a goal") {
			return harness.Answer{Text: audit}, nil
		}
		return harness.Answer{Text: qa}, nil
	}
}

func goalNow(t *testing.T, f *swarmFixture) goalRecord {
	t.Helper()
	rec, ok := newGoalLog(f.repo).find("g1")
	if !ok {
		t.Fatal("the goal is gone")
	}
	return rec
}

func advance(f *swarmFixture) { f.o.advanceGoal(context.Background(), "g1") }

func ticketsOfWave(f *swarmFixture, wave int) []blackboard.Ticket {
	var out []blackboard.Ticket
	for _, tk := range f.o.threadTickets("g1") {
		if tk.Wave == wave {
			out = append(out, tk)
		}
	}
	return out
}

func TestAnAuditThatFindsGapsStartsTheNextWave(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	reviewer(f, "VERDICT: GAPS\nNEW_TICKET: Wire the cart into the product list | cart.go,list.go", "VERDICT: PASS")

	advance(f)

	rec := goalNow(t, f)
	if rec.Wave != 2 || rec.Phase != phaseBuilding || !rec.Completed.IsZero() {
		t.Fatalf("goal = wave %d, phase %q, completed %v; want wave 2 building", rec.Wave, rec.Phase, rec.Completed)
	}
	next := ticketsOfWave(f, 2)
	if len(next) != 1 || next[0].Status != blackboard.StatusTodo || next[0].Thread != "g1" {
		t.Fatalf("wave 2 tasks = %+v", next)
	}
	if !strings.Contains(next[0].Description, "wave 2") || !strings.Contains(next[0].Description, "Build a shop with a cart") {
		t.Errorf("the task does not say why it exists or carry the goal: %q", next[0].Description)
	}
	if len(f.agent.questions) != 1 {
		t.Errorf("asked %d questions, want only the audit", len(f.agent.questions))
	}
	q := f.agent.questions[0]
	if q.MaxCostUSD != reviewCapUSD || !strings.Contains(q.Model, "brain") {
		t.Errorf("the audit ran on %q with a $%v cap, want the strong tier with $%v", q.Model, q.MaxCostUSD, reviewCapUSD)
	}
	if !strings.Contains(q.Text, "Build a shop with a cart") || !strings.Contains(q.Text, "Add the product list") {
		t.Errorf("the audit was not told the goal and what was done: %q", q.Text)
	}
}

func TestAGoalIsOnlyDoneAfterTheAuditAndTheFinalCheck(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: PASS")

	advance(f)

	rec := goalNow(t, f)
	if rec.Completed.IsZero() || rec.Phase != phaseVerified {
		t.Fatalf("goal = phase %q, completed %v; want verified", rec.Phase, rec.Completed)
	}
	if len(f.agent.questions) != 2 {
		t.Errorf("asked %d questions, want the audit and the final check", len(f.agent.questions))
	}
}

func TestTheFinalCheckCanSendAGoalBackToWork(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: FAIL\nNEW_TICKET: Fix: show the cart on the shop page | shop.tsx")

	advance(f)

	rec := goalNow(t, f)
	if !rec.Completed.IsZero() || rec.Wave != 2 || rec.Phase != phaseBuilding {
		t.Fatalf("the goal finished or did not continue: %+v", rec)
	}
	if next := ticketsOfWave(f, 2); len(next) != 1 || !strings.HasPrefix(next[0].Title, "Fix:") {
		t.Errorf("wave 2 = %+v, want one fix task", next)
	}
}

func TestAFailingBuildBecomesFixTasksNotAShippedGoal(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	f.o.cfg.QARun = func(_ context.Context, sha string) (qaChecks, error) {
		return qaChecks{SHA: sha, BuildRan: true, BuildOutput: "cart.go:4: undefined: Cart"}, nil
	}
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: FAIL\nNEW_TICKET: Fix: define Cart in cart.go | cart.go")

	advance(f)

	if rec := goalNow(t, f); !rec.Completed.IsZero() || rec.Wave != 2 {
		t.Fatalf("a goal whose build fails must go on: %+v", rec)
	}
	if len(f.agent.questions) != 1 || !strings.Contains(f.agent.questions[0].Text, "undefined: Cart") {
		t.Errorf("the reviewer was not shown the build failure: %+v", f.agent.questions)
	}
}

func TestLeftoverPlaceholdersBlockTheGoalEvenWithoutAReviewer(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	git(t, f.repo, "config", "user.email", "t@example.com")
	write(t, f.repo, "list.go", "package shop\n\n// TODO: show prices\nfunc List() {}\n")
	git(t, f.repo, "add", "list.go")
	git(t, f.repo, "commit", "-q", "-m", "feat: add the list", "-m", "Atrui-Ticket: T-1")
	f.agent.ask = nil // no provider can be asked

	advance(f)

	rec := goalNow(t, f)
	next := ticketsOfWave(f, 2)
	if !rec.Completed.IsZero() || len(next) != 1 || !strings.HasPrefix(next[0].Title, "Fix: finish list.go") {
		t.Fatalf("goal = %+v, wave 2 = %+v; want a task to finish list.go", rec, next)
	}
}

func TestACleanGoalWithNoReviewerIsFinishedByItsChecks(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	f.agent.ask = nil

	advance(f)

	if rec := goalNow(t, f); rec.Phase != phaseVerified || rec.Completed.IsZero() {
		t.Fatalf("goal = %+v, want verified", rec)
	}
}

func TestAWaveInProgressIsLeftAlone(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	waiting := scopedTicket("T-9")
	waiting.Thread = "g1"
	must(t, f.o.board.AddTicket(waiting))
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: PASS")

	advance(f)

	if len(f.agent.questions) != 0 || goalNow(t, f).Phase != phaseBuilding {
		t.Fatal("the goal was audited while a task still waited")
	}
}

func TestAProviderThatCannotAnswerPausesTheGoalAndItResumesByItself(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	f.agent.ask = func(harness.Question) (harness.Answer, error) { return harness.Answer{}, errors.New("rate limited") }

	advance(f)

	rec := goalNow(t, f)
	if rec.Phase != phasePaused || rec.PhaseNote == "" || !rec.Completed.IsZero() {
		t.Fatalf("goal = %+v, want paused with a reason", rec)
	}
	before := len(f.agent.questions)
	advance(f) // still resting: no new question
	if len(f.agent.questions) != before {
		t.Error("a resting goal asked again at once")
	}

	reviewer(f, "VERDICT: COMPLETE", "VERDICT: PASS")
	f.o.loop.rest("g1", time.Time{}) // the rest is over
	advance(f)
	if rec := goalNow(t, f); rec.Phase != phaseVerified {
		t.Fatalf("after the rest the goal is %+v, want verified", rec)
	}
}

func TestAnUnreadableVerdictThreeTimesStopsTheGoal(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	reviewer(f, "I think it is mostly fine.", "VERDICT: PASS")
	for i := 0; i < 3; i++ {
		f.o.loop.rest("g1", time.Time{})
		advance(f)
	}
	if rec := goalNow(t, f); rec.Phase != phaseStalled {
		t.Fatalf("goal = %+v, want stalled", rec)
	}
	if len(f.notifier.alerts) != 1 {
		t.Errorf("alerts = %d, want one to tell a person", len(f.notifier.alerts))
	}
}

func TestAWaveThatBuildsNothingStopsTheGoal(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	reviewer(f, "VERDICT: GAPS\nNEW_TICKET: Wire the cart | cart.go", "VERDICT: PASS")
	advance(f)
	for _, tk := range ticketsOfWave(f, 2) {
		must(t, f.o.board.MarkStatus(tk.ID, blackboard.StatusBlocked, "gave up"))
	}

	advance(f)

	rec := goalNow(t, f)
	if rec.Phase != phaseStalled || !strings.Contains(rec.PhaseNote, "built nothing") {
		t.Fatalf("goal = %+v, want stalled because wave 2 built nothing", rec)
	}
}

func TestTheSameTasksAgainStopTheGoalInsteadOfLooping(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	asked := []blackboard.Ticket{{Title: "Wire the cart", FileScope: []string{"cart.go"}}}
	rec := goalNow(t, f)
	f.o.queueWave(rec, f.o.threadTickets("g1"), asked, ticketDefaults{}, "the audit found gaps")
	rec = goalNow(t, f)
	if rec.Wave != 2 {
		t.Fatalf("setup: wave = %d", rec.Wave)
	}

	f.o.queueWave(rec, f.o.threadTickets("g1"), asked, ticketDefaults{}, "the audit found gaps")

	if rec = goalNow(t, f); rec.Phase != phaseStalled || !strings.Contains(rec.PhaseNote, "keep coming back") {
		t.Fatalf("goal = %+v, want stalled for repeating itself", rec)
	}
}

func TestTheWaveLimitStopsTheGoal(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	f.o.cfg.MaxWaves = 1
	reviewer(f, "VERDICT: GAPS\nNEW_TICKET: Wire the cart | cart.go", "VERDICT: PASS")

	advance(f)

	if rec := goalNow(t, f); rec.Phase != phaseStalled || !strings.Contains(rec.PhaseNote, "limit of 1 waves") {
		t.Fatalf("goal = %+v, want stalled at the wave limit", rec)
	}
}

// A restart loses only memory. The goal's wave, phase and tasks are on disk, so
// a brand-new orchestrator over the same folder carries the goal on.
func TestARestartCarriesAnOpenGoalOn(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	must(t, newGoalLog(f.repo).append(goalRecord{ID: "g0", Title: "Half planned", State: goalPlanning}))
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: PASS")
	f.o.loop = goalLoopState{} // everything the daemon remembered in memory is gone

	f.o.recoverGoals()
	advance(f)

	if rec := goalNow(t, f); rec.Phase != phaseVerified {
		t.Fatalf("the open goal did not carry on: %+v", rec)
	}
	if old, _ := newGoalLog(f.repo).find("g0"); old.State != goalFailed || !strings.Contains(old.Error, "Send it again") {
		t.Errorf("a goal lost while planning should be closed with a sentence: %+v", old)
	}
}

func TestTheBackgroundLoopAdvancesOpenGoals(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: PASS")
	f.o.cfg.GoalLoopInterval = 5 * time.Millisecond
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	go f.o.goalLoop(ctx)

	waitFor(t, "the loop to finish the goal", func() bool { return !goalNow(t, f).Completed.IsZero() })
}

func TestAMilestoneWaitsForGoalsStillInTheLoop(t *testing.T) {
	f := loopGoal(t, "Add the product list")
	if !f.o.goalsOpen() {
		t.Fatal("a goal in wave 1 should count as open")
	}
	reviewer(f, "VERDICT: COMPLETE", "VERDICT: PASS")
	advance(f)
	if f.o.goalsOpen() {
		t.Fatal("a verified goal should not count as open")
	}
}

func TestGoalLogCanonicalizesConcurrentAppendsAndCompactsOnUpdate(t *testing.T) {
	dir := t.TempDir()
	g1 := newGoalLog(dir)
	g2 := newGoalLog(filepath.Join(dir, ".", "sub", ".."))
	if g1 != g2 {
		t.Fatal("newGoalLog with equivalent relative paths returned different instances")
	}
	if err := g1.append(goalRecord{ID: "g-base", Title: "Base", Created: time.Now(), State: goalPlanned}); err != nil {
		t.Fatal(err)
	}

	const n = 20
	errs := make(chan error, n*2)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			err := g1.append(goalRecord{
				ID:      fmt.Sprintf("g-%d", idx),
				Title:   fmt.Sprintf("Goal %d", idx),
				Created: time.Now().Add(time.Duration(idx) * time.Millisecond),
				State:   goalPlanned,
			})
			if err != nil {
				errs <- err
			}
		}(i)
		go func(idx int) {
			defer wg.Done()
			_, err := g2.update("g-base", func(r *goalRecord) {
				r.Tasks++
				r.PhaseNote = fmt.Sprintf("step %d", idx)
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	goals, err := g1.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != n+1 {
		t.Fatalf("got %d goals, want %d", len(goals), n+1)
	}
	base, ok := g1.find("g-base")
	if !ok || base.Tasks != n {
		t.Fatalf("g-base = %+v (ok=%v), want Tasks=%d", base, ok, n)
	}
	// Compacted file should hold one line per distinct goal.
	if _, err := g1.update("g-base", func(r *goalRecord) { r.Phase = phaseVerified }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(g1.path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != n+1 {
		t.Errorf("goals.jsonl has %d lines after compaction, want %d", len(lines), n+1)
	}
}

func TestGoalLoopStateEvictsFinishedGoals(t *testing.T) {
	f := loopGoal(t, "Add profile")
	rec, _ := newGoalLog(f.repo).find("g1")
	f.o.waitGoal(rec, "temporary outage")
	if _, ok := f.o.loop.retryAt["g1"]; !ok {
		t.Fatal("expected g1 in retryAt while paused")
	}
	f.o.verifyGoal(rec)
	if _, ok := f.o.loop.retryAt["g1"]; ok {
		t.Error("expected g1 to be evicted from retryAt after verifyGoal")
	}

	f.o.loop.rest("g-cancelled", time.Now().Add(time.Minute))
	f.o.loop.prune(map[string]bool{})
	if len(f.o.loop.retryAt) != 0 {
		t.Errorf("retryAt = %v, want empty after prune", f.o.loop.retryAt)
	}
}
