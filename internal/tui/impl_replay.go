package tui

import (
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/koryei/atrui/internal/web"
)

// Replay mode lets a person watch the recent past of the swarm again, sped
// up, as if it were happening now. It uses only what the daemon already
// reports: the agents (running and recently finished), their short streams and
// the message feed. Nothing is recorded on the screen's side.

// replayEvery is how often a replay moves forward on screen.
const replayEvery = 200 * time.Millisecond

// replaySpeeds is what the r key steps through; 0 means live.
var replaySpeeds = []int{0, 1, 5, 20}

// replayTickMsg moves a replay forward. gen says which replay it belongs to,
// so a replay that was switched off cannot keep an old clock running.
type replayTickMsg struct {
	at  time.Time
	gen int
}

func replayTick(gen int) tea.Cmd {
	return tea.Tick(replayEvery, func(t time.Time) tea.Msg { return replayTickMsg{at: t, gen: gen} })
}

// onReplayKey steps live → 1x → 5x → 20x → live. The clock starts at the
// beginning of what can be replayed each time replay is switched on.
func (m model) onReplayKey() (model, tea.Cmd) {
	i := slices.Index(replaySpeeds, m.replaySpeed)
	m.replaySpeed = replaySpeeds[(i+1)%len(replaySpeeds)]
	switch m.replaySpeed {
	case 0:
		m.replayGen++ // any tick still on its way is now ignored
		return m, nil
	case 1:
		m.replayGen++
		m.replayLast = time.Time{}
		from, _, _ := replayWindow(m.status.Swarm)
		m.replayAt = from
		return m, replayTick(m.replayGen)
	}
	return m, nil // 5x and 20x keep the same clock running faster
}

// onReplayTick moves the replay clock by the real time that has passed times
// the speed, and starts over once it reaches the end of what was recorded.
func (m model) onReplayTick(msg replayTickMsg) (model, tea.Cmd) {
	if m.replaySpeed == 0 || msg.gen != m.replayGen {
		return m, nil
	}
	from, to, ok := replayWindow(m.status.Swarm)
	if ok {
		if !m.replayLast.IsZero() {
			m.replayAt = m.replayAt.Add(msg.at.Sub(m.replayLast) * time.Duration(m.replaySpeed))
		}
		if m.replayAt.Before(from) || m.replayAt.After(to) {
			m.replayAt = from
		}
	}
	m.replayLast = msg.at
	return m, replayTick(m.replayGen)
}

// replayAgents is every agent the replay can show: the running and recently
// finished ones plus the older history, oldest first, each once.
func replayAgents(sw web.SwarmView) []web.SwarmAgentView {
	seen := map[string]bool{}
	var all []web.SwarmAgentView
	for _, group := range [][]web.SwarmAgentView{sw.Agents, sw.History} {
		for _, a := range group {
			if !seen[a.ID] {
				seen[a.ID] = true
				all = append(all, a)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b web.SwarmAgentView) int { return a.Started.Compare(b.Started) })
	return all
}

// replayWindow is the stretch of time that can be replayed: from the first
// agent starting to the last thing that happened. ok is false when there is
// nothing to replay.
func replayWindow(sw web.SwarmView) (from, to time.Time, ok bool) {
	for _, a := range replayAgents(sw) {
		if from.IsZero() || a.Started.Before(from) {
			from = a.Started
		}
		for _, end := range []time.Time{a.Ended, lastStreamAt(a)} {
			if end.After(to) {
				to = end
			}
		}
	}
	for _, c := range sw.Collab {
		if c.At.After(to) {
			to = c.At
		}
	}
	return from, to, !from.IsZero() && to.After(from)
}

func lastStreamAt(a web.SwarmAgentView) time.Time {
	if len(a.Stream) == 0 {
		return time.Time{}
	}
	return a.Stream[len(a.Stream)-1].At
}

// replayView is the swarm as it looked at time t: only the agents that had
// started, each with just the edits and messages up to then, and the state,
// line counts and cost it had reached by then. It never changes its input.
func replayView(sw web.SwarmView, t time.Time) web.SwarmView {
	_, windowEnd, _ := replayWindow(sw)
	out := web.SwarmView{Orchestrator: sw.Orchestrator, Projects: sw.Projects}
	for _, a := range replayAgents(sw) {
		if a.Started.After(t) {
			continue
		}
		out.Agents = append(out.Agents, replayAgent(a, t, windowEnd))
	}
	slices.Reverse(out.Agents) // the live view lists the newest first
	for _, c := range sw.Collab {
		if !c.At.After(t) {
			out.Collab = append(out.Collab, c)
		}
	}
	out.Orchestrator.Busy = false
	for _, a := range out.Agents {
		if a.Ended.IsZero() {
			out.Orchestrator.Busy = true
		}
	}
	return out
}

// replayAgent is one agent at time t. windowEnd stands in for the end of an
// agent that is still running in the live data.
func replayAgent(a web.SwarmAgentView, t, windowEnd time.Time) web.SwarmAgentView {
	end := a.Ended
	if end.IsZero() {
		end = windowEnd
	}
	// A copy of the stream, cut at t, so the original is left alone.
	var stream []web.SwarmStreamView
	var added, removed int
	for _, s := range a.Stream {
		if s.At.After(t) {
			break
		}
		stream = append(stream, s)
		if s.Kind == "file" {
			added += s.Added
			removed += s.Removed
		}
	}
	if !a.Ended.IsZero() && !t.Before(a.Ended) {
		a.Stream = stream
		return a // finished by t: its final numbers stand
	}
	a.Ended = time.Time{}
	a.Stream, a.Added, a.Removed = stream, added, removed
	a.State, a.Step = "working", "Starting"
	if n := len(stream); n > 0 {
		last := stream[n-1]
		a.Step = last.Text
		if a.Step == "" && last.Path != "" {
			a.Step = "Wrote " + last.Path // an edit has a path but may carry no words
		}
		if last.Kind == "check" && !last.Done {
			a.State = "testing"
		}
	}
	// Cost grows in step with the time spent, as a fair picture of the run.
	if span := end.Sub(a.Started); span > 0 {
		a.CostUSD *= min(float64(t.Sub(a.Started))/float64(span), 1)
	}
	return a
}
