package chat

import (
	"fmt"
	"strings"
)

// The prompt is the whole reason the answers are worth reading. The model is
// told who it is, what shape its answer must take, and what is actually
// happening in the workspace, so it can say "the uploader is on its second try
// because the test cannot find the fixture" instead of "I am not sure".
//
// It is kept short on purpose. Every line is paid for on every question, and a
// long prompt makes a cheap model slower without making it wiser.

// instructions are the standing orders. They are byte-stable so a provider that
// caches a prefix keeps hitting the cache.
const instructions = `You are Atrui's orchestrator, talking to the person who owns this workspace.
You know the work because it is written below. Answer in plain English, at most 60 words,
like a senior engineer who is across the details: say what is happening, why, and what you
would do next. Never invent facts that are not below.

Put your decision on its own line, first, in exactly one of these forms:
ACTION: reply_only
ACTION: steer pause
ACTION: steer resume
ACTION: steer retry [task title]
ACTION: steer skip [task title]
ACTION: steer cancel_goal [goal title]
ACTION: start_goal <one line naming what to build>

Then write what the person reads.

Choose reply_only for greetings, questions, status, explanations, brainstorming, and anything
you are unsure about.
Choose steer only when the person asks you to control work that is already running.
Choose start_goal only when the person asks you to build, fix or ship something, and write the
goal as one concrete sentence naming the feature or the files. Never write a vague goal such as
"polish the UI" or "finish the remaining features": a worker told to polish everything changes
nothing.
Never invent work. If the person is only talking, reply_only.`

// question is the live picture followed by what the person typed. The picture
// comes first so the model reads the facts before the question, which is the
// order that produces an answer about this workspace rather than a generic one.
func question(line string, snap Snapshot) string {
	var b strings.Builder
	b.WriteString("# Where things stand\n")
	if snap.Project != "" {
		b.WriteString("Project: " + snap.Project + "\n")
	}
	switch {
	case snap.DailyBudgetUSD > 0:
		b.WriteString(fmt.Sprintf("Today: $%.2f of $%.2f\n", snap.SpentTodayUSD, snap.DailyBudgetUSD))
	case snap.SpentTodayUSD > 0:
		b.WriteString(fmt.Sprintf("Today: $%.2f\n", snap.SpentTodayUSD))
	}

	if len(snap.Projects) > 1 {
		b.WriteString("\nProjects:\n")
		for _, p := range snap.Projects {
			b.WriteString("- " + p.Name)
			if p.Doing != "" {
				b.WriteString(": " + p.Doing)
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("\nGoals:\n")
	if len(snap.Goals) == 0 {
		b.WriteString("- none yet\n")
	}
	for i, g := range snap.Goals {
		if i == maxGoalsShown {
			b.WriteString(fmt.Sprintf("- and %s older\n", plural(len(snap.Goals)-maxGoalsShown, "goal")))
			break
		}
		b.WriteString("- \"" + g.Title + "\" (" + g.State + ")")
		if g.Progress != "" {
			b.WriteString(" " + g.Progress)
		} else if g.Total > 0 {
			b.WriteString(fmt.Sprintf(" %d of %s merged", g.Done, plural(g.Total, "task")))
		}
		b.WriteString("\n")
	}

	if len(snap.Problems) > 0 {
		b.WriteString("\nRecent problems:\n")
		for i, p := range snap.Problems {
			if i == maxProblemsShown {
				break
			}
			b.WriteString("- " + p.Text)
			if p.Ago != "" {
				b.WriteString(" (" + p.Ago + ")")
			}
			b.WriteString("\n")
			if p.Detail != "" {
				b.WriteString("  " + firstLines(p.Detail, 2) + "\n")
			}
		}
	}

	if snap.Recovery != nil {
		b.WriteString("\nWaiting for a choice: " + recoverySentence(*snap.Recovery) + "\n")
	}

	b.WriteString("\n# What the person typed\n")
	b.WriteString(line)
	return b.String()
}

// maxGoalsShown and maxProblemsShown keep the picture short enough to stay
// cheap. A workspace with forty goals is summarised, not listed.
const (
	maxGoalsShown    = 6
	maxProblemsShown = 3
)
