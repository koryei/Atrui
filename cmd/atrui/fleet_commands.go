package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/koryei/atrui/internal/projects"
	"github.com/koryei/atrui/internal/share"
	"github.com/koryei/atrui/internal/web"
)

// Snapshot and Submit make the fleet a tui.Source: the screen draws the
// same status as the dashboard and sends typed commands back here.
func (f *fleet) Snapshot(ctx context.Context) (web.Status, error) { return f.Status(ctx) }

func (f *fleet) Submit(ctx context.Context, command string) (string, error) {
	verb, rest, _ := strings.Cut(strings.TrimSpace(command), " ")
	rest = strings.TrimSpace(rest)
	switch verb {
	case "say":
		return f.say(ctx, rest)
	case "goal":
		return f.goal(ctx, rest)
	case "share":
		return f.invite(rest)
	case "budget":
		return f.budget(rest)
	case "project":
		return f.projectCommand(rest)
	case "recover":
		return f.recoverCommand(ctx, rest)
	case "answer":
		return f.answerCommand(ctx, rest)
	}
	return "", fmt.Errorf("unknown command %q; try goal, share, budget or project", verb)
}

// say is the conversational prompt bar. A typed line is answered, steered or
// turned into a goal, whichever it is, so a person can ask what is happening
// without starting a goal called "what is happening".
//
// A goal may start with @project to choose which project it belongs to, and a
// question or a steering command may name one the same way.
func (f *fleet) say(ctx context.Context, text string) (string, error) {
	project, text := f.splitProject(text)
	out, err := f.sayOutcome(ctx, project, text)
	if err != nil {
		return "", err
	}
	if out.Handled {
		return out.Answer, nil
	}
	// The orchestrator may have written the request as a cleaner goal than the
	// person typed. Its wording is used when it did, because a goal that names
	// the feature and the files plans better than a sentence of chat.
	goal := out.Goal
	if goal == "" {
		goal = text
	}
	if _, err := f.startGoal(project, goal, f.owner()); err != nil {
		return "", err
	}
	return "Planning your goal. The tasks will appear in a moment.", nil
}

// sayOutcome asks the orchestrator what a typed line means. The terminal's
// prompt bar and the app's share it, so the two can never answer differently.
func (f *fleet) sayOutcome(ctx context.Context, project, text string) (chatOutcome, error) {
	if strings.TrimSpace(text) == "" {
		return chatOutcome{}, errors.New("write what you want built, or ask what is happening")
	}
	return f.converse(ctx, project, text)
}

// goal hands a typed goal to the planner. It answers at once; the tasks
// appear in the workspace as the planner finishes.
//
// A goal may start with @project to choose which project it belongs to.
func (f *fleet) goal(_ context.Context, text string) (string, error) {
	project, text := f.splitProject(text)
	if text == "" {
		return "", errors.New("write what you want built")
	}
	if _, err := f.startGoal(project, text, f.owner()); err != nil {
		return "", err
	}
	return "Planning your goal. The tasks will appear in a moment.", nil
}

// splitProject separates a leading "@project" from a goal's text, when the
// name is one of this daemon's projects. Any other @name is left in the text:
// it is a file the person is pointing at, such as @SPEC.md.
func (f *fleet) splitProject(text string) (project, rest string) {
	text = strings.TrimSpace(text)
	first, after, _ := strings.Cut(text, " ")
	if name, ok := strings.CutPrefix(first, "@"); ok {
		if _, err := f.runByName(name); err == nil {
			return name, strings.TrimSpace(after)
		}
	}
	return "", text
}

// budget changes a project's daily limit now and in the registry.
func (f *fleet) budget(args string) (string, error) {
	name, amount, ok := strings.Cut(args, " ")
	usd, err := strconv.ParseFloat(strings.TrimSpace(amount), 64)
	if !ok || err != nil || usd < 0 {
		return "", errors.New("usage: :budget <project> <dollars per day>")
	}
	return f.setBudget(name, usd)
}

// setBudget applies a daily limit, shared by the terminal command and the app's
// settings sheet.
func (f *fleet) setBudget(name string, usd float64) (string, error) {
	if usd < 0 {
		return "", errors.New("a daily budget cannot be negative")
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
		// The screen sends "project add <folder-or-link> [budget]", so a
		// project can be added without leaving it for a terminal.
		typed, budgetText, _ := strings.Cut(strings.TrimSpace(rest), " ")
		dir, note, err := resolveProjectPath(context.Background(), typed)
		if err != nil {
			return "", err
		}
		budget := 0.0
		if text := strings.TrimSpace(budgetText); text != "" {
			parsed, parseErr := strconv.ParseFloat(strings.TrimPrefix(text, "$"), 64)
			if parseErr != nil || parsed < 0 {
				return "", fmt.Errorf("%q is not a daily budget in dollars", text)
			}
			budget = parsed
		}
		p, err := reg.Add(projects.Project{Path: dir, DailyBudgetUSD: budget})
		if err != nil {
			return "", err
		}
		answer := "Registered " + p.Name + " at " + p.Path
		if budget > 0 {
			answer += fmt.Sprintf(", $%.2f a day", budget)
		}
		answer += ". It starts working after the next restart."
		if note != "" {
			answer = note + " " + answer
		}
		return answer, nil
	case "remove":
		return "removed " + rest + "; it stops after the next restart", reg.Remove(strings.TrimSpace(rest))
	}
	return "", errors.New("usage: :project list | add <path> | remove <name>")
}

// invite makes a link that lets someone open the dashboard. The role is
// "viewer" (look only) or "collaborator" (may also add goals). The answer is
// the link itself, ready to copy.
func (f *fleet) invite(role string) (string, error) {
	var r share.Role
	switch strings.TrimSpace(role) {
	case "viewer", "":
		r = share.Viewer
	case "collaborator":
		r = share.Collaborator
	default:
		return "", errors.New("an invite is either viewer or collaborator")
	}
	dir := f.dir
	if dir == "" {
		dir = "."
	}
	book, err := share.Open(filepath.Join(dir, stateDirName, invitesFile))
	if err != nil {
		return "", err
	}
	_, token, err := book.Create(r, "", defaultInvite)
	if err != nil {
		return "", err
	}
	address, _ := dashboardAddress(dir, "")
	return "http://" + address + "/?token=" + token, nil
}
