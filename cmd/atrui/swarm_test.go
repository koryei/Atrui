package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/pool"
)

func spawnEvent(project, ticket string, at time.Time) bus.Event {
	return bus.Event{Type: bus.EventAgentSpawned, Project: project, Ticket: ticket, At: at, Message: "Add " + ticket,
		Data: map[string]any{"role": "dev", "model": "Sol", "files": []string{ticket + ".txt"}}}
}

func streamEvent(project, ticket string, at time.Time, data map[string]any, text string) bus.Event {
	return bus.Event{Type: bus.EventAgentStream, Project: project, Ticket: ticket, At: at, Message: text, Data: data}
}

func TestTheSwarmFollowsAnAgentFromStartToCommit(t *testing.T) {
	tr := newSwarmTracker()
	t0 := time.Now()
	tr.apply(spawnEvent("shop", "T-1", t0))
	tr.apply(streamEvent("shop", "T-1", t0, map[string]any{"kind": "file", "path": "a.go", "added": 10, "removed": 2}, "Wrote a.go"))
	// Rewriting the same file replaces its numbers; it must not add up.
	tr.apply(streamEvent("shop", "T-1", t0, map[string]any{"kind": "file", "path": "a.go", "added": 12, "removed": 3}, "Wrote a.go"))
	tr.apply(streamEvent("shop", "T-1", t0, map[string]any{"kind": "file", "path": "b.go", "added": 4}, "Wrote b.go"))

	a := tr.Swarm().Agents[0]
	if a.State != "working" || a.Added != 16 || a.Removed != 3 || a.Model != "Sol" || a.Name != "Worker T-1" {
		t.Fatalf("while writing: %+v", a)
	}

	tr.apply(streamEvent("shop", "T-1", t0, map[string]any{"kind": "check"}, "Running the tests"))
	if got := tr.Swarm().Agents[0].State; got != "testing" {
		t.Errorf("state while the tests run = %q", got)
	}
	tr.apply(streamEvent("shop", "T-1", t0, map[string]any{"kind": "check", "done": true, "ok": true}, "Tests passed"))
	tr.apply(bus.Event{Type: bus.EventRunUsage, Project: "shop", Ticket: "T-1", Data: map[string]any{"cost_usd": 0.14}})
	tr.apply(bus.Event{Type: bus.EventTicketMerged, Project: "shop", Ticket: "T-1"})
	tr.apply(bus.Event{Type: bus.EventAgentFinished, Project: "shop", Ticket: "T-1", At: t0.Add(time.Minute)})

	a = tr.Swarm().Agents[0]
	if a.State != "done" || a.CostUSD != 0.14 || a.Ended.IsZero() || len(a.Stream) != 5 {
		t.Errorf("after the commit: %+v", a)
	}
}

func TestAnAgentThatEndsWithoutACommitIsStopped(t *testing.T) {
	tr := newSwarmTracker()
	tr.apply(spawnEvent("shop", "T-1", time.Now()))
	tr.apply(bus.Event{Type: bus.EventAgentFinished, Project: "shop", Ticket: "T-1", At: time.Now()})
	if got := tr.Swarm().Agents[0].State; got != "stopped" {
		t.Errorf("state = %q, want stopped", got)
	}
}

func TestFinishedAgentsLeaveAfterAWhileAndAgentsStaySeparatePerProject(t *testing.T) {
	tr := newSwarmTracker()
	now := time.Now()
	tr.now = func() time.Time { return now }
	tr.apply(spawnEvent("shop", "T-1", now))
	tr.apply(spawnEvent("blog", "T-1", now.Add(time.Second))) // same ticket id, other project
	tr.apply(bus.Event{Type: bus.EventAgentFinished, Project: "shop", Ticket: "T-1", At: now})

	view := tr.Swarm()
	if len(view.Agents) != 2 || strings.Join(view.Projects, ",") != "blog,shop" {
		t.Fatalf("two projects, one ticket id each: %+v", view)
	}
	if view.Agents[0].Project != "blog" {
		t.Errorf("newest agent should come first: %+v", view.Agents)
	}

	now = now.Add(swarmLinger + time.Second)
	if view = tr.Swarm(); len(view.Agents) != 1 || view.Agents[0].Project != "blog" {
		t.Errorf("the finished agent should be gone: %+v", view.Agents)
	}
}

func TestEventsAboutAnUnseenAgentAreIgnored(t *testing.T) {
	tr := newSwarmTracker()
	tr.apply(streamEvent("shop", "T-9", time.Now(), map[string]any{"kind": "file", "path": "x"}, "Wrote x"))
	if n := len(tr.Swarm().Agents); n != 0 {
		t.Errorf("an agent appeared from nowhere: %d", n)
	}
}

func TestCollaborationFeedIsNewestFirstAndBounded(t *testing.T) {
	tr := newSwarmTracker()
	for i := range maxCollabLines + 5 {
		tr.apply(bus.Event{Type: bus.EventAgentCollab, Project: "shop", Ticket: "T-1", Message: strings.Repeat("n", 1) + string(rune('a'+i%26)),
			Data: map[string]any{"from": "Orchestrator", "to": "Worker T-1"}})
	}
	feed := tr.Swarm().Collab
	if len(feed) != maxCollabLines {
		t.Fatalf("feed length = %d, want %d", len(feed), maxCollabLines)
	}
	if feed[0].From != "Orchestrator" || feed[0].To != "Worker T-1" {
		t.Errorf("sides lost: %+v", feed[0])
	}
}

