package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

// A goal that is waiting for a person used to be a dead end. The goals list
// showed a red mark and the feed said "needs your help", and neither said what
// the help was, why it was needed, or how to give it. The daemon had written the
// answer all along — a stalled goal keeps its reason in a phase note, a stuck
// task keeps it in its note — and the screen dropped it.
//
// This card is that answer, put where the person already is: above the prompt,
// naming the goal, saying in one sentence what went wrong, and offering the
// three things that can be done about it. The choices are keys rather than
// sentences because a person who has just been told something is stuck should
// not have to work out what to type.
const (
	// needsReasonLines is how much of the reason the card shows. A stopped
	// goal's reason can run to a paragraph; the first few lines say what
	// happened, and the rest is behind ctrl+d.
	needsReasonLines = 3
	// needsCheckLines is how many of the person-only checks the card lists.
	needsCheckLines = 2
)

// The three ways out, spelled the way the daemon's answer command spells them.
const (
	answerRetry  = "retry"
	answerSkip   = "skip"
	answerCancel = "cancel"
)

// needsChoice is one of the three ways out, as the card spells it.
type needsChoice struct {
	key   rune
	verb  string
	label string
}

// needsChoices are the three ways out, in the order they are offered. Retry
// comes first because it is the one that keeps the goal going, and cancel last
// because it is the only one that cannot be taken back.
var needsChoices = []needsChoice{
	{'1', answerRetry, "retry the stuck task"},
	{'2', answerSkip, "skip it and carry on"},
	{'3', answerCancel, "cancel the goal"},
}

// needsGoal is the selected goal when it is waiting for a person, and nil
// otherwise. The card follows the selection, so moving up and down the goals
// list moves the question with it.
func (m model) needsGoal() *web.ThreadView {
	if !m.loaded || m.homeShown() {
		return nil
	}
	threads := m.threads()
	if m.thread < 0 || m.thread >= len(threads) {
		return nil
	}
	t := &threads[m.thread]
	if t.State != "needs you" || strings.TrimSpace(t.NeedsYou) == "" {
		return nil
	}
	// A goal whose card has already been answered stays quiet until its reason
	// changes, so pressing a key does not leave the same question on screen
	// while the daemon catches up.
	if m.needsSeen == needsKey(*t) {
		return nil
	}
	return t
}

// needsKey identifies one question. The reason is part of it, so a goal that is
// retried and then stops for a different reason asks again.
func needsKey(t web.ThreadView) string { return t.ID + "\x00" + t.NeedsYou }

// needsView draws the card, or nothing when no goal is waiting.
//
// room is how many lines it may use. The card gives up its detail before it
// gives up itself: the reason shrinks first, then the checks, and only when
// there is no room left for the choices does it stop being drawn at all. A
// question with no way to answer it is worse than no question.
func (m model) needsView(width, room int) string {
	t := m.needsGoal()
	if t == nil {
		return ""
	}
	// The heading, the choices, the hint and the two borders are the part that
	// cannot go, so a card with less room than that is not drawn.
	const fixed = 5
	if room < fixed {
		return ""
	}
	detail := room - fixed
	inner := max(width-4, 8)
	rows := []string{
		crimsonStyle.Render("◈ Needs you") + mutedStyle.Render(" · ") + boldStyle.Render(clip(t.Title, max(inner-14, 8))),
	}
	// The checks are the part of a goal no agent can finish, so they are named
	// here rather than left in the feed where they were buried. They are kept
	// ahead of the reason when there is only room for one of the two, because
	// they are the thing only the person can act on.
	checks := t.Checks
	if len(checks) > needsCheckLines {
		checks = checks[:needsCheckLines]
	}
	if len(checks) > 0 && detail > 0 {
		for _, check := range checks {
			rows = append(rows, mutedStyle.Render("Only you can check: ")+inkStyle.Render(clip(check, max(inner-20, 8))))
			detail--
		}
	}
	for i, line := range wrapLines(t.NeedsYou, inner) {
		if i == needsReasonLines || detail <= 0 {
			if i > 0 {
				rows = append(rows, mutedStyle.Render("…"))
			}
			break
		}
		rows = append(rows, inkStyle.Render(line))
		detail--
	}
	var keys []string
	for _, c := range needsChoices {
		keys = append(keys, amberStyle.Render(string(c.key))+" "+mutedStyle.Render(c.label))
	}
	rows = append(rows, strings.Join(keys, mutedStyle.Render("   ")))
	rows = append(rows, dimStyle.Render("or type an answer below"))
	return popoverBox(strings.Join(rows, "\n"), width)
}

// needsChoiceAt reads a key press as one of the three ways out. It only answers
// while the card is on screen, so the same key still switches views when
// nothing is waiting.
func (m model) needsChoiceAt(r rune) (string, bool) {
	if m.needsGoal() == nil {
		return "", false
	}
	for _, c := range needsChoices {
		if c.key == r {
			return c.verb, true
		}
	}
	return "", false
}

// answerNeeds sends the person's choice to the daemon and takes the card down.
// The goal is remembered as answered, so the card does not come back on the
// next refresh while the daemon is still working through it.
func (m model) answerNeeds(verb string) (model, tea.Cmd) {
	t := m.needsGoal()
	if t == nil {
		return m, nil
	}
	m.needsSeen = needsKey(*t)
	m.flash, m.flashOK = "Telling Atrui to "+verb+"…", true
	return m, m.submit("answer "+t.ID+" "+verb, false)
}

// wrapLines breaks text into lines no wider than width, keeping the words
// whole. It is used for the reason, which is a sentence written for a person
// rather than a column of data.
func wrapLines(text string, width int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	width = max(width, 8)
	var out []string
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		line := ""
		for _, word := range strings.Fields(para) {
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= width:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
