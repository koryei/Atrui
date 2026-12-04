package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// The live swarm view is fed by events on the bus. This file is where the work
// loop and the agent commands say what is happening: an agent starts, agents
// pass messages, a file is written. Nothing here changes what the agents do.

// Names used on screen for the two helpers that are not workers.
const (
	orchestratorName = "Orchestrator"
	qaName           = "QA"
	// stageName is where a passing task lands; the swarm map draws it as the
	// last stop of a hand-off.
	stageName = "Stage"
	// defaultOrchestratorModel is shown when the roster does not say which
	// model plans the work.
	defaultOrchestratorModel = "Particle-1"
)

// agentName is how a worker is called on screen.
func agentName(ticket string) string { return "Worker " + ticket }

// modelLabel turns a model id into the short name people use: "gpt-6.2-sol"
// becomes "Sol" and "particle-1" becomes "Particle-1".
func modelLabel(model string) string {
	m := strings.TrimSpace(model)
	if rest, ok := strings.CutPrefix(strings.ToLower(m), "gpt-"); ok {
		m = rest
		if version, tail, found := strings.Cut(m, "-"); found && strings.Trim(version, "0123456789.") == "" {
			m = tail
		}
	}
	if m == "" {
		return "Model"
	}
	return strings.ToUpper(m[:1]) + m[1:]
}

// collab publishes one message in the agent-to-agent feed.
func (o *orchestrator) collab(ticket, from, to, text string) {
	o.publish(bus.EventAgentCollab, ticket, text, map[string]any{"from": from, "to": to})
}

// announceSpawn tells the swarm that an agent has started on this ticket.
func (r *ticketRun) announceSpawn() {
	o, t := r.o, r.ticket
	model, holder := r.modelName(), r.holder()
	o.publish(bus.EventAgentSpawned, t.ID, t.Title, map[string]any{
		"role":    roleLabel(t.Role),
		"model":   modelLabel(model),
		"account": holder,
		"files":   t.FileScope,
	})
	o.collab(t.ID, orchestratorName, agentName(t.ID), "Assigned “"+t.Title+"”")
}

// roleLabel is a ticket's role as a badge, "worker" when it has none.
func roleLabel(role string) string {
	if strings.TrimSpace(role) == "" {
		return "worker"
	}
	return role
}

// modelName is the model this run starts on.
func (r *ticketRun) modelName() string {
	if r.lease != nil {
		return r.lease.Model
	}
	switch r.seat.Provider {
	case "codex":
		return firstNonEmpty(r.o.cfg.CodexModel, "codex")
	default:
		return firstNonEmpty(r.o.cfg.ClaudeModel, string(r.seat.Provider))
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// progressSink turns what a run reports into stream events for this ticket.
func (r *ticketRun) progressSink() harness.ProgressFunc {
	return func(p harness.Progress) { r.publishProgress(p) }
}

func (r *ticketRun) publishProgress(p harness.Progress) {
	r.o.publish(bus.EventAgentStream, r.ticket.ID, p.Step, map[string]any{
		"kind": p.Kind, "path": p.Path, "added": p.Added, "removed": p.Removed,
		"done": p.Done, "ok": p.OK, "tail": p.Tail,
	})
}

// announceFinish tells the swarm this agent's run is over, however it ended.
func (r *ticketRun) announceFinish() {
	r.o.publish(bus.EventAgentFinished, r.ticket.ID, "", nil)
}

// ---- command-line seats -----------------------------------------------------

// Codex and Claude run as separate programs that cannot report each file they
// write, so for those seats the worktree is looked at every few seconds and
// each change is reported as if the agent had said it.

// worktreePoll is how often a command-line agent's worktree is looked at.
const worktreePoll = 2 * time.Second

// fileDelta is how many lines of one file differ from the starting point.
type fileDelta struct{ added, removed int }

// changedSince lists the files whose change is new or different from last time.
func changedSince(seen, now map[string]fileDelta) []string {
	var changed []string
	for path, d := range now {
		if seen[path] != d {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return changed
}

// parseNumstat reads `git diff --numstat` into per-file counts. Binary files
// (shown with dashes) are counted as zero lines.
func parseNumstat(out string) map[string]fileDelta {
	deltas := map[string]fileDelta{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		added, _ := strconv.Atoi(fields[0])
		removed, _ := strconv.Atoi(fields[1])
		deltas[fields[2]] = fileDelta{added, removed}
	}
	return deltas
}

// maxUntrackedRead stops a huge new file from being read just to count lines.
const maxUntrackedRead = 256 << 10

// snapshotWorktree measures every change in a worktree against its last commit:
// edits to tracked files, and new files, which git's diff does not list.
func snapshotWorktree(ctx context.Context, dir string) map[string]fileDelta {
	deltas := map[string]fileDelta{}
	if out, err := execRunner(ctx, dir, "git", "diff", "--numstat", "HEAD"); err == nil {
		deltas = parseNumstat(out)
	}
	untracked, err := execRunner(ctx, dir, "git", "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return deltas
	}
	for _, rel := range strings.Fields(untracked) {
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil || len(data) > maxUntrackedRead {
			continue
		}
		added, _ := lineChangeCount(data)
		deltas[rel] = fileDelta{added: added}
	}
	return deltas
}

// lineChangeCount counts the lines of a new file.
func lineChangeCount(data []byte) (int, int) {
	if len(data) == 0 {
		return 0, 0
	}
	n := strings.Count(string(data), "\n")
	if data[len(data)-1] != '\n' {
		n++
	}
	return n, 0
}

// watchWorktree reports file changes in dir until ctx ends. It makes one
// more look when stopped, so a change made just before the end is not missed.
func (r *ticketRun) watchWorktree(ctx context.Context, dir string) {
	seen := map[string]fileDelta{}
	report := func(lookCtx context.Context) {
		now := snapshotWorktree(lookCtx, dir)
		for _, path := range changedSince(seen, now) {
			d := now[path]
			r.publishProgress(harness.Progress{Kind: harness.ProgressFile, Path: path, Added: d.added, Removed: d.removed, Step: "Wrote " + path})
		}
		seen = now
	}
	ticker := time.NewTicker(worktreePoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			report(context.WithoutCancel(ctx))
			return
		case <-ticker.C:
			report(ctx)
		}
	}
}

// orchestratorModelOf names the model that plans the work: the one the roster
// gives to the cheap (volume) tier, which is what the orchestrator uses.
func orchestratorModelOf(accounts []pool.Account) string {
	for _, a := range accounts {
		if tier, ok := a.Tiers[pool.TierVolume]; ok {
			if name, err := expandEnv(tier.Model); err == nil && strings.TrimSpace(name) != "" {
				return modelLabel(name)
			}
		}
	}
	return defaultOrchestratorModel
}
