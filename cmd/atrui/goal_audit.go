package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// The reviewer is the strong model (the orchestrator's brain tier). It reads the
// goal and plain facts and answers with a verdict and, if something is missing,
// the smallest tasks that would close the gap. Each question is capped like the
// rescue question: a short answer costs a few cents.
const (
	reviewCapUSD    = 0.25
	reviewMaxTokens = 900
	// maxWaveTasks is the most tasks one review may add to a wave.
	maxWaveTasks = 8
)

const auditInstructions = `You review a goal that a team of coding agents is building in waves. Compare the goal and the attached material with the facts below and decide whether the goal is truly finished: every requirement exists, is wired into the rest of the program so a user can reach it, and has tests.
Answer in exactly this shape and nothing else:
VERDICT: COMPLETE
or
VERDICT: GAPS
followed by one line per smallest missing, unwired or failing piece, at most 8:
NEW_TICKET: <title> | <file1,file2>
Rules: name only gaps you can see in the facts; do not repeat a task that is already done; each task touches one or two files; put interface files first. If the build or tests fail, say GAPS and plan the fix.` + "\n" + provableRule

const qaInstructions = `You are the final, strict quality reviewer of a finished goal. The build and the tests were run; their results are below. Look for what a careful person would reject: leftover stubs or placeholder text, endpoints or routes nothing calls, screens or components that are never shown, features not wired end to end, anything that works only in a test.
Answer in exactly this shape and nothing else:
VERDICT: PASS
or
VERDICT: FAIL
followed by one line per concrete fix, at most 8, each title starting with "Fix: ":
NEW_TICKET: Fix: <what to change> | <file1,file2>
Only fail for a problem you can point to in the facts. Do not ask for new features.` + "\n" + provableRule

// verdictLine finds the reviewer's verdict word, in upper case, or "".
var verdictLine = regexp.MustCompile(`(?mi)^\s*VERDICT:\s*([A-Za-z]+)`)

func verdictOf(answer string) string {
	if m := verdictLine.FindStringSubmatch(answer); m != nil {
		return strings.ToUpper(m[1])
	}
	return ""
}

// errReviewerAway means the reviewer cannot be asked at all, not now but ever
// (no provider that can answer questions). The loop then relies on the
// project's own checks alone.
var errReviewerAway = errors.New("no reviewer is available")

// review puts one question to the reviewer and returns its verdict and the
// tasks it asked for, not yet queued. Any other error means "try again later".
func (o *orchestrator) review(ctx context.Context, rec goalRecord, label, instructions, facts string, defaults ticketDefaults) (string, []blackboard.Ticket, error) {
	if !o.accountMode {
		return "", nil, errReviewerAway
	}
	var tasks []blackboard.Ticket
	answer, _, err := o.ask(ctx, askSpec{
		ticketID: fmt.Sprintf("%s-%s-w%d", label, rec.ID, max(rec.Wave, 1)), thread: rec.ID,
		instructions: instructions, question: facts, defaults: defaults,
		tier: pool.TierBrain, maxCostUSD: reviewCapUSD, maxAnswerTokens: reviewMaxTokens, maxTickets: maxWaveTasks,
		sink: func(t blackboard.Ticket) error { tasks = append(tasks, t); return nil },
	})
	switch {
	case errors.Is(err, harness.ErrCannotAsk):
		return "", nil, errReviewerAway
	case err != nil:
		return "", nil, err
	}
	return verdictOf(answer), tasks, nil
}

// pauseReason turns a reviewer error into a sentence for the person.
func pauseReason(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "no orchestrator account is free"):
		return "every provider is busy or resting"
	case strings.Contains(text, "resting"):
		return "the provider is resting (rate limit or today's budget)"
	case strings.Contains(text, "budget"):
		return "today's budget is used up"
	}
	return "the provider could not answer"
}
