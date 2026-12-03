package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/koryei/atrui/internal/projects"
	"github.com/koryei/atrui/internal/web"
)

// Snapshot and Submit make the fleet a tui.Source: the screen draws the
// same status as the dashboard and sends typed commands back here.
func (f *fleet) Snapshot(ctx context.Context) (web.Status, error) { return f.Status(ctx) }

func (f *fleet) Submit(ctx context.Context, command string) (string, error) {
	verb, rest, _ := strings.Cut(strings.TrimSpace(command), " ")
	rest = strings.TrimSpace(rest)
	switch verb {
	case "goal":
		return f.goal(ctx, rest)
	case "budget":
		return f.budget(rest)
	case "project":
		return f.projectCommand(rest)
	}
	return "", fmt.Errorf("unknown command %q; try :goal, :budget or :project", verb)
}

// goal has the orchestrator slice a goal into tickets for the first project.
func (f *fleet) goal(ctx context.Context, text string) (string, error) {
	if text == "" {
		return "", errors.New("usage: :goal <what you want built>")
	}
	if len(f.runs) == 0 {
		return "", errors.New("no project is running")
	}
	answer, err := f.runs[0].orch.sliceGoal(ctx, text)
	if err != nil {
		return "", err
	}
	return firstLine(answer) + " ...", nil
}

// budget changes a project's daily limit now and in the registry.
func (f *fleet) budget(args string) (string, error) {
	name, amount, ok := strings.Cut(args, " ")
	usd, err := strconv.ParseFloat(strings.TrimSpace(amount), 64)
	if !ok || err != nil || usd < 0 {
		return "", errors.New("usage: :budget <project> <dollars per day>")
	}
	if _, err := f.runByName(name); err != nil {
		return "", err
	}
	f.primary.pool.SetProjectDailyBudget(name, usd)
	f.setTarget(name, usd)
	return fmt.Sprintf("%s may now spend $%.2f per day (until the daemon restarts; use `atrui project add` to make it permanent)", name, usd), nil
}

func (f *fleet) runByName(name string) (*projectRun, error) {
	for _, r := range f.runs {
		if r.name == name {
			return r, nil
		}
	}
	return nil, fmt.Errorf("no running project named %q", name)
}

func (f *fleet) setTarget(name string, usd float64) {
	if r, err := f.runByName(name); err == nil {
		r.orch.setDailyTarget(usd)
	}
}

// projectCommand lists, adds or removes registered projects. New projects
// start working after the next restart.
func (f *fleet) projectCommand(args string) (string, error) {
	reg, err := projects.Open("")
	if err != nil {
		return "", err
	}
	verb, rest, _ := strings.Cut(args, " ")
	switch verb {
	case "list", "":
		list, err := reg.List()
		return fmt.Sprintf("%d registered project(s)", len(list)), err
	case "add":
		p, err := reg.Add(projects.Project{Path: strings.TrimSpace(rest)})
		if err != nil {
			return "", err
		}
		return "registered " + p.Name + "; it starts working after the next restart", nil
	case "remove":
		return "removed " + rest + "; it stops after the next restart", reg.Remove(strings.TrimSpace(rest))
	}
	return "", errors.New("usage: :project list | add <path> | remove <name>")
}
