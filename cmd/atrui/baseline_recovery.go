package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/koryei/atrui/internal/web"
)

// When a goal cannot start because the project's own tests already fail, the
// person is not told to go and edit a file by hand. They are offered two ways
// out, in the screen and in the chat:
//
//	1  Fix the failing tests first. A repair goal is started from the exact
//	   failure output, and the quicker build check stands in as the gate until
//	   the tests pass again.
//	2  Use the build check for this goal. The build command is written to the
//	   project's own test-cmd file and planning starts again straight away.
//
// The offer is kept until it is used or dismissed, so a person who walks away
// from the screen still finds it there.

// recoveryOffer is one goal that could not start, with everything needed to
// act on it later.
type recoveryOffer struct {
	// Goal is the goal that did not start, and Text what the person asked for.
	Goal string
	Text string
	// Project is the project it was for, and Dir its folder.
	Project string
	Dir     string
	// Message is the one plain sentence the feed already shows, and Detail the
	// end of what the failing tests printed.
	Message string
	Detail  string
	// TestCmd is the command that failed, and BuildCmd the quicker check that
	// can stand in for it. BuildCmd is empty when Atrui could not work one out.
	TestCmd  string
	BuildCmd string
}

// view is the offer as the screen and the dashboard see it.
func (o recoveryOffer) view() web.RecoveryView {
	return web.RecoveryView{
		Goal:     o.Goal,
		Project:  o.Project,
		Message:  o.Message,
		Detail:   o.Detail,
		BuildCmd: o.BuildCmd,
	}
}

// recoveryBook keeps the offers that are waiting for a person. It is a small
// list rather than a map because the newest offer is the one worth showing.
type recoveryBook struct {
	mu     sync.Mutex
	offers []recoveryOffer
}

// remember adds an offer, replacing any earlier one for the same goal.
func (b *recoveryBook) remember(o recoveryOffer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.offers {
		if b.offers[i].Goal == o.Goal {
			b.offers[i] = o
			return
		}
	}
	b.offers = append(b.offers, o)
}

// newest is the offer worth showing, or nil when nothing is waiting.
func (b *recoveryBook) newest() *recoveryOffer {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.offers) == 0 {
		return nil
	}
	last := b.offers[len(b.offers)-1]
	return &last
}

// take removes and returns the offer for a goal.
func (b *recoveryBook) take(goal string) (recoveryOffer, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, o := range b.offers {
		if o.Goal != goal {
			continue
		}
		b.offers = append(b.offers[:i], b.offers[i+1:]...)
		return o, true
	}
	return recoveryOffer{}, false
}

// forget drops the offer for a goal without acting on it, which is what
// dismissing the choice does.
func (b *recoveryBook) forget(goal string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, o := range b.offers {
		if o.Goal == goal {
			b.offers = append(b.offers[:i], b.offers[i+1:]...)
			return
		}
	}
}

// The two choices, as the command line spells them.
const (
	recoveryFix  = "fix"
	recoveryGate = "gate"
)

// recoverCommand carries out a person's choice about a goal that could not
// start. The line is "recover <goal> fix" or "recover <goal> gate".
func (f *fleet) recoverCommand(ctx context.Context, args string) (string, error) {
	goal, choice, _ := strings.Cut(strings.TrimSpace(args), " ")
	goal, choice = strings.TrimSpace(goal), strings.TrimSpace(choice)
	if goal == "" {
		return "", errors.New("usage: recover <goal> fix|gate")
	}
	offer, ok := f.recoveries.take(goal)
	if !ok {
		return "", fmt.Errorf("there is nothing waiting to be recovered for goal %s", goal)
	}
	switch choice {
	case recoveryFix:
		return f.recoverByRepair(ctx, offer)
	case recoveryGate:
		return f.recoverByBuildGate(ctx, offer)
	}
	// An unknown choice puts the offer back, so a typo does not lose it.
	f.recoveries.remember(offer)
	return "", fmt.Errorf("%q is not one of the two choices; use fix or gate", choice)
}