func TestWatchersAreToldAboutChanges(t *testing.T) {
	tr := newSwarmTracker()
	changes, stop := tr.Watch()
	defer stop()
	tr.apply(spawnEvent("shop", "T-1", time.Now()))
	select {
	case <-changes:
	case <-time.After(time.Second):
		t.Fatal("no signal after a change")
	}
	tr.apply(spawnEvent("shop", "T-2", time.Now()))
	tr.apply(spawnEvent("shop", "T-3", time.Now())) // must not block, signals merge
}

func TestModelNamesAreShort(t *testing.T) {
	cases := map[string]string{
		"gpt-6.2-sol": "Sol", "gpt-6.2-astra": "Astra", "particle-1": "Particle-1",
		"": "Model", "claude-sonnet": "Claude-sonnet",
	}
	for in, want := range cases {
		if got := modelLabel(in); got != want {
			t.Errorf("modelLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGitNumbersBecomePerFileChanges(t *testing.T) {
	got := parseNumstat("3\t1\ta.go\n-\t-\timage.png\n0\t7\tdocs/b.md\n")
	if got["a.go"] != (fileDelta{3, 1}) || got["image.png"] != (fileDelta{}) || got["docs/b.md"] != (fileDelta{0, 7}) {
		t.Errorf("parsed = %+v", got)
	}
	seen := map[string]fileDelta{"a.go": {3, 1}}
	now := map[string]fileDelta{"a.go": {3, 1}, "docs/b.md": {0, 7}}
	if changed := changedSince(seen, now); len(changed) != 1 || changed[0] != "docs/b.md" {
		t.Errorf("changed = %v, want only the new file", changed)
	}
}

func TestSnapshotSeesEditedAndNewFiles(t *testing.T) {
	f := newSwarm(t)
	dir := f.repo
	must(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\nmore\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "new.go"), []byte("a\nb\nc\n"), 0o644))

	got := snapshotWorktree(t.Context(), dir)
	if got["README.md"] != (fileDelta{1, 0}) {
		t.Errorf("edited file: %+v", got)
	}
	if got["new.go"] != (fileDelta{3, 0}) {
		t.Errorf("new file: %+v", got)
	}
}

// ---- end to end: a real run tells the swarm ---------------------------------

func TestARunTellsTheSwarmEverythingThatHappened(t *testing.T) {
	f := newSwarm(t, ownFileTicket("T-1"))
	f.agent.act = writesOwnFile
	f.o.repo = f.repo
	events, err := bus.Open(filepath.Join(t.TempDir(), "bus.db"))
	must(t, err)
	t.Cleanup(func() { events.Close() })
	f.o.cfg.Bus = events
	f.o.cfg.Project = "demo"

	f.run()

	count := func(typ string) int {
		got, _ := events.Query(bus.Filter{Types: []string{typ}})
		return len(got)
	}
	if count(bus.EventAgentSpawned) != 1 || count(bus.EventAgentFinished) != 1 {
		t.Errorf("spawned %d, finished %d; want one each", count(bus.EventAgentSpawned), count(bus.EventAgentFinished))
	}

	// What a screen would build from those events.
	tr := newSwarmTracker()
	all, _ := events.Query(bus.Filter{Limit: 100})
	for i := len(all) - 1; i >= 0; i-- {
		tr.apply(all[i])
	}
	view := tr.Swarm()
	if len(view.Agents) != 1 || view.Agents[0].State != "done" || view.Agents[0].Project != "demo" {
		t.Fatalf("agents = %+v", view.Agents)
	}
	var sawAssign, sawVerdict bool
	for _, c := range view.Collab {
		sawAssign = sawAssign || (c.From == orchestratorName && c.To == "Worker T-1" && strings.HasPrefix(c.Text, "Assigned"))
		sawVerdict = sawVerdict || (c.From == qaName && strings.Contains(c.Text, "Tests passed"))
	}
	if !sawAssign || !sawVerdict {
		t.Errorf("collaboration feed is missing the assignment or the QA verdict: %+v", view.Collab)
	}
}

func TestAgentCommandsLeaveMessagesBetweenAgents(t *testing.T) {
	f := newSwarm(t, devTicket("T-1", "a.txt"), devTicket("T-2", "b.txt"))
	f.o.repo = f.repo
	sock := startDaemon(t, f)
	if _, err := f.env.CreateEnv(t.Context(), sandboxSpec("T-1", "a.txt")); err != nil {
		t.Fatal(err)
	}

	call(t, sock, bus.Request{Op: "lock", Project: "demo", Ticket: "T-2", Args: []string{"a.txt"}})
	call(t, sock, bus.Request{Op: "done", Project: "demo", Ticket: "T-1", Params: map[string]string{"msg": "add a"}})

	tr := newSwarmTracker()
	all, _ := f.o.cfg.Bus.Query(bus.Filter{Types: []string{bus.EventAgentCollab}})
	for i := len(all) - 1; i >= 0; i-- {
		tr.apply(all[i])
	}
	var sawLock, sawHandoff, sawProblem bool
	for _, c := range tr.Swarm().Collab {
		sawLock = sawLock || (c.From == "Worker T-1" && c.To == "Worker T-2" && strings.Contains(c.Text, "a.txt"))
		sawHandoff = sawHandoff || (c.From == "Worker T-1" && c.To == qaName && strings.Contains(c.Text, "Handed off"))
		sawProblem = sawProblem || (c.From == qaName && c.To == "Worker T-1")
	}
	if !sawLock || !sawHandoff || !sawProblem {
		t.Errorf("lock %v, handoff %v, QA reply %v in %+v", sawLock, sawHandoff, sawProblem, tr.Swarm().Collab)
	}
}

func TestFinishedAgentsMoveToTheReplayHistory(t *testing.T) {
	tr := newSwarmTracker()
	now := time.Now()
	tr.now = func() time.Time { return now }
	tr.apply(spawnEvent("shop", "T-1", now))
	for i := range historyStream + 10 {
		tr.apply(streamEvent("shop", "T-1", now, map[string]any{"kind": "file", "path": "a.go", "added": i}, "Wrote a.go"))
	}
	tr.apply(bus.Event{Type: bus.EventAgentFinished, Project: "shop", Ticket: "T-1", At: now})

	now = now.Add(swarmLinger + time.Second)
	live := tr.Swarm()
	if len(live.Agents) != 0 || len(live.History) != 0 {
		t.Fatalf("the plain view must stay small: %d agents, %d history", len(live.Agents), len(live.History))
	}
	full := tr.SwarmWithHistory()
	if len(full.History) != 1 || len(full.History[0].Stream) != historyStream {
		t.Fatalf("history = %+v", full.History)
	}
}

func TestHistoryKeepsOnlyTheLatestAgents(t *testing.T) {
	tr := newSwarmTracker()
	now := time.Now()
	tr.now = func() time.Time { return now }
	for i := range maxHistory + 3 {
		id := string(rune('A' + i))
		tr.apply(spawnEvent("shop", id, now))
		tr.apply(bus.Event{Type: bus.EventAgentFinished, Project: "shop", Ticket: id, At: now})
	}
	now = now.Add(swarmLinger + time.Second)
	if n := len(tr.SwarmWithHistory().History); n != maxHistory {
		t.Errorf("history length = %d, want %d", n, maxHistory)
	}
}

func TestTheOrchestratorLooksBusyOnlyWhileSomethingHappens(t *testing.T) {
	tr := newSwarmTracker()
	now := time.Now()
	tr.now = func() time.Time { return now }
	if o := tr.Swarm().Orchestrator; o.Name != orchestratorName || o.Model != defaultOrchestratorModel || o.Busy {
		t.Fatalf("idle orchestrator: %+v", o)
	}
	tr.apply(bus.Event{Type: bus.EventAgentCollab, At: now, Project: "shop", Ticket: "T-1", Message: "Assigned", Data: map[string]any{"from": orchestratorName, "to": "Worker T-1"}})
	if !tr.Swarm().Orchestrator.Busy {
		t.Error("it just spoke, so it is busy")
	}
	now = now.Add(orchestratorBusyFor + time.Second)
	if tr.Swarm().Orchestrator.Busy {
		t.Error("it has been quiet a while")
	}
}

func TestTheOrchestratorModelComesFromTheRoster(t *testing.T) {
	t.Setenv("ORCH_MODEL", "particle-2")
	accounts := []pool.Account{
		{ID: "a", Tiers: map[pool.Tier]pool.TierModel{pool.TierBrain: {Model: "gpt-6.2-sol"}}},
		{ID: "b", Tiers: map[pool.Tier]pool.TierModel{pool.TierVolume: {Model: "${ORCH_MODEL}"}}},
	}
	if got := orchestratorModelOf(accounts); got != "Particle-2" {
		t.Errorf("model = %q, want Particle-2", got)
	}
	if got := orchestratorModelOf(nil); got != defaultOrchestratorModel {
		t.Errorf("no roster: %q", got)
	}
}

func TestSwarmTrackerBoundsAgentsEvenIfFinishedEventsAreDropped(t *testing.T) {
	tr := newSwarmTracker()
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i < maxSwarmAgents+25; i++ {
		tr.apply(spawnEvent("shop", fmt.Sprintf("T-%03d", i), t0.Add(time.Duration(i)*time.Second)))
	}
	if len(tr.agents) != maxSwarmAgents {
		t.Fatalf("agents map size = %d, want %d", len(tr.agents), maxSwarmAgents)
	}
	if _, ok := tr.agents["shop/T-000"]; ok {
		t.Error("expected oldest stale agent T-000 to be evicted")
	}
	newest := fmt.Sprintf("shop/T-%03d", maxSwarmAgents+24)
	if _, ok := tr.agents[newest]; !ok {
		t.Errorf("expected newest agent %s to be retained", newest)
	}
}
