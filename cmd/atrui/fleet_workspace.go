package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

// What the workspace needs from the fleet beyond plain status: goals typed by a
// person, threads built from them, a feed of what happened, and the change a
// commit made. The terminal view and the web page both use these.

const (
	// activityLimit is how many lines of the feed are sent to a screen.
	activityLimit = 40
	// planTimeout bounds how long the planner may take to cut a goal up.
	planTimeout = 3 * time.Minute
)

// workspaceStatus adds threads, the feed and providers to a status.
func (sw *fleet) workspaceStatus(status *web.Status) {
	titles := map[string]map[string]string{} // project -> ticket id -> title
	commits := map[string]map[string]string{}
	for _, r := range sw.runs {
		tickets := r.orch.ticketList()
		titles[r.name] = map[string]string{}
		for _, t := range tickets {
			titles[r.name][t.ID] = t.Title
		}
		commits[r.name] = sw.mergedCommits(r.name)
		goals, _ := newGoalLog(r.dir).list()
		threads := buildThreads(r.name, goals, tickets, commits[r.name])
		markControls(threads, r.orch.cfg.Stage != "")
		status.Threads = append(status.Threads, threads...)
	}
	sw.markReplayable(status.Threads)
	status.Activity = sw.activity(titles)
	status.Providers = providerViews(sw.primary.pool.ListAccounts(), sw.primary.pool.ListSeats())
}

// mergedCommits maps each finished task of a project to its commit.
func (sw *fleet) mergedCommits(project string) map[string]string {
	events, err := sw.bus.Query(bus.Filter{Types: []string{bus.EventTicketMerged}, Project: project, Limit: 1000})
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, ev := range events { // newest first, so the newest commit of a task wins
		if _, seen := out[ev.Ticket]; !seen {
			out[ev.Ticket] = shortSHA(dataString(ev, "sha"))
		}
	}
	return out
}

func (sw *fleet) activity(titles map[string]map[string]string) []web.ActivityView {
	events, err := sw.bus.Query(bus.Filter{Limit: activityLimit * 3})
	if err != nil {
		return nil
	}
	var feed []web.ActivityView
	for _, ev := range events {
		line, ok := describeEvent(ev, func(ticket string) string { return titles[ev.Project][ticket] })
		if !ok {
			continue
		}
		feed = append(feed, line)
		if len(feed) == activityLimit {
			break
		}
	}
	return feed
}

// SubmitGoal makes the fleet a web.Actions: it accepts a goal typed in the
// browser and returns at once; planning goes on in the background.
// The text may begin with @project to pick the project, as on the terminal.
func (sw *fleet) SubmitGoal(_ context.Context, text, by string) error {
	project, text := sw.splitProject(text)
	_, err := sw.startGoal(project, text, by)
	return err
}

// DispatchGoal is SubmitGoal for callers (Remy.plus) that need to know which
// goal their request became, so they can ask about it later.
func (sw *fleet) DispatchGoal(_ context.Context, text, by string) (web.DispatchedGoal, error) {
	project, text := sw.splitProject(text)
	started, err := sw.startGoal(project, text, by)
	if err != nil {
		return web.DispatchedGoal{}, err
	}
	return web.DispatchedGoal{ID: started.rec.ID, Project: started.project, Title: started.rec.Title}, nil
}

// startedGoal is a goal that was accepted, and the project it went to.
type startedGoal struct {
	rec     goalRecord
	project string
}

