package main

import (
	"fmt"
	"strings"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

// Events about goals. The bus accepts any name; these are the ones the
// workspace turns into sentences.
const (
	eventGoalPlanning = bus.EventGoalPlanning
	eventGoalPlanned  = bus.EventGoalPlanned
	eventGoalFailed   = bus.EventGoalFailed
	// eventGoalReference says which files and links were attached to a goal.
	eventGoalReference = "goal.reference"
	// eventGoalCheck says the project's tests are being run before planning.
	eventGoalCheck = "goal.check"
	// eventGoalChecklist says something in a goal can only be checked by a
	// person. Its message is the thing to check; "thread" names the goal.
	eventGoalChecklist = "goal.checklist"
	// eventGoalPaused says the rest of a goal was held back because its first
	// tasks failed the same way. Its message is the reason.
	eventGoalPaused = "goal.paused"
	// eventProjectHeld says the project's workers stopped taking new tasks
	// because its computer cannot run the tests. Its message is the cause.
	eventProjectHeld = "project.held"
)

// maxAttempts is how many times a task is tried before a person is asked.
const maxAttempts = 3

// activityKinds pick the symbol and colour of a feed line.
const (
	kindPlan    = "plan"
	kindWork    = "work"
	kindDone    = "done"
	kindProblem = "problem"
)

// describeEvent turns an internal event into one plain sentence for people.
// Events that mean nothing to a reader (usage numbers, questions between
// agents) return false and are left out. Nothing technical is shown: no ids, no
// raw errors.
func describeEvent(ev bus.Event, titleOf func(ticket string) string) (web.ActivityView, bool) {
	title := taskTitle(ev, titleOf)
	line := web.ActivityView{At: ev.At, Thread: dataString(ev, "thread")}
	switch ev.Type {
	case eventGoalPlanning:
		line.Kind, line.Text = kindPlan, "Planning: "+quote(ev.Message)
		if by := dataString(ev, "by"); by != "" {
			line.Text = by + " asked for " + quote(ev.Message)
		}
	case eventGoalPlanned:
		line.Kind, line.Text = kindPlan, fmt.Sprintf("Planned %s", plural(dataInt(ev, "tasks"), "task"))
	case eventGoalReference:
		line.Kind, line.Text = kindPlan, ev.Message
		if dataBool(ev, "problem") {
			line.Kind = kindProblem
		}
	case eventGoalCheck:
		line.Kind, line.Text = kindPlan, ev.Message
	case eventProjectHeld:
		line.Kind, line.Text = kindProblem, "No new tasks will start: this computer cannot run the tests ("+ev.Message+")"
	case eventGoalPaused:
		line.Kind, line.Text = kindProblem, "Paused the rest of this goal: "+ev.Message
	case eventGoalWave:
		line.Kind, line.Text = kindPlan, ev.Message
	case eventGoalAudit, eventGoalQA:
		line.Kind, line.Text = kindPlan, ev.Message
	case eventGoalWaiting:
		line.Kind, line.Text = kindPlan, ev.Message
	case eventGoalStalled:
		line.Kind, line.Text = kindProblem, ev.Message
	case eventGoalCancelled:
		// A cancel is a person's decision, not a fault, so it is not a problem.
		line.Kind, line.Text = kindPlan, ev.Message
	case bus.EventGoalCompleted:
		line.Kind, line.Text = kindPlan, "Finished and checked: "+quote(ev.Message)
	case eventGoalChecklist:
		line.Kind, line.Text = kindProblem, "Needs a person: "+ev.Message
	case eventGoalFailed:
		line.Kind, line.Text = kindProblem, "Could not plan that goal. "+ev.Message
		// The provider's own words, for ctrl+d and for `atrui doctor`.
		line.Detail = detailOf(dataString(ev, "detail"))
	case bus.EventTicketStarted:
		line.Kind, line.Text = kindWork, "Building "+quote(title)
	case bus.EventTicketMerged:
		line.Kind, line.Commit = kindDone, shortSHA(dataString(ev, "sha"))
		line.Text = "Committed " + quote(title)
		if dataBool(ev, "tested") {
			line.Text = "Tests passed • " + line.Text
		}
	case bus.EventRunUsage:
		cost, _ := ev.Data["cost_usd"].(float64)
		if held, _ := ev.Data["held_usd"].(float64); dataBool(ev, "pending") && held > 0 {
			// Money is set aside, not spent: say so, so the feed never claims
			// a dollar for a run that cost cents.
			line.Kind, line.Text = kindWork, fmt.Sprintf("Final cost of %s not known yet (up to $%.2f is set aside)", quote(title), held)
			line.CostOnly = true
			return line, true
		}
		if cost <= 0 {
			return web.ActivityView{}, false
		}
		line.Kind, line.Text = kindWork, spentText(cost)+" on "+quote(title)
		line.CostUSD, line.CostOnly = cost, true
	case bus.EventTicketFailed:
		line.Kind, line.Detail = kindProblem, detailOf(ev.Message)
		if dataInt(ev, "attempt") >= maxAttempts {
			line.Text = quote(title) + " needs your help"
		} else {
			line.Text = "Hit a snag on " + quote(title) + ", trying again"
		}
	case bus.EventStagePushed:
		line.Kind, line.Text = kindDone, "Sent the finished work to GitHub"
	case bus.EventStageVerifying:
		line.Kind, line.Text = kindWork, "Running all of the project's tests before sending the work to GitHub"
	case bus.EventStageVerified:
		line.Kind, line.Text = kindDone, "All of the project's tests passed"
	case bus.EventStageReverted:
		line.Kind, line.Text = kindProblem, "Undid a change that broke the project's other tests, and put its task back on the list"
		line.Detail = detailOf(dataString(ev, "reason"))
	case bus.EventStagePromoted:
		line.Kind, line.Text = kindDone, "Opened a pull request on GitHub for review"
	case bus.EventMilestoneShipped:
		line.Kind, line.Text = kindDone, "Everything on the list is done"
	default:
		return web.ActivityView{}, false
	}
	return line, true
}

// taskTitle is the name of the task an event is about. A failure's message is
// the raw error text, so it is never used as a name; only a merged task's
// message is, because that one is the task's own title.
func taskTitle(ev bus.Event, titleOf func(ticket string) string) string {
	if t := titleOf(ev.Ticket); t != "" {
		return t
	}
	if ev.Type == bus.EventTicketMerged {
		return ev.Message
	}
	return ""
}

// spentText is "$0.14 spent", or "under $0.01 spent" for a very small cost.
func spentText(usd float64) string {
	if usd < 0.005 {
		return "Under $0.01 spent"
	}
	return fmt.Sprintf("$%.2f spent", usd)
}

// detailMax is the longest raw message kept for the "details" view.
const detailMax = 400

// detailOf prepares the raw text behind a line. It is hidden until the person
// asks to see it.
func detailOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if r := []rune(raw); len(r) > detailMax {
		raw = string(r[:detailMax]) + "…"
	}
	return raw
}

func quote(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "a task"
	}
	return "“" + s + "”"
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func dataString(ev bus.Event, key string) string {
	s, _ := ev.Data[key].(string)
	return s
}

func dataBool(ev bus.Event, key string) bool {
	b, _ := ev.Data[key].(bool)
	return b
}

// dataInt reads a number that may have come back from JSON as a float.
func dataInt(ev bus.Event, key string) int {
	switch v := ev.Data[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}
