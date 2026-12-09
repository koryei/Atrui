package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/lessons"
	"github.com/koryei/atrui/internal/notify"
)

// A project that gets the quick check per task (quickgate.go) runs its whole
// test suite here instead: once per batch of merged tasks, on the stage branch,
// before anything is pushed or promoted. Several merges that land while a run is
// going are covered by the next single run, so the suite runs far less often
// than once per task, and never zero times before a push.

// verifyTimeout bounds one whole verification, including the search for a bad
// commit.
const verifyTimeout = 45 * time.Minute

// stageVerifier remembers what has been verified and whether a run is going.
type stageVerifier struct {
	mu       sync.Mutex
	running  bool
	pending  bool   // more commits landed since the current run began
	verified string // the last stage commit whose full suite passed
}

// requestVerify asks for the stage branch to be checked. At most one run goes at
// a time; a request made during a run makes it run once more afterwards.
func (o *orchestrator) requestVerify() {
	v := &o.verifier
	v.mu.Lock()
	v.pending = true
	if v.running {
		v.mu.Unlock()
		return
	}
	v.running = true
	v.mu.Unlock()
	// Joined by Run: a verification must not outlive the daemon.
	o.background.Add(1)
	go func() { defer o.background.Done(); o.verifyLoop() }()
}

func (o *orchestrator) verifyLoop() {
	v := &o.verifier
	for {
		v.mu.Lock()
		if !v.pending {
			v.running = false
			v.mu.Unlock()
			return
		}
		v.pending = false
		v.mu.Unlock()

		// Under the daemon's context: a verification can run 45 minutes, and
		// it must stop with the daemon rather than keep pushing to stage.
		parent := o.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, verifyTimeout)
		o.verifyOnce(ctx)
		cancel()
	}
}

// verifyOnce runs the full suite on the stage tip. If it passes the tip is
// pushed (and promoted when enough verified work has gathered); if it fails the
// commit that broke it is found, undone and sent back to its task.
func (o *orchestrator) verifyOnce(ctx context.Context) {
	tipOut, err := o.run(ctx, "git", "rev-parse", o.cfg.Stage)
	if err != nil {
		o.logf("could not read the %s branch to verify it: %v", o.cfg.Stage, err)
		return
	}
	tip := strings.TrimSpace(tipOut)
	if tip == "" || tip == o.verifier.verifiedSHA() {
		return
	}
	o.publish(bus.EventStageVerifying, "", "Running the project's full tests on "+o.cfg.Stage, map[string]any{"sha": tip})
	output, err := o.fullSuiteAt(ctx, tip)
	if err == nil {
		o.stageVerified(ctx, tip)
		return
	}
	if ctx.Err() != nil {
		o.logf("the full tests on %s did not finish: %v", o.cfg.Stage, ctx.Err())
		return
	}
	o.isolateFailure(ctx, tip, output)
}

func (v *stageVerifier) verifiedSHA() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.verified
}

func (v *stageVerifier) setVerified(sha string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.verified = sha
}

// stageVerified pushes exactly the commit that passed (later commits are not
// part of it) and promotes when enough have gathered.
func (o *orchestrator) stageVerified(ctx context.Context, sha string) {
	o.verifier.setVerified(sha)
	o.publish(bus.EventStageVerified, "", "The project's full tests passed on "+o.cfg.Stage, map[string]any{"sha": sha})
	o.stage.mu.Lock()
	defer o.stage.mu.Unlock()
	if o.cfg.Remote != "" {
		if _, err := o.run(ctx, "git", "push", o.cfg.Remote, sha+":refs/heads/"+o.cfg.Stage); err != nil {
			o.logf("could not push %s: %v%s", o.cfg.Stage, err, pushHint(err))
		} else {
			o.publish(bus.EventStagePushed, "", "pushed "+o.cfg.Stage, nil)
		}
	}
	if o.cfg.PromoteEvery > 0 && o.stage.greens >= o.cfg.PromoteEvery {
		if o.promote(ctx) {
			o.stage.greens = 0
		}
	}
}

