package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/koryei/atrui/internal/web"
)

var (
	titleStyle  = lipgloss.NewStyle().Bold(true)
	activeTab   = lipgloss.NewStyle().Bold(true).Underline(true)
	mutedStyle  = lipgloss.NewStyle().Faint(true)
	headerStyle = lipgloss.NewStyle().Bold(true).Faint(true)
)

func run(ctx context.Context, src Source, in io.Reader, out io.Writer) error {
	opts := []tea.ProgramOption{tea.WithContext(ctx), tea.WithAltScreen()}
	if in != nil {
		opts = append(opts, tea.WithInput(in))
	}
	if out != nil {
		opts = append(opts, tea.WithOutput(out))
	}
	_, err := tea.NewProgram(newModel(src), opts...).Run()
	if err != nil && ctx.Err() != nil {
		return nil // the daemon is stopping; that is not an error
	}
	return err
}

func (m model) View() string {
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString("\n\n")
	switch {
	case !m.loaded:
		b.WriteString(mutedStyle.Render("Loading..."))
	case m.loadErr != nil:
		b.WriteString("Could not read the status: " + m.loadErr.Error())
	default:
		b.WriteString(m.body())
	}
	b.WriteString("\n\n" + m.footer())
	return b.String()
}

func (m model) header() string {
	names := make([]string, tabCount)
	for i, n := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, n)
		if tab(i) == m.tab {
			label = activeTab.Render(label)
		}
		names[i] = label
	}
	return titleStyle.Render("Atrui") + "  " + strings.Join(names, "   ") + "\n" + m.scorecard()
}

// scorecard is the one-line "Wrapped" summary shown above every tab.
func (m model) scorecard() string {
	k := m.status.KPIs
	if k == nil {
		return mutedStyle.Render("Wrapped: no event log")
	}
	cache := "cache hit: no data yet"
	if k.HasCacheData {
		cache = fmt.Sprintf("cache hit %.1f%%", k.CacheHitPct)
	}
	line := fmt.Sprintf("Wrapped (24h): %d commits | %.2f/hour | first-pass %.0f%% | %s | $%.3f per commit | +%d/-%d lines",
		k.Commits, k.CommitsPerHour, k.FirstPassPct, cache, k.CostPerCommitUSD, k.LinesAdded, k.LinesRemoved)
	return mutedStyle.Render(line)
}

func (m model) footer() string {
	if m.typing {
		return ":" + m.input + "_"
	}
	help := "1/2/3 or Tab: switch  :goal  :budget  :project  q: quit"
	if m.message != "" {
		return m.message + "\n" + mutedStyle.Render(help)
	}
	return mutedStyle.Render(help)
}

func (m model) body() string {
	switch m.tab {
	case tabProjects:
		return projectsView(m.status)
	case tabAccounts:
		return accountsView(m.status)
	}
	return threadsView(m.status)
}

func threadsView(s web.Status) string {
	if len(s.ActiveRoutes) == 0 && len(s.Worktrees) == 0 {
		return mutedStyle.Render("Nothing is running right now.")
	}
	var b strings.Builder
	b.WriteString(headerStyle.Render(fmt.Sprintf("%-14s %-14s %-14s %s", "TICKET", "ACCOUNT", "MODEL", "RUNNING FOR")) + "\n")
	for _, r := range s.ActiveRoutes {
		age := time.Since(r.Since).Truncate(time.Second)
		fmt.Fprintf(&b, "%-14s %-14s %-14s %s\n", clip(r.TicketID, 14), r.AccountID, clip(r.Model, 14), age)
	}
	for _, w := range s.Worktrees {
		fmt.Fprintf(&b, "%s  %s\n", mutedStyle.Render("worktree"), clip(w.TicketID+" on "+w.Branch, 60))
	}
	return b.String()
}

func projectsView(s web.Status) string {
	if len(s.Projects) == 0 {
		return mutedStyle.Render("No projects. Add one with :project add <path>")
	}
	var b strings.Builder
	b.WriteString(headerStyle.Render(fmt.Sprintf("%-18s %-9s %5s %7s %5s %8s  %s", "PROJECT", "MODE", "TODO", "RUNNING", "DONE", "BLOCKED", "SPENT TODAY")) + "\n")
	for _, p := range s.Projects {
		spent := fmt.Sprintf("$%.2f", p.SpentTodayUSD)
		if p.DailyBudgetUSD > 0 {
			spent += fmt.Sprintf(" of $%.2f", p.DailyBudgetUSD)
		}
		fmt.Fprintf(&b, "%-18s %-9s %5d %7d %5d %8d  %s\n", clip(p.Name, 18), p.Mode, p.Todo, p.InProgress, p.Done, p.Blocked, spent)
	}
	return b.String()
}

func accountsView(s web.Status) string {
	if len(s.Accounts) == 0 {
		return mutedStyle.Render("No API accounts in the roster.")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Today: $%.2f of $%.2f spent, $%.2f left. Burn $%.2f/day.\n\n",
		s.Budget.SpentTodayUSD, s.Budget.DailyBudgetUSD, s.Budget.RemainingTodayUSD, s.Budget.BurnPerDayUSD)
	b.WriteString(headerStyle.Render(fmt.Sprintf("%-14s %-9s %-7s %-22s %s", "ACCOUNT", "STATE", "RUNNING", "TODAY", "DAYS LEFT")) + "\n")
	for _, a := range s.Accounts {
		fmt.Fprintf(&b, "%-14s %-9s %3d/%-3d %-22s %s\n", clip(a.ID, 14), a.State, a.InFlight, a.MaxConcurrent,
			bar(a.SpentTodayUSD, a.DailyBudgetUSD, 12)+fmt.Sprintf(" $%.2f", a.SpentTodayUSD), daysLeft(a.DaysLeftAtBurn))
	}
	if k := s.KPIs; k != nil && k.HasCacheData {
		fmt.Fprintf(&b, "\nPrompt cache: %s %.1f%% (target 92-97%%, measured from provider reports)\n", bar(k.CacheHitPct, 100, 20), k.CacheHitPct)
	}
	return b.String()
}

func daysLeft(d float64) string {
	if d <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f", d)
}

// bar draws a progress bar of the given width for used out of limit.
func bar(used, limit float64, width int) string {
	if limit <= 0 {
		return strings.Repeat("-", width)
	}
	full := min(max(int(used/limit*float64(width)+0.5), 0), width)
	return strings.Repeat("#", full) + strings.Repeat(".", width-full)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "~"
	}
	return s
}
