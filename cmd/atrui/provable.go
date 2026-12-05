package main

import (
	"regexp"
	"strings"
)

// personCheckMarker starts a line in the planner's answer for something only a
// person can check: "PERSON_CHECK: <what to check>". Such a line becomes an
// item on the goal's checklist, never a task for an agent.
const personCheckMarker = "PERSON_CHECK:"

// provableRule is the part of the planner's instructions that keeps tasks
// within what an agent can prove from inside a sandbox.
const provableRule = `Every ticket must be provable by the project's own test command alone, with no real outside service, real device, real account, real network call or live deployment. Where a check needs one, write a ticket for the part that can be tested here with a local fake, and put the part only a person can do on its own line: PERSON_CHECK: <what a person should check>. Never write a ticket that asks an agent to verify something live.`

// unprovable matches a task title that asks an agent to prove something in the
// real world. It is a safety net behind the planner's instructions, which a
// model sometimes ignores.
var unprovable = regexp.MustCompile(`(?i)\b(real|live|actual|production)\b[ -](outside|external|third[- ]party|service|device|phone|machine|windows|macos|server|deployment|deploy|traffic|world|user|account|api|webhook|delivery|environment)|\b(manually|by hand)\b.*\b(verify|test|check|confirm)|\bagainst (a |the )?(real|live|production)\b|\bin (the )?real world\b|\bend[- ]to[- ]end (on|against|in) (a )?(real|live|production)\b`)

// buildable matches the words of a task that proves the thing locally, which
// is exactly what we want an agent to do, even if it mentions a live service.
var buildable = regexp.MustCompile(`(?i)\b(fake|mock|stub|simulat\w*|local|in[- ]memory|test double|fixture)\b`)

// needsPerson says whether a task's title asks for a check that only a person
// can do.
func needsPerson(title string) bool {
	return unprovable.MatchString(title) && !buildable.MatchString(title)
}

// splitPersonChecks removes the PERSON_CHECK lines from a planner answer and
// returns them, with the rest of the answer left as it was.
func splitPersonChecks(answer string) (rest string, checks []string) {
	var kept []string
	for _, line := range strings.Split(answer, "\n") {
		if text, found := strings.CutPrefix(strings.TrimSpace(line), personCheckMarker); found {
			if text = strings.TrimSpace(text); text != "" {
				checks = append(checks, text)
			}
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), checks
}