// startGoal records a goal for a project (the first one when project is empty)
// and has the planner cut it into tasks in the background.
func (sw *fleet) startGoal(project, text, by string) (startedGoal, error) {
	text, pin := extractGoalTier(strings.TrimSpace(text))
	if text == "" {
		return startedGoal{}, errors.New("write what you want built")
	}
	run, err := sw.projectFor(project)
	if err != nil {
		return startedGoal{}, err
	}
	// Every task must pass the project's tests before it is merged. If this
	// computer cannot run them, say so now, before any paid run is started.
	if err := checkProjectTools(run.dir); err != nil {
		return startedGoal{}, err
	}
	// Files named with @ are read now, so a typo is reported straight away.
	// Web links are read in the background while the goal is planned.
	reader := newReferenceReader(run.dir)
	files, err := reader.files(text)
	if err != nil {
		return startedGoal{}, err
	}
	if len(sw.primary.pool.ListAccounts()) == 0 {
		return startedGoal{}, errors.New("planning a goal needs a pay-per-use provider (AgentRun, an API key or a gateway). Connect one with: atrui connect")
	}

	rec := goalRecord{ID: newGoalID(time.Now()), Title: goalTitle(text), By: by, Created: time.Now(), State: goalPlanning, Text: shorten(text, maxGoalText), Tier: string(pin)}
	log := newGoalLog(run.dir)
	if err := log.append(rec); err != nil {
		return startedGoal{}, fmt.Errorf("could not save your goal: %w", err)
	}
	planning := map[string]any{"thread": rec.ID}
	if by != "" && by != sw.owner() {
		planning["by"] = by // the feed names a goal's author when it is not the owner
	}
	run.orch.publish(eventGoalPlanning, "", rec.Title, planning)

	go sw.plan(run, log, rec, text, reader, files)
	return startedGoal{rec: rec, project: run.name}, nil
}

// plan cuts one goal into tasks and records how it went.
func (sw *fleet) plan(run *projectRun, log *goalLog, rec goalRecord, text string, reader *referenceReader, files []reference) {
	parent := sw.ctx
	if parent == nil {
		parent = context.Background()
	}
	// The project's tests are checked before the planner is asked anything, so
	// a goal on a project whose tests already fail costs nothing: no task is
	// queued and no planning run is paid for. Reading the attached links is
	// free, so it runs alongside the check rather than after it.
	//
	// A commit whose tests already passed is recognised by the memo, which is
	// what keeps the check from running again for every goal of the same
	// project.
	baseline := make(chan *baselineError, 1)
	go func() { baseline <- sw.checkBaseline(parent, run, rec.ID) }()

	ctx, cancel := context.WithTimeout(parent, planTimeout)
	defer cancel()

	refs := append(files, reader.links(ctx, text)...)
	sw.announceReferences(run, rec.ID, refs)

	if failure := <-baseline; failure != nil {
		rec.State, rec.Error = goalFailed, failure.Message
		run.orch.logf("goal %s was not started: %s", rec.ID, failure.Message)
		run.orch.publish(eventGoalFailed, "", rec.Error, map[string]any{"thread": rec.ID, "detail": failure.Detail})
		// The two ways out are kept, so the screen and the chat can offer them
		// as a choice instead of telling a person to edit a file by hand.
		sw.recoveries.remember(recoveryOffer{
			Goal: rec.ID, Text: text, Project: run.name, Dir: run.dir,
			Message: failure.Message, Detail: failure.Detail,
			TestCmd: projectCheck(run.dir), BuildCmd: buildCheck(run.dir),
		})
		sw.saveGoal(run, log, rec)
		return
	}

	question, defaults := planningInput(ctx, run, text, refs)
	if section := run.orch.lessonsFor(text); section != "" {
		// What went wrong before steers the plan away from the same trap.
		question += "\n" + section
	}

	tasks, err := run.orch.planGoal(ctx, rec.ID, question, defaults)
	var ids []string
	if err == nil {
		for i := range tasks {
			tasks[i].Wave = 1
			tasks[i].Tier = rec.Tier
		}
		ids = queueTasks(run.orch, tasks, sw.gateFor(rec.ID))
	}
	switch {
	case err != nil:
		rec.State, rec.Error = goalFailed, plainPlanError(err)
		// The friendly sentence hides what really went wrong, so the raw error
		// is kept in the log and in the event's details.
		run.orch.logf("goal %s could not be planned: %v", rec.ID, err)
		run.orch.publish(eventGoalFailed, "", rec.Error, map[string]any{"thread": rec.ID, "detail": err.Error()})
	case len(ids) == 0:
		rec.State, rec.Error = goalFailed, "The planner did not suggest any tasks. Try describing the goal in a little more detail."
		run.orch.publish(eventGoalFailed, "", rec.Error, map[string]any{"thread": rec.ID})
	default:
		// From here the goal is run in waves: build, audit, build again, check.
		rec.State, rec.Tasks = goalPlanned, len(ids)
		rec.Wave, rec.Phase, rec.LastWave = 1, phaseBuilding, waveFingerprint(tasks)
		run.orch.publish(eventGoalPlanned, "", rec.Title, map[string]any{"thread": rec.ID, "tasks": len(ids)})
	}
	sw.saveGoal(run, log, rec)
}