// fullSuiteAt runs the project's whole test command on one commit.
func (o *orchestrator) fullSuiteAt(ctx context.Context, sha string) (string, error) {
	if o.cfg.FullSuite != nil {
		return o.cfg.FullSuite(ctx, sha)
	}
	release, err := o.testGate.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	o.verifyDirMu.Lock()
	defer o.verifyDirMu.Unlock()
	dir, err := o.verifyCheckout(ctx, sha)
	if err != nil {
		return "", err
	}
	for _, command := range []string{o.cfg.FullSetup, o.cfg.FullCheck} {
		if command == "" {
			continue
		}
		if out, err := runShellIn(ctx, dir, command); err != nil {
			return out, err
		}
	}
	return "", nil
}

// verifyCheckout puts a private checkout of the project on sha and returns its
// folder. The checkout is kept between runs, so the project's installed
// dependencies stay warm and only what changed is installed again.
func (o *orchestrator) verifyCheckout(ctx context.Context, sha string) (string, error) {
	dir := filepath.Join(o.repo, stateDirName, "verify")
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if _, err := o.run(ctx, "git", "worktree", "prune"); err != nil {
			return "", err
		}
		if _, err := o.run(ctx, "git", "worktree", "add", "--detach", "--force", dir, sha); err != nil {
			return "", err
		}
		return dir, nil
	}
	// The checkout is Atrui's own and holds no one's work, so it is moved
	// to the commit without asking.
	if out, err := execRunner(ctx, dir, "git", "checkout", "--detach", "--force", sha); err != nil {
		return "", fmt.Errorf("%w: %s", err, out)
	}
	return dir, nil
}

// runShellIn runs a shell command in dir and returns what it printed.
func runShellIn(ctx context.Context, dir, command string) (string, error) {
	cmd := exec.CommandContext(ctx, shellName(), shellArgs(command)...)
	cmd.Dir = dir
	cmd.Env = scrubbedEnv("CGO_ENABLED=0")
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w", command, err)
	}
	return string(out), nil
}

// isolateFailure finds the first commit, among those not yet verified, after
// which the full suite fails; undoes it on stage; and sends its task back with
// the reason. Commits that were fine stay.
func (o *orchestrator) isolateFailure(ctx context.Context, tip, output string) {
	listOut, err := o.run(ctx, "git", "rev-list", "--first-parent", "--reverse", o.rangeStart(ctx)+".."+tip)
	commits := strings.Fields(listOut)
	if err != nil || len(commits) == 0 {
		o.logf("the full tests fail on %s but the bad commit could not be found: %v", o.cfg.Stage, err)
		o.alertStage(0, "", "The project's full tests fail on "+o.cfg.Stage+". Nothing was pushed.")
		return
	}
	culprit, culpritOutput := o.firstBadCommit(ctx, commits, output)
	if culprit == "" {
		return
	}
	o.sendBack(ctx, culprit, culpritOutput)
}

// rangeStart is where the unverified commits begin: the last verified commit,
// or the project's trunk when nothing has been verified yet.
func (o *orchestrator) rangeStart(ctx context.Context) string {
	if sha := o.verifier.verifiedSHA(); sha != "" {
		return sha
	}
	return o.baseBranch(ctx)
}

// firstBadCommit searches commits (oldest first, the last of which is known to
// fail with tipOutput) for the first one that fails, by halving the range, so
// a batch of N merges costs about log2(N) extra runs.
func (o *orchestrator) firstBadCommit(ctx context.Context, commits []string, tipOutput string) (sha, output string) {
	low, high := 0, len(commits)-1
	failing := tipOutput
	for low < high {
		mid := (low + high) / 2
		out, err := o.fullSuiteAt(ctx, commits[mid])
		switch {
		case ctx.Err() != nil:
			o.logf("the search for the commit that broke %s did not finish", o.cfg.Stage)
			return "", ""
		case err != nil:
			high, failing = mid, out
		default:
			low = mid + 1
		}
	}
	return commits[low], failing
}