// recoverByRepair starts a goal that fixes the failing tests, using the exact
// failure output as its context. The quicker build check is the gate until the
// tests pass again, because the failing tests cannot be the gate for the work
// that fixes them.
func (f *fleet) recoverByRepair(ctx context.Context, offer recoveryOffer) (string, error) {
	run, err := f.runByName(offer.Project)
	if err != nil {
		return "", err
	}
	text := repairGoalText(offer)
	started, err := f.startGoal(offer.Project, text, f.owner())
	if err != nil {
		return "", err
	}
	// Every task of the repair is checked with the build command rather than
	// the tests that are broken. The goal's id is only known once it started.
	f.setGate(started.rec.ID, offer.BuildCmd)
	run.orch.logf("goal %s: a person asked for the failing tests to be fixed first", offer.Goal)
	return fmt.Sprintf("Started a goal to fix the failing tests. It is checked with `%s` until they pass again.", offer.BuildCmd), nil
}

// recoverByBuildGate writes the build command into the project's own test-cmd
// file and plans the original goal again, so the person does not have to touch
// a file or retype anything.
func (f *fleet) recoverByBuildGate(ctx context.Context, offer recoveryOffer) (string, error) {
	if offer.BuildCmd == "" {
		f.recoveries.remember(offer)
		return "", errors.New("Atrui could not work out a build check for this project, so there is nothing to stand in for the tests")
	}
	if err := writeTestCmd(offer.Dir, offer.BuildCmd); err != nil {
		f.recoveries.remember(offer)
		return "", err
	}
	// The memo remembers a commit whose tests passed. The command just changed,
	// so that memory is no longer about this command.
	run, err := f.runByName(offer.Project)
	if err != nil {
		return "", err
	}
	run.baseline.forget()
	if _, err := f.startGoal(offer.Project, offer.Text, f.owner()); err != nil {
		return "", err
	}
	run.orch.logf("goal %s: a person chose the build check; %s is now this project's check", offer.Goal, offer.BuildCmd)
	return fmt.Sprintf("This project is now checked with `%s`. Planning your goal again.", offer.BuildCmd), nil
}

// repairGoalText is what the repair goal asks for: the failing tests, the
// command that runs them, and the end of what they printed. It is written as a
// person would say it, because the planner reads it as a goal.
func repairGoalText(offer recoveryOffer) string {
	var b strings.Builder
	b.WriteString("Fix the failing tests in this project so they pass again. Do not add features and do not change what the tests check for.\n\n")
	fmt.Fprintf(&b, "The command that runs them is: %s\n\n", offer.TestCmd)
	b.WriteString("It currently fails with:\n\n")
	b.WriteString(strings.TrimSpace(offer.Detail))
	return b.String()
}

// writeTestCmd saves a person's chosen check for a project, one line, in the
// project's .atrui folder. Saving it is also how the person approves it: the
// command's hash is remembered in Atrui's own settings, so it is run even in a
// project whose .atrui/test-cmd is tracked by git (see trustedProjectCommand).
func writeTestCmd(dir, command string) error {
	folder := filepath.Join(dir, stateDirName)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return fmt.Errorf("cannot make %s: %w", folder, err)
	}
	path := filepath.Join(folder, testCmdFile)
	if err := os.WriteFile(path, []byte(command+"\n"), 0o644); err != nil {
		return fmt.Errorf("cannot save the check to %s: %w", path, err)
	}
	return approveProjectCommand(dir, command)
}

// forget drops the memory of a commit whose tests passed, because the command
// that runs them has changed.
func (m *baselineMemo) forget() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.passed = ""
}

// setGate makes every task of one goal pass the given command before it is
// merged, instead of the project's usual check. An empty command clears it.
func (f *fleet) setGate(goal, command string) {
	f.gateMu.Lock()
	defer f.gateMu.Unlock()
	if f.gates == nil {
		f.gates = map[string]string{}
	}
	if command == "" {
		delete(f.gates, goal)
		return
	}
	f.gates[goal] = command
}

// gateFor is the command a goal's tasks must pass, or "" for the project's
// usual check.
func (f *fleet) gateFor(goal string) string {
	f.gateMu.Lock()
	defer f.gateMu.Unlock()
	return f.gates[goal]
}
