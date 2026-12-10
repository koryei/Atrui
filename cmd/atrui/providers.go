package main

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/web"
)

// Provider states, in the words the screens show.
const (
	providerReady    = "ready"
	providerBusy     = "busy"
	providerResting  = "resting"
	providerNoBudget = "out of budget"
)

// providerViews groups the pay-per-use accounts and the subscription seats by
// the service they belong to, so a person sees "OpenAI, 2 keys, $1.20 of $20"
// and not a list of internal ids.
func providerViews(accounts []pool.Account, seats []pool.Seat) []web.ProviderView {
	groups := map[string]*providerGroup{}
	var order []string
	group := func(name, unit string) *providerGroup {
		g, ok := groups[name]
		if !ok {
			g = &providerGroup{name: name, unit: unit}
			groups[name], order = g, append(order, name)
		}
		return g
	}

	for _, a := range accounts {
		g := group(accountProviderName(a), "key")
		g.count++
		g.active += a.InFlight
		g.spent += paidToday(a)
		g.held += a.HeldTodayUSD
		g.cap += a.DailyBudgetUSD
		g.states = append(g.states, accountState(a))
	}
	for _, s := range seats {
		g := group(seatProviderName(s.Provider), "seat")
		g.count++
		if s.State == pool.StateBusy {
			g.active++
		}
		g.states = append(g.states, seatState(s))
	}

	sort.Strings(order)
	views := make([]web.ProviderView, 0, len(order))
	for _, name := range order {
		g := groups[name]
		views = append(views, web.ProviderView{
			Name: g.name, Detail: plural(g.count, g.unit), State: g.state(),
			Active: g.active, SpentTodayUSD: g.spent, HeldTodayUSD: g.held, DailyCapUSD: g.cap,
		})
	}
	return views
}

type providerGroup struct {
	name, unit       string
	count            int
	active           int
	spent, held, cap float64
	states           []string
}

// state is what the group as a whole is doing: ready if any member can take
// work, otherwise the most informative reason it cannot.
func (g *providerGroup) state() string {
	seen := map[string]bool{}
	for _, s := range g.states {
		seen[s] = true
	}
	for _, s := range []string{providerBusy, providerReady, providerResting, providerNoBudget} {
		if seen[s] {
			return s
		}
	}
	return providerReady
}

func accountState(a pool.Account) string {
	switch {
	case a.State == pool.StateCooldown:
		return providerResting
	case a.State == pool.StateBudgetPaused || (a.DailyBudgetUSD > 0 && a.RemainingTodayUSD <= 0):
		return providerNoBudget
	case a.InFlight > 0:
		return providerBusy
	}
	return providerReady
}

func seatState(s pool.Seat) string {
	switch s.State {
	case pool.StateCooldown:
		return providerResting
	case pool.StateBusy:
		return providerBusy
	}
	return providerReady
}

func seatProviderName(p pool.Provider) string {
	switch p {
	case pool.ProviderClaude:
		return "Claude subscription"
	case pool.ProviderVibe:
		return "Mistral Vibe subscription"
	}
	return "ChatGPT subscription"
}

// accountProviderName names the service an account talks to.
func accountProviderName(a pool.Account) string {
	switch a.ProviderType {
	case pool.ProviderAgentRun:
		return "AgentRun Cloud"
	case pool.ProviderBedrock:
		return "Amazon Bedrock"
	case pool.ProviderAnthropic:
		return "Anthropic"
	}
	host := a.BaseURL
	if u, err := url.Parse(a.BaseURL); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	switch {
	case strings.HasSuffix(host, "openai.com"):
		return "OpenAI"
	case strings.HasSuffix(host, "anthropic.com"):
		return "Anthropic"
	case strings.HasSuffix(host, "openrouter.ai"):
		return "OpenRouter"
	case strings.HasSuffix(host, "deepseek.com"):
		return "DeepSeek"
	case host == "localhost" || host == "127.0.0.1":
		return "Local model"
	case host == "":
		return "Custom gateway"
	}
	return host
}

// moneyLine is "$1.20 of $20 today", or just "$1.20 today" without a cap.
func moneyLine(spent, cap float64) string {
	if cap > 0 {
		return fmt.Sprintf("$%.2f of $%.2f today", spent, cap)
	}
	return fmt.Sprintf("$%.2f today", spent)
}
