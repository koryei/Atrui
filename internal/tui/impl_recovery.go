package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// When a goal cannot start because the project's own tests already fail, the
// screen offers the two ways out as a choice rather than telling a person to go
// and edit a file by hand. It is a popover for the same reason the project
// switcher is: it appears in the middle of something else, and it goes away
// again as soon as it is answered.
//
// The two choices are spelled the way the daemon's command line spells them.
const (
	recoveryFix  = "fix"
	recoveryGate = "gate"
)

// recoveryItems is the two ways out, as popover rows. The second is left out
// when Atrui could not work out a build check, because offering a choice that
// cannot work is worse than offering one.
func (m model) recoveryItems() []popoverItem {
	if m.recovery == nil {
		return nil
	}
	items := []popoverItem{{
		label:    "Fix the failing tests first",
		note:     "a repair goal, checked with the build until they pass",
		shortcut: "1",
		run:      func(m model) (model, tea.Cmd) { return m.chooseRecovery(recoveryFix) },
	}}
	if m.recovery.BuildCmd != "" {
		items = append(items, popoverItem{
			label:    "Use the build check for this goal",
			note:     m.recovery.BuildCmd,
			shortcut: "2",
			run:      func(m model) (model, tea.Cmd) { return m.chooseRecovery(recoveryGate) },
		})
	}
	return items
}

// chooseRecovery sends the person's choice to the daemon and closes the card.
// The goal is remembered as answered, so the card does not come back on the
// next refresh.
func (m model) chooseRecovery(choice string) (model, tea.Cmd) {
	if m.recovery == nil {
		return m, nil
	}
	goal := m.recovery.Goal
	m.recoverySeen = goal
	m.recovery = nil
	m.pop = popover{}
	m.flash, m.flashOK = "Working on it…", true
	return m, m.submit("recover "+goal+" "+choice, false)
}

// dismissRecovery closes the card without choosing. It is remembered, because
// a card that reappears every two seconds is nagging rather than helping.
func (m model) dismissRecovery() model {
	if m.recovery != nil {
		m.recoverySeen = m.recovery.Goal
	}
	m.recovery = nil
	m.pop = popover{}
	return m
}

// offerRecovery opens the card when a goal could not start because the
// project's tests already fail. It opens once per goal, and never over a menu
// the person is already using.
func (m model) offerRecovery() model {
	r := m.status.Recovery
	if r == nil || r.Goal == "" || r.Goal == m.recoverySeen {
		return m
	}
	if m.pop.kind != popoverNone {
		return m
	}
	m.recovery = r
	m.pop = popover{kind: popoverRecovery, standalone: true}
	return m
}

// recoveryView draws the card: what went wrong, the two ways out, and the keys.
func (m model) recoveryView(width int) string {
	r := m.recovery
	if r == nil {
		return ""
	}
	rows := []string{
		mutedStyle.Render("The project's tests already fail"),
		dimStyle.Render(clip(oneLine(r.Message), max(width-4, 8))),
	}
	for i, item := range m.recoveryItems() {
		rows = append(rows, popoverRow(item, i == m.pop.cursor, width-4))
	}
	rows = append(rows, dimStyle.Render("enter choose · esc not now"))
	return popoverBox(strings.Join(rows, "\n"), width)
}