// saveGoal records how a goal went, and says so when it cannot. The record it
// was given was read before planning began, which takes minutes: checks or even
// a cancel can have been written since. So only the fields this pass decided
// are written over the newest version, never the whole old copy.
func (sw *fleet) saveGoal(run *projectRun, log *goalLog, rec goalRecord) {
	_, err := log.update(rec.ID, func(r *goalRecord) {
		if r.Phase == phaseCancelled {
			return // a person stopped it; the plan's outcome has no say
		}
		r.State, r.Error = rec.State, rec.Error
		r.Tasks, r.Wave, r.Phase, r.LastWave = rec.Tasks, rec.Wave, rec.Phase, rec.LastWave
		r.Tier = rec.Tier
	})
	if err != nil {
		run.orch.logf("could not save goal %s: %v", rec.ID, err)
	}
}

// queueTasks puts a plan's tasks on the board and returns their ids. A task
// that cannot be added is logged and left out; the rest still go on.
//
// gate, when set, is the command every task of this goal must pass instead of
// the project's usual check. It is used while a repair goal fixes tests that
// are already broken, because those tests cannot be the gate for the work that
// fixes them.
func queueTasks(o *orchestrator, tasks []blackboard.Ticket, gate string) []string {
	var ids []string
	for _, t := range tasks {
		switch {
		case gate != "":
			t.AcceptanceCmd = gate
		case o.cfg.FullCheck != "":
			// The whole suite runs on stage before anything is pushed, so each
			// task only needs the tests near its own files.
			if quick := quickCheckFor(o.repo, t.FileScope); quick != "" {
				t.AcceptanceCmd = quick
			}
		}
		if err := o.board.AddTicket(t); err != nil {
			o.logf("could not queue task %s: %v", t.ID, err)
			continue
		}
		ids = append(ids, t.ID)
	}
	return ids
}

// checkBaseline runs the project's tests once on the code as it stands, before
// the planner (a paid run) is asked anything. It returns nil when they pass,
// or when the project has no tests Atrui can run. A commit whose tests already
// passed is not tested again.
func (sw *fleet) checkBaseline(ctx context.Context, run *projectRun, thread string) *baselineError {
	command := projectCheck(run.dir)
	if command == "" {
		return nil
	}
	head, _ := run.orch.run(ctx, "git", "rev-parse", "HEAD")
	head = strings.TrimSpace(head)
	if run.baseline.seen(head) {
		return nil
	}
	message := "Checking that the project's tests pass before starting (this can take a few minutes)"
	if refused := customCheckRefusal(run.dir); refused != "" {
		// The person expected their own command to be used, so why it is not
		// belongs here, where the check is announced.
		message += " " + refused
	}
	run.orch.publish(eventGoalCheck, "", message, map[string]any{"thread": thread})
	if failure := runBaseline(ctx, run.dir, command); failure != nil {
		return failure
	}
	run.baseline.remember(head)
	return nil
}

// plainPlanError turns a planning failure into one sentence a person can act
// on, without the technical wrapper.
func plainPlanError(err error) string {
	switch msg := err.Error(); {
	case strings.Contains(msg, "no orchestrator account is free"):
		return "Every provider is busy or resting right now. Try again in a minute."
	case strings.Contains(msg, "resting"):
		return "The provider is resting after a rate limit. Try again in a minute."
	case errors.Is(err, context.DeadlineExceeded):
		return "Planning took too long. Try again."
	}
	return "The planner could not answer. Run `atrui doctor` to see exactly what your provider said, or `atrui connect` to change it."
}

