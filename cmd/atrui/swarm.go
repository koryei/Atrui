package main

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/web"
)

// swarmTracker keeps the live picture of the swarm: which agents are working,
// what each is doing, and what they have said to each other. It learns
// everything from events on the bus, so it needs no hooks into the work loop.
// The terminal view and the browser both read it.
type swarmTracker struct {
	now func() time.Time
	// orchestratorModel is the friendly name of the model that plans the work.
	orchestratorModel string
	// lastSpoke is when the orchestrator last sent or received a message.
	lastSpoke time.Time

	mu     sync.Mutex
	agents map[string]*swarmAgent
	collab []web.SwarmCollabView // newest first
	// history keeps agents that finished a while ago, newest first, so the
	// terminal can replay a wave after the cards have left the screen.
	history []web.SwarmAgentView
	subs    map[chan struct{}]struct{}
}

// swarmAgent is one worker as the tracker sees it.
type swarmAgent struct {
	view  web.SwarmAgentView
	files map[string]fileDelta // each file's latest change, so rewrites do not add up
}

const (
	// swarmLinger is how long a finished agent stays on screen, so a person
	// who looks up just after it finished still sees how it ended.
	swarmLinger = 45 * time.Second
	// maxStreamLines and maxCollabLines bound what is kept in memory.
	maxStreamLines = 60
	maxCollabLines = 80
	maxSwarmAgents = 100
	// maxHistory and historyStream bound what the replay remembers: the last
	// dozen finished agents, each with its last twenty edits.
	maxHistory    = 12
	historyStream = 20
	// orchestratorBusyFor is how long after a message the orchestrator still
	// counts as busy.
	orchestratorBusyFor = 10 * time.Second
)

func newSwarmTracker() *swarmTracker {
	return &swarmTracker{now: time.Now, orchestratorModel: defaultOrchestratorModel, agents: map[string]*swarmAgent{}, subs: map[chan struct{}]struct{}{}}
}

// swarmEventTypes are the events the tracker reads.
var swarmEventTypes = []string{
	bus.EventAgentSpawned, bus.EventAgentCollab, bus.EventAgentStream, bus.EventAgentFinished,
	bus.EventRunUsage, bus.EventTicketMerged, bus.EventTicketFailed,
}

// start follows the bus until ctx ends. It subscribes before returning, so no
// event published after start is missed, and it reads back the recent messages,
// so a screen opened after the daemon restarted still has a feed.
func (t *swarmTracker) start(ctx context.Context, b bus.Bus) func() {
	events, cancel := b.Subscribe(256, swarmEventTypes...)
	t.restoreCollab(b)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t.follow(ctx, events, cancel)
	}()
	return func() { <-done }
}

func (t *swarmTracker) follow(ctx context.Context, events <-chan bus.Event, cancel func()) {
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			t.apply(ev)
		}
	}
}

// restoreCollab loads the latest agent messages from the event log.
func (t *swarmTracker) restoreCollab(b bus.Bus) {
	old, err := b.Query(bus.Filter{Types: []string{bus.EventAgentCollab}, Limit: maxCollabLines})
	if err != nil {
		return
	}
	t.mu.Lock()
	for _, ev := range slices.Backward(old) { // oldest first, so newest ends on top
		t.addCollab(ev)
	}
	t.mu.Unlock()
}

func agentKey(ev bus.Event) string { return ev.Project + "/" + ev.Ticket }

// apply folds one event into the picture and tells watchers.
func (t *swarmTracker) apply(ev bus.Event) {
	t.mu.Lock()
	changed := t.fold(ev)
	t.mu.Unlock()
	if changed {
		t.notify()
	}
}

// fold updates the state for one event. The caller holds the lock.
func (t *swarmTracker) fold(ev bus.Event) bool {
	if ev.Type == bus.EventAgentCollab {
		t.addCollab(ev)
		return true
	}
	if ev.Type == bus.EventAgentSpawned {
		t.spawn(ev)
		return true
	}
	agent := t.agents[agentKey(ev)]
	if agent == nil {
		return false // an event about a run that was never seen starting
	}
	v := &agent.view
	switch ev.Type {
	case bus.EventAgentStream:
		agent.stream(ev)
	case bus.EventRunUsage:
		cost, _ := ev.Data["cost_usd"].(float64)
		v.CostUSD += cost
	case bus.EventTicketMerged:
		v.State, v.Step = "done", "Committed"
	case bus.EventTicketFailed:
		v.State, v.Step = "stopped", "Hit a snag"
	case bus.EventAgentFinished:
		v.Ended = ev.At
		if v.State == "working" || v.State == "testing" {
			v.State, v.Step = "stopped", "Stopped"
		}
	}
	return true
}

func (t *swarmTracker) spawn(ev bus.Event) {
	key := agentKey(ev)
	t.agents[key] = &swarmAgent{files: map[string]fileDelta{}, view: web.SwarmAgentView{
		ID: key, Project: ev.Project, Ticket: ev.Ticket, Name: agentName(ev.Ticket),
		Title: ev.Message, Role: dataString(ev, "role"), Model: dataString(ev, "model"),
		State: "working", Step: "Getting started", Started: ev.At,
		Files: dataStrings(ev, "files"),
	}}
	if len(t.agents) > maxSwarmAgents {
		t.dropOldestEnded()
	}
}

