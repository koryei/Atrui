package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/chat"
)

// The three ways out of a goal that is waiting for a person, spelled the way
// the screen spells them.
const (
	answerRetry  = "retry"
	answerSkip   = "skip"
	answerCancel = "cancel"
)

// answerCommand carries out a choice the screen offered about a goal that is
// waiting for a person. The line is "answer <goal> retry|skip|cancel".
//
// It is a command of its own rather than a sentence handed to the chat, because
// the screen already knows exactly which goal it is asking about. Reading
// "cancel" out of a typed line has to stay conservative — "cancel the
// subscription feature" is a request to build something — but a key press on a
// card that names the goal is not ambiguous, so it does not go through the
// classifier at all.
func (f *fleet) answerCommand(ctx context.Context, args string) (string, error) {
	goalID, choice, _ := strings.Cut(strings.TrimSpace(args), " ")
	goalID, choice = strings.TrimSpace(goalID), strings.TrimSpace(choice)
	if goalID == "" || choice == "" {
		return "", errors.New("usage: answer <goal> retry|skip|cancel")
	}
	verb, ok := map[string]chat.Steer{
		answerRetry:  chat.SteerRetry,
		answerSkip:   chat.SteerSkip,
		answerCancel: chat.SteerCancelGoal,
	}[choice]
	if !ok {
		return "", fmt.Errorf("%q is not one of the three choices; use retry, skip or cancel", choice)
	}
	run, rec, ok := f.goalByID(goalID)
	if !ok {
		return "", fmt.Errorf("no goal %s is running", goalID)
	}
	// The goal's own title is passed as the thing the line is about, so the
	// steering code picks this goal rather than whichever one happens to be
	// first. A retry or a skip then lands on the task that is stuck, which is
	// the one the card was about.
	return f.steer(ctx, run.name, verb, rec.Title, rec.Title)
}

// goalByID finds the project a goal belongs to. A goal id is unique across the
// daemon, so the search is over the projects rather than over a name the screen
// would have to remember.
func (f *fleet) goalByID(id string) (*projectRun, goalRecord, bool) {
	for _, run := range f.runs {
		if rec, ok := newGoalLog(run.dir).find(id); ok {
			return run, rec, true
		}
	}
	return nil, goalRecord{}, false
}