func (sw *fleet) projectFor(name string) (*projectRun, error) {
	if len(sw.runs) == 0 {
		return nil, errors.New("no project is running")
	}
	if name == "" {
		return sw.runs[0], nil
	}
	return sw.runByName(name)
}

var diffCommit = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// Diff shows what a commit changed. The commit may be in any project.
func (sw *fleet) Diff(ctx context.Context, sha string) (string, error) {
	if !diffCommit.MatchString(sha) {
		return "", errors.New("not a commit id")
	}
	var lastErr error
	for _, r := range sw.runs {
		out, err := execRunner(ctx, r.dir, "git", "show", "--no-color", "--stat", "--patch", "--format=%s%n%an, %ar%n", sha)
		if err == nil {
			return out, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no project is running")
	}
	return "", lastErr
}

// announceReferences tells the feed what was attached, so the person can see
// their @files and links were picked up (or that a link could not be opened).
func (sw *fleet) announceReferences(run *projectRun, thread string, refs []reference) {
	var read []string
	for _, ref := range refs {
		if ref.Problem != "" {
			run.orch.publish(eventGoalReference, "", ref.Label+" could not be opened ("+ref.Problem+"), so it was left out", map[string]any{"thread": thread, "problem": true})
			continue
		}
		read = append(read, ref.Label)
	}
	if len(read) > 0 {
		run.orch.publish(eventGoalReference, "", "Read "+strings.Join(read, ", "), map[string]any{"thread": thread})
	}
}

// Room for attached material: in what the planner reads, and in what each
// task carries along.
const (
	planReferenceBytes = 40 << 10
	taskReferenceBytes = 8 << 10
	// projectFilesShown is how many of the project's real paths the planner is
	// given. It is generous on purpose: a planner that cannot see the file it
	// should change invents a path, and a task whose files do not exist writes
	// nothing. Four hundred paths is a few thousand tokens and covers the
	// folders a goal usually touches.
	projectFilesShown = 400
)

// planningInput builds what the planner reads (the goal, the project's files,
// the attached material) and what every planned task starts with.
func planningInput(ctx context.Context, run *projectRun, goal string, refs []reference) (string, ticketDefaults) {
	var b strings.Builder
	b.WriteString("Goal: " + goal + "\n")
	if listing, err := run.orch.run(ctx, "git", "ls-files"); err == nil {
		if section := fileListForPlanner(listing); section != "" {
			b.WriteString(section)
		}
	}
	if len(refs) > 0 {
		b.WriteString("\nAttached reference material:\n" + describeReferences(refs, planReferenceBytes))
	}

	description := "The goal this task belongs to: " + goal
	if len(refs) > 0 {
		description += "\n\nReference material the person attached:\n" + describeReferences(refs, taskReferenceBytes)
	}
	return b.String(), ticketDefaults{Description: description, AcceptanceCmd: projectCheck(run.dir)}
}

// fileListForPlanner turns `git ls-files` output into the section of the
// planner's question that lists the project's real paths, or "" when the
// project has no files yet.
//
// The list is capped at projectFilesShown so a huge repository cannot crowd out
// the goal itself, and the cap is stated rather than hidden: a planner that
// knows the list is partial will reuse a path it can see instead of inventing
// one it cannot.
func fileListForPlanner(listing string) string {
	trimmed := strings.TrimSpace(listing)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	total := len(lines)
	if total > projectFilesShown {
		lines = append(lines[:projectFilesShown], fmt.Sprintf("… and %d more files", total-projectFilesShown))
	}
	return "\nFiles already in the project (the real paths, copy them exactly):\n" + strings.Join(lines, "\n") + "\n"
}

// owner is the name shown for the person at this computer.
func (sw *fleet) owner() string {
	if sw.ownerName == "" {
		return "Owner"
	}
	return sw.ownerName
}