// sendBack undoes one commit on stage, tells the person, remembers the lesson
// and puts the commit's task back on the queue.
func (o *orchestrator) sendBack(ctx context.Context, sha, output string) {
	subject, _ := o.run(ctx, "git", "log", "-1", "--format=%s", sha)
	trailer, _ := o.run(ctx, "git", "log", "-1", "--format=%(trailers:key=Atrui-Ticket,valueonly)", sha)
	subject, ticketID := strings.TrimSpace(subject), strings.TrimSpace(trailer)
	for _, t := range o.ticketList() {
		if t.ID == ticketID && t.Title != "" {
			subject = t.Title // the task's own name reads better than its commit line
		}
	}
	reason := blackboard.TellingLine(output)
	if reason == "" {
		reason = "the full tests failed"
	}

	_, err := o.board.RevertCommits(ctx, blackboard.RevertRequest{
		Branch: o.cfg.Stage, Commits: []string{sha}, Subject: "revert: " + subject,
		Body: "It passed its quick check but made the project's full tests fail: " + reason,
	})
	if errors.Is(err, blackboard.ErrCannotRevert) || err != nil {
		o.logf("%s fails the full tests but could not be undone: %v", shortSHA(sha), err)
		o.alertStage(0, ticketID, fmt.Sprintf("%q made the project's full tests fail and could not be undone cleanly. Nothing was pushed.\n\n%s", subject, reason))
		return
	}
	o.logf("%s failed the full tests (%s); undone on %s", shortSHA(sha), reason, o.cfg.Stage)
	o.publish(bus.EventStageReverted, ticketID, "Undid “"+subject+"”: it made the full tests fail", map[string]any{"sha": sha, "reason": reason})
	o.learnFromStage(subject, reason)
	if ticketID != "" {
		o.sendTaskBack(ticketID, "its work passed the quick check but made the project's full tests fail: "+reason)
	}
	o.alertStage(0, ticketID, fmt.Sprintf("%q was undone on %s: it passed its quick check but made the project's full tests fail (%s). Its task was put back on the queue.", subject, o.cfg.Stage, reason))
	o.requestVerify() // stage has a new tip
}

func (o *orchestrator) alertStage(_ int, ticketID, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
	defer cancel()
	if _, err := o.notifier.AlertHuman(ctx, notify.Alert{Kind: notify.KindTicketFailed, TicketID: ticketID, Message: message}); err != nil {
		o.logf("could not send the alert about %s: %v", o.cfg.Stage, err)
	}
}

// learnFromStage writes the failure into the project's lessons: a change that
// looks fine by itself but breaks something elsewhere.
func (o *orchestrator) learnFromStage(task, reason string) {
	store := o.lessonStore()
	if store == nil {
		return
	}
	what := shorten(longToken.ReplaceAllString(fmt.Sprintf("A task like %q passed its own quick check but made other tests fail: %s", task, reason), "[hidden]"), 300)
	err := store.Record(lessons.Lesson{Kind: "full_suite", Signature: "full suite: " + blackboard.SignatureOfNote(reason), Task: task, What: what})
	if err != nil {
		o.logf("could not save a lesson: %v", err)
	}
}

// sendTaskBack puts a task whose work was undone back on the queue. The try it
// used still counts, so a task that keeps breaking the full tests is stopped
// after its last try like any other, instead of looping at the owner's expense.
func (o *orchestrator) sendTaskBack(ticketID, note string) {
	status := blackboard.StatusTodo
	if o.attemptsOf(ticketID) >= blackboard.MaxAttempts {
		status = blackboard.StatusBlocked
		note = "blocked after " + fmt.Sprint(blackboard.MaxAttempts) + " tries: " + note
	}
	if err := o.board.MarkStatus(ticketID, status, shorten(note, maxNoteLength)); err != nil {
		o.logf("ticket %s: could not update it after its work was undone: %v", ticketID, err)
	}
}
