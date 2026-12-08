package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/chat"
	"github.com/koryei/atrui/internal/web"
)

// fleet_control.go makes the fleet a web.Controller: the app's prompt bar and
// its buttons call exactly the actions the terminal has, through the same
// methods, so the two surfaces can never drift apart.

// Say is the app's prompt bar. It reports which goal started, if any, because
// the app shows a link to it.
func (f *fleet) Say(ctx context.Context, project, text, by string) (web.SayResult, error) {
	if named, rest := f.splitProject(text); named != "" {
		project, text = named, rest
	}
	out, err := f.sayOutcome(ctx, project, text)
	if err != nil {
		return web.SayResult{}, err
	}
	if out.Handled {
		return web.SayResult{Answer: out.Answer, Handled: true}, nil
	}
	goal := out.Goal
	if goal == "" {
		goal = text
	}
	started, err := f.startGoal(project, goal, f.author(by))
	if err != nil {
		return web.SayResult{}, err
	}
	return web.SayResult{Answer: "Planning your goal. The tasks will appear in a moment.", GoalID: started.rec.ID}, nil
}

// Talk is the prompt bar in talk mode: it answers and may steer, but it never
// starts a goal. A line the orchestrator reads as a request for code is
// answered with how to start it instead, so talking can never cost a run.
func (f *fleet) Talk(ctx context.Context, project, text, by string) (web.SayResult, error) {
	if named, rest := f.splitProject(text); named != "" {
		project, text = named, rest
	}
	out, err := f.sayOutcome(ctx, project, text)
	if err != nil {
		return web.SayResult{}, err
	}
	if out.Handled {
		return web.SayResult{Answer: out.Answer, Handled: true}, nil
	}
	return web.SayResult{Answer: talkNotBuild, Handled: true}, nil
}

// talkNotBuild is the answer to a request for code sent as talk.
const talkNotBuild = "That sounds like something to build, so nothing was started. Switch the prompt to Build and send it again to start coding."

// Build is the prompt bar in build mode: the line is the goal, as typed, with
// no model deciding whether it was meant as work.
func (f *fleet) Build(_ context.Context, project, text, by string) (web.SayResult, error) {
	if named, rest := f.splitProject(text); named != "" {
		project, text = named, rest
	}
	if strings.TrimSpace(text) == "" {
		return web.SayResult{}, fmt.Errorf("write what you want built")
	}
	started, err := f.startGoal(project, text, f.author(by))
	if err != nil {
		return web.SayResult{}, err
	}
	return web.SayResult{Answer: "Planning your goal. The tasks will appear in a moment.", GoalID: started.rec.ID}, nil
}

// author is the name a goal records for who asked: the signed-in person's,
// falling back to the person at this computer.
func (f *fleet) author(by string) string {
	if name := strings.TrimSpace(by); name != "" {
		return name
	}
	return f.owner()
}

// Answer carries out one of the three choices about a goal that is waiting for
// a person. A goal that no longer needs one is refused with ErrGoalMovedOn:
// applying "retry" to whatever happens to be stuck next would act on a goal the
// person was not looking at.
func (f *fleet) Answer(ctx context.Context, goalID, choice, by string) (string, error) {
	run, rec, ok := f.goalByID(goalID)
	if !ok {
		return "", fmt.Errorf("%w: there is no goal %s", web.ErrNotFound, goalID)
	}
	switch choice {
	case answerCancel:
		if !rec.Completed.IsZero() || rec.Phase == phaseCancelled {
			return "", fmt.Errorf("%w: %q is already finished", web.ErrGoalMovedOn, rec.Title)
		}
		return f.steer(ctx, run.name, chat.SteerCancelGoal, rec.Title, rec.Title)
	case answerRetry, answerSkip:
		stuck, ok := stuckTaskOf(run.orch, goalID)
		if !ok {
			return "", fmt.Errorf("%w: nothing in %q is waiting for a person", web.ErrGoalMovedOn, rec.Title)
		}
		verb := chat.SteerRetry
		if choice == answerSkip {
			verb = chat.SteerSkip
		}
		// The task's id pins the exact task, so the choice cannot land on
		// another goal's task with a similar title.
		return f.steer(ctx, run.name, verb, stuck.ID, stuck.Title)
	}
	return "", fmt.Errorf("%q is not one of the three choices; use retry, skip or cancel", choice)
}

// stuckTaskOf finds the task of one goal that is waiting for a person.
func stuckTaskOf(o *orchestrator, goalID string) (blackboard.Ticket, bool) {
	for _, t := range o.ticketList() {
		if t.Thread == goalID && t.Status == blackboard.StatusBlocked {
			return t, true
		}
	}
	return blackboard.Ticket{}, false
}

// Steer pauses, resumes, retries, skips or cancels. The project argument may be
// a project name (the terminal) or a goal id (the app), because the app routes
// its controls by goal.
func (f *fleet) Steer(ctx context.Context, project, action, task, by string) (string, error) {
	verb, ok := map[string]chat.Steer{
		"pause": chat.SteerPause, "resume": chat.SteerResume,
		"retry": chat.SteerRetry, "skip": chat.SteerSkip, "cancel": chat.SteerCancelGoal,
	}[action]
	if !ok {
		return "", fmt.Errorf("%q is not an action; use pause, resume, retry, skip or cancel", action)
	}
	if run, rec, found := f.goalByID(project); found {
		project = run.name
		if task == "" {
			task = rec.Title
		}
	}
	return f.steer(ctx, project, verb, task, task)
}

// Recover carries out a person's choice about a goal whose project already
// fails its own tests: fix them first, or use the build check.
func (f *fleet) Recover(ctx context.Context, goalID, choice, by string) (string, error) {
	mapped, ok := map[string]string{"fix": recoveryFix, "build": recoveryGate}[choice]
	if !ok {
		return "", fmt.Errorf("%q is not a choice; use fix or build", choice)
	}
	return f.recoverCommand(ctx, goalID+" "+mapped)
}

// SetBudget changes a project's daily limit now and in the registry, exactly as
// the terminal's `budget` command does.
func (f *fleet) SetBudget(_ context.Context, project string, usd float64, _ string) (string, error) {
	return f.setBudget(project, usd)
}

// Watch makes the fleet a web.StatusFeed: every event on the log may change
// the picture, so each one is a signal. Signals are merged, so a slow stream
// reader sees one signal for a burst.
func (f *fleet) Watch() (<-chan struct{}, func()) {
	changes := make(chan struct{}, 1)
	if f.bus == nil {
		return changes, func() {}
	}
	events, cancel := f.bus.Subscribe(1)
	go func() {
		for range events {
			select {
			case changes <- struct{}{}:
			default: // already signalled
			}
		}
	}()
	return changes, cancel
}

// ProjectFiles lists a project's files for the app's @ completion. It is the
// web.FileLister beside the terminal's own Files list, which has no project
// argument because the terminal always shows the project it was started in.
func (f *fleet) ProjectFiles(ctx context.Context, project string) ([]string, error) {
	if project == "" {
		return f.Files(ctx)
	}
	run, err := f.runByName(project)
	if err != nil {
		return nil, err
	}
	return projectFiles(ctx, run.dir)
}