// dropOldestEnded keeps memory bounded when many agents come and go.
// If EventAgentFinished was dropped for older agents, it falls back to
// evicting the oldest stale agent.
func (t *swarmTracker) dropOldestEnded() {
	var oldestKey string
	var oldest time.Time
	for key, a := range t.agents {
		if a.view.Ended.IsZero() {
			continue
		}
		if oldestKey == "" || a.view.Ended.Before(oldest) {
			oldestKey, oldest = key, a.view.Ended
		}
	}
	if oldestKey == "" {
		for key, a := range t.agents {
			at := a.view.Started
			if n := len(a.view.Stream); n > 0 && a.view.Stream[n-1].At.After(at) {
				at = a.view.Stream[n-1].At
			}
			if oldestKey == "" || at.Before(oldest) {
				oldestKey, oldest = key, at
			}
		}
	}
	delete(t.agents, oldestKey)
}

// stream adds one live edit or test step to an agent.
func (a *swarmAgent) stream(ev bus.Event) {
	v := &a.view
	line := web.SwarmStreamView{
		At: ev.At, Kind: dataString(ev, "kind"), Text: ev.Message, Path: dataString(ev, "path"),
		Added: dataInt(ev, "added"), Removed: dataInt(ev, "removed"),
		Done: dataBool(ev, "done"), OK: dataBool(ev, "ok"), Tail: dataString(ev, "tail"),
	}
	v.Stream = append(v.Stream, line)
	if len(v.Stream) > maxStreamLines {
		v.Stream = v.Stream[len(v.Stream)-maxStreamLines:]
	}
	if line.Text != "" && v.State != "done" && v.State != "stopped" {
		v.Step = line.Text
	}
	switch {
	case line.Kind == "file" && line.Path != "":
		a.files[line.Path] = fileDelta{line.Added, line.Removed}
		v.Added, v.Removed = 0, 0
		for _, d := range a.files {
			v.Added, v.Removed = v.Added+d.added, v.Removed+d.removed
		}
	case line.Kind == "check" && v.State != "done" && v.State != "stopped":
		v.State = "testing"
		if line.Done {
			v.State = "working"
		}
	}
}

func (t *swarmTracker) addCollab(ev bus.Event) {
	if dataString(ev, "from") == orchestratorName || dataString(ev, "to") == orchestratorName {
		t.lastSpoke = ev.At
	}
	t.collab = slices.Insert(t.collab, 0, web.SwarmCollabView{
		At: ev.At, Project: ev.Project, From: dataString(ev, "from"), To: dataString(ev, "to"), Text: ev.Message,
	})
	if len(t.collab) > maxCollabLines {
		t.collab = t.collab[:maxCollabLines]
	}
}

// dataStrings reads a list of words from an event, which JSON brings back as
// a list of anything.
func dataStrings(ev bus.Event, key string) []string {
	switch v := ev.Data[key].(type) {
	case []string:
		return slices.Clone(v)
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Swarm is the current picture. Agents that finished a while ago are left out.
func (t *swarmTracker) Swarm() web.SwarmView {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()

	view := web.SwarmView{Agents: []web.SwarmAgentView{}, Collab: slices.Clone(t.collab), Projects: []string{}}
	for key, a := range t.agents {
		if !a.view.Ended.IsZero() && now.Sub(a.view.Ended) > swarmLinger {
			t.retire(key, a)
			continue
		}
		copied := a.view
		copied.Stream = slices.Clone(a.view.Stream)
		view.Agents = append(view.Agents, copied)
		if !slices.Contains(view.Projects, copied.Project) {
			view.Projects = append(view.Projects, copied.Project)
		}
	}
	slices.SortFunc(view.Agents, func(a, b web.SwarmAgentView) int { return b.Started.Compare(a.Started) })
	slices.Sort(view.Projects)
	if view.Collab == nil {
		view.Collab = []web.SwarmCollabView{}
	}
	view.Orchestrator = web.SwarmOrchestrator{Name: orchestratorName, Model: t.orchestratorModel, Busy: t.busy(view.Agents, now)}
	return view
}

// busy says whether the orchestrator should look alive: an agent is working,
// or it spoke a moment ago. The caller holds the lock.
func (t *swarmTracker) busy(agents []web.SwarmAgentView, now time.Time) bool {
	for _, a := range agents {
		if a.State == "working" || a.State == "testing" {
			return true
		}
	}
	return !t.lastSpoke.IsZero() && now.Sub(t.lastSpoke) < orchestratorBusyFor
}

// retire moves a finished agent from the live set into the replay history,
// keeping only its last few edits. The caller holds the lock.
func (t *swarmTracker) retire(key string, a *swarmAgent) {
	delete(t.agents, key)
	kept := a.view
	kept.Stream = slices.Clone(kept.Stream[max(len(kept.Stream)-historyStream, 0):])
	t.history = slices.Insert(t.history, 0, kept)
	if len(t.history) > maxHistory {
		t.history = t.history[:maxHistory]
	}
}

// SwarmWithHistory is Swarm plus the agents the replay may show. The live
// stream sends plain Swarm, which is smaller.
func (t *swarmTracker) SwarmWithHistory() web.SwarmView {
	view := t.Swarm()
	t.mu.Lock()
	view.History = slices.Clone(t.history)
	t.mu.Unlock()
	return view
}

// Watch signals whenever the swarm changes. Signals are merged: a watcher that
// is slow sees one signal for several changes.
func (t *swarmTracker) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	t.mu.Lock()
	t.subs[ch] = struct{}{}
	t.mu.Unlock()
	return ch, func() {
		t.mu.Lock()
		delete(t.subs, ch)
		t.mu.Unlock()
	}
}

func (t *swarmTracker) notify() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for ch := range t.subs {
		select {
		case ch <- struct{}{}:
		default: // already signalled
		}
	}
}
