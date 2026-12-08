package kpi

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/koryei/atrui/internal/bus"
)

const (
	maxTextBytes = 240
	maxTailBytes = 600
)

// keyframeOf maps a bus event to a moment of a build. The mapping mirrors the
// events the live swarm view already reads, so a replay shows what the live
// view showed.
func keyframeOf(ev bus.Event) (Keyframe, bool) {
	k := Keyframe{At: ev.At, Project: ev.Project, Ticket: ev.Ticket, Text: clipText(ev.Message, maxTextBytes)}
	switch ev.Type {
	case bus.EventGoalPlanning:
		k.Kind = FramePlan
	case bus.EventGoalPlanned:
		k.Kind, k.Count = FramePlanned, int(number(ev.Data["tasks"]))
	case bus.EventGoalFailed, bus.EventTicketFailed:
		k.Kind = FrameFailed
	case bus.EventGoalCompleted:
		k.Kind = FrameCompleted
	case bus.EventTicketMerged:
		k.Kind = FrameMerged
		k.Added, k.Removed = int(number(ev.Data["added"])), int(number(ev.Data["removed"]))
	case bus.EventAgentSpawned:
		k.Kind, k.Agent = FrameSpawn, "Worker "+ev.Ticket
		k.Role, k.Model = text(ev.Data["role"]), text(ev.Data["model"])
	case bus.EventAgentCollab:
		k.Kind, k.From, k.To = FrameCollab, text(ev.Data["from"]), text(ev.Data["to"])
	case bus.EventAgentFinished:
		k.Kind, k.Agent = FrameFinish, "Worker "+ev.Ticket
		k.Text = text(ev.Data["outcome"])
		k.OK = k.Text == "committed"
	case bus.EventAgentStream:
		k.Agent = "Worker " + ev.Ticket
		return streamFrame(k, ev)
	default:
		return Keyframe{}, false
	}
	return k, true
}

// streamFrame is the keyframe for one agent_stream event: a file edit, a test
// run starting or finishing, or a plain step.
func streamFrame(k Keyframe, ev bus.Event) (Keyframe, bool) {
	switch text(ev.Data["kind"]) {
	case "file":
		k.Kind, k.Path = FrameFile, clipText(text(ev.Data["path"]), maxTextBytes)
		k.Added, k.Removed = int(number(ev.Data["added"])), int(number(ev.Data["removed"]))
	case "check":
		if done, _ := ev.Data["done"].(bool); done {
			k.Kind = FrameTest
			k.OK, _ = ev.Data["ok"].(bool)
			k.Tail = clipText(text(ev.Data["tail"]), maxTailBytes)
		} else {
			k.Kind = FrameTestStart
		}
	case "step":
		k.Kind = FrameStep
	default:
		return Keyframe{}, false
	}
	return k, true
}

// isMilestone says whether a kind is kept even when a goal has reached its
// limit of moments.
func isMilestone(kind string) bool {
	switch kind {
	case FrameFile, FrameStep, FrameTestStart:
		return false
	}
	return true
}

func replay(frames []Keyframe, maxGap time.Duration) Playback {
	out := Playback{Frames: make([]PlayFrame, 0, len(frames))}
	var clock time.Duration
	for i, f := range frames {
		if i > 0 {
			gap := max(f.At.Sub(frames[i-1].At), 0)
			clock += min(gap, maxGap)
		}
		out.Frames = append(out.Frames, PlayFrame{AtMS: clock.Milliseconds(), Keyframe: f})
	}
	out.DurationMS = clock.Milliseconds()
	return out
}

func text(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// clipText cuts s to at most n bytes without splitting a character.
func clipText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	// The ellipsis is inside the limit, not on top of it.
	room := n - len("…")
	if room <= 0 {
		room = n
		s = s[:room]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
		return s
	}
	s = s[:room]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s + "…"
}
