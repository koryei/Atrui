package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
)

// applyPass7 adds the Pass 7 settings to a run: who the agent is working
// for, how hard it thinks, how long its answers may be, and the shared
// prompt prefix with its cache key. Each is skipped when not configured.
func (o *orchestrator) applyPass7(req *harness.Request, t blackboard.Ticket) {
	req.Env = o.agentEnv(t)
	if reasoning := o.reasoningFor(t); reasoning != "" {
		req.Reasoning = reasoning
	}
	if o.cfg.WorkerCompletionTokens > 0 {
		completion := o.cfg.WorkerCompletionTokens
		if req.Limits.MaxContextTokens > 0 && completion >= req.Limits.MaxContextTokens {
			completion = max(1, req.Limits.MaxContextTokens/4)
		}
		req.Limits.MaxCompletionTokens = completion
	}
	req.SystemPrefix = o.cfg.SystemPrefix
	req.CacheKey = o.cacheKeyFor(t)
}

// publishUsage records what a finished run cost, so the dashboard can work
// out the cache hit rate and the cost per commit.
func (r *ticketRun) publishUsage(res harness.Result) {
	data := map[string]any{
		"cost_usd":          res.CostUSD,
		"prompt_tokens":     res.Usage.PromptTokens,
		"completion_tokens": res.Usage.CompletionTokens,
		"cached_tokens":     res.Usage.CachedTokens,
		"turns":             res.Turns,
		"attempt":           r.o.attemptsOf(r.ticket.ID),
	}
	if res.ChargePending {
		// AgentRun has not said what the run cost. CostUSD is only the cap it
		// is holding, which is usually many times the real figure, so it is
		// reported as held and never as spent. The real cost is published as
		// its own event when the charge settles (see chargeReconciler).
		data["cost_usd"] = 0.0
		data["held_usd"] = res.CostUSD
		data["pending"] = true
	}
	r.o.publish(bus.EventRunUsage, r.ticket.ID, "", data)
}

// publishMerged records a merged ticket with the lines it added and removed.
// A ticket counts as a "first pass" merge when it needed only one attempt.
func (o *orchestrator) publishMerged(ctx context.Context, r *ticketRun, sha string) {
	added, removed := o.linesChanged(ctx, sha)
	o.publish(bus.EventTicketMerged, r.ticket.ID, r.ticket.Title, map[string]any{
		"sha":        sha,
		"attempt":    o.attemptsOf(r.ticket.ID),
		"first_pass": o.attemptsOf(r.ticket.ID) <= 1,
		"tested":     r.ticket.AcceptanceCmd != "", // the task's own check ran and passed before it was merged
		"added":      added,
		"removed":    removed,
	})
	verdict := "Committed “" + r.ticket.Title + "”"
	if r.ticket.AcceptanceCmd != "" {
		verdict = "Tests passed. " + verdict
	}
	o.collab(r.ticket.ID, qaName, stageName, verdict)
}

// linesChanged counts the lines a commit added and removed. It returns zeros
// when git cannot say; the numbers are only statistics.
func (o *orchestrator) linesChanged(ctx context.Context, sha string) (added, removed int) {
	out, err := o.run(ctx, "git", "show", "--numstat", "--format=", sha)
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		a, errA := strconv.Atoi(fields[0]) // binary files show "-"
		d, errD := strconv.Atoi(fields[1])
		if errA == nil && errD == nil {
			added, removed = added+a, removed+d
		}
	}
	return added, removed
}
