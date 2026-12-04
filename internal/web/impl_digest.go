package web

import (
	"fmt"
	"strings"
)

// maxDigestGoals is how many recent goals an overview lists.
const maxDigestGoals = 10

// buildDigest turns a status snapshot into the digest. goalID and project are
// optional filters. found is false when a goal was asked for and does not exist.
func buildDigest(status Status, goalID, project string) (view DigestView, found bool) {
	view = DigestView{GeneratedAt: status.GeneratedAt}
	if status.Budget.SpentTodayUSD > 0 || status.Budget.DailyBudgetUSD > 0 {
		view.Budget = &DigestSpend{SpentTodayUSD: status.Budget.SpentTodayUSD, DailyLimitUSD: status.Budget.DailyBudgetUSD}
	}

	var goals []DigestGoal
	for _, t := range status.Threads {
		if project != "" && t.Project != project {
			continue
		}
		if goalID != "" {
			if t.ID != goalID {
				continue
			}
			g := digestGoal(t)
			g.Tasks = t.Tasks
			for _, task := range t.Tasks {
				if task.Commit != "" {
					g.Commits = append(g.Commits, task.Commit)
				}
			}
			view.Goal = &g
			view.Summary, view.Speech = g.Summary, g.Speech
			return view, true
		}
		if len(goals) < maxDigestGoals {
			goals = append(goals, digestGoal(t))
		}
	}
	if goalID != "" {
		return view, false
	}
	view.Goals = goals
	view.Summary, view.Speech = overview(goals, view.Budget)
	return view, true
}

func digestGoal(t ThreadView) DigestGoal {
	g := DigestGoal{
		ID: t.ID, Title: t.Title, Project: t.Project, Author: t.Author, State: t.State,
		PreviewURL: t.PreviewURL, RolledBack: t.RolledBack, Shipped: t.Shipped, ShipURL: t.ShipURL,
	}
	var stuck []string
	for _, task := range t.Tasks {
		g.Progress.Total++
		switch task.State {
		case "done":
			g.Progress.Done++
		case "working":
			g.Progress.Working++
		case "stuck":
			g.Progress.Stuck++
			stuck = append(stuck, task.Title)
		default:
			g.Progress.Waiting++
		}
	}
	g.Summary, g.Speech = describeGoal(t, g.Progress, stuck)
	return g
}

// describeGoal writes what a goal is doing in plain words. The summary may
// carry links; the speech never does.
func describeGoal(t ThreadView, p DigestProgress, stuck []string) (summary, speech string) {
	title := "“" + t.Title + "”"
	switch {
	case t.RolledBack:
		s := title + " was finished but has since been undone, so its changes are no longer in the project."
		return s, t.Title + " was undone."
	case t.Shipped:
		s := title + " is finished and has been sent to main."
		if t.ShipURL != "" {
			s += " The pull request is " + t.ShipURL + "."
		}
		return s, t.Title + " is finished and was sent to main."
	}
	switch t.State {
	case "planning":
		return title + " is being planned. Atrui is cutting it into small tasks.", t.Title + " is being planned."
	case "done":
		s := title + " is finished: " + countOf(p.Total, "task") + " " + isAre(p.Total) + " done and tested."
		if t.PreviewURL != "" {
			s += " You can try it at " + t.PreviewURL + "."
		}
		return s, t.Title + " is finished. All " + countOf(p.Total, "task") + " are done."
	case "needs you":
		if p.Total == 0 {
			return title + " needs you: it could not be planned, or the planner suggested no tasks.", t.Title + " needs your attention."
		}
		s := title + " needs you. " + countOf(p.Done, "task") + " of " + fmt.Sprint(p.Total) + " " + isAre(p.Done) + " done"
		if len(stuck) > 0 {
			s += ", and " + quoteList(stuck) + " " + isAre(len(stuck)) + " stuck"
		}
		return s + ".", t.Title + " needs your attention. " + fmt.Sprint(p.Done) + " of " + fmt.Sprint(p.Total) + " tasks are done."
	}
	s := fmt.Sprintf("%s is in progress: %d of %d tasks are done", title, p.Done, p.Total)
	if p.Working > 0 {
		s += fmt.Sprintf(", %d being worked on now", p.Working)
	}
	if p.Waiting > 0 {
		s += fmt.Sprintf(", %d waiting", p.Waiting)
	}
	return s + ".", fmt.Sprintf("%s is %d of %d tasks done.", t.Title, p.Done, p.Total)
}

// overview sums up several goals in a sentence or two.
func overview(goals []DigestGoal, spend *DigestSpend) (summary, speech string) {
	if len(goals) == 0 {
		return "There are no goals yet.", "There are no goals yet."
	}
	counts := map[string]int{}
	for _, g := range goals {
		counts[g.State]++
	}
	var parts []string
	for _, state := range []struct{ key, word string }{{"working", "in progress"}, {"needs you", "needing you"}, {"planning", "being planned"}, {"done", "finished"}} {
		if n := counts[state.key]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, state.word))
		}
	}
	say := countOf(len(goals), "goal") + ": " + strings.Join(parts, ", ") + "."
	summary, speech = say, say
	if spend != nil && spend.SpentTodayUSD > 0 {
		cost := fmt.Sprintf(" Spent $%.2f today", spend.SpentTodayUSD)
		if spend.DailyLimitUSD > 0 {
			cost += fmt.Sprintf(" of $%.2f", spend.DailyLimitUSD)
		}
		summary += cost + "."
		speech += cost + "."
	}
	// The newest goal is what people usually ask about next.
	summary += " Latest: " + goals[0].Summary
	speech += " Latest: " + goals[0].Speech
	return summary, speech
}

func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func quoteList(titles []string) string {
	quoted := make([]string, len(titles))
	for i, title := range titles {
		quoted[i] = "“" + title + "”"
	}
	if len(quoted) <= 2 {
		return strings.Join(quoted, " and ")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " and " + quoted[len(quoted)-1]
}
