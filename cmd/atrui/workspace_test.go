package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/pool"
)

func TestTasksAreGroupedUnderTheGoalTheyCameFrom(t *testing.T) {
	goals := []goalRecord{
		{ID: "g2", Title: "Add search", State: goalPlanned, Created: time.Now()},
		{ID: "g1", Title: "Add login", State: goalPlanned, Created: time.Now().Add(-time.Hour)},
		{ID: "g3", Title: "Add billing", State: goalPlanning, Created: time.Now()},
	}
	tickets := []blackboard.Ticket{
		{ID: "a", Title: "login form", Thread: "g1", Status: blackboard.StatusDone},
		{ID: "b", Title: "login api", Thread: "g1", Status: blackboard.StatusInProgress},
		{ID: "c", Title: "search box", Thread: "g2", Status: blackboard.StatusDone},
		{ID: "d", Title: "old task", Status: blackboard.StatusTodo},
	}

	threads := buildThreads("demo", goals, tickets, map[string]string{"a": "abc1234"})

	byID := map[string]string{}
	for _, th := range threads {
		byID[th.ID] = th.State
	}
	want := map[string]string{"g1": threadWorking, "g2": threadDone, "g3": threadPlanning, boardThreadID: threadWorking}
	for id, state := range want {
		if byID[id] != state {
			t.Errorf("thread %s is %q, want %q (all: %v)", id, byID[id], state, byID)
		}
	}
	if threads[0].Tasks[0].Commit != "abc1234" && threads[1].Tasks[0].Commit != "abc1234" {
		t.Errorf("a finished task lost its commit: %+v", threads)
	}
}

func TestAThreadWithAStuckTaskOrAFailedPlanAsksForHelp(t *testing.T) {
	stuck := buildThreads("p", []goalRecord{{ID: "g", Title: "x", State: goalPlanned}},
		[]blackboard.Ticket{{ID: "a", Thread: "g", Status: blackboard.StatusBlocked}}, nil)
	failed := buildThreads("p", []goalRecord{{ID: "g", Title: "x", State: goalFailed}}, nil, nil)
	empty := buildThreads("p", []goalRecord{{ID: "g", Title: "x", State: goalPlanned}}, nil, nil)

	for name, got := range map[string]string{"stuck": stuck[0].State, "failed": failed[0].State, "planned nothing": empty[0].State} {
		if got != threadNeedsYou {
			t.Errorf("%s: state %q, want %q", name, got, threadNeedsYou)
		}
	}
}

func TestEventsBecomePlainSentences(t *testing.T) {
	titles := func(id string) string { return map[string]string{"T-1": "Add the login form"}[id] }
	cases := []struct {
		name string
		ev   bus.Event
		want string
	}{
		{"planning", bus.Event{Type: eventGoalPlanning, Message: "Add login"}, "Planning: “Add login”"},
		{"planned", bus.Event{Type: eventGoalPlanned, Data: map[string]any{"tasks": 6}}, "Planned 6 tasks"},
		{"one task", bus.Event{Type: eventGoalPlanned, Data: map[string]any{"tasks": float64(1)}}, "Planned 1 task"},
		{"started", bus.Event{Type: bus.EventTicketStarted, Ticket: "T-1"}, "Building “Add the login form”"},
		{"tested", bus.Event{Type: bus.EventTicketMerged, Ticket: "T-1", Message: "Add the login form", Data: map[string]any{"tested": true, "sha": "0123456789abcdef"}}, "Tests passed • Committed “Add the login form”"},
		{"untested", bus.Event{Type: bus.EventTicketMerged, Message: "Fix typo", Data: map[string]any{"sha": "abcdef1234"}}, "Committed “Fix typo”"},
		{"spent", bus.Event{Type: bus.EventRunUsage, Ticket: "T-1", Data: map[string]any{"cost_usd": 0.1432}}, "$0.14 spent on “Add the login form”"},
		{"spent tiny", bus.Event{Type: bus.EventRunUsage, Ticket: "T-1", Data: map[string]any{"cost_usd": 0.0004}}, "Under $0.01 spent on “Add the login form”"},
		{"attached", bus.Event{Type: eventGoalReference, Message: "Read SPEC.md, BRAND_KIT.md"}, "Read SPEC.md, BRAND_KIT.md"},
		{"retry", bus.Event{Type: bus.EventTicketFailed, Ticket: "T-1", Data: map[string]any{"attempt": 1}}, "Hit a snag on “Add the login form”, trying again"},
		{"help", bus.Event{Type: bus.EventTicketFailed, Ticket: "T-1", Data: map[string]any{"attempt": 3}}, "“Add the login form” needs your help"},
	}
	for _, c := range cases {
		got, ok := describeEvent(c.ev, titles)
		if !ok || got.Text != c.want {
			t.Errorf("%s: %q (ok=%v), want %q", c.name, got.Text, ok, c.want)
		}
	}
}

// What a person reads must never include the raw failure text, which can hold
// file paths and stack traces.
func TestAFailureShowsNoTechnicalDetail(t *testing.T) {
	ev := bus.Event{Type: bus.EventTicketFailed, Ticket: "T-1", Message: "panic: nil pointer at /home/u/x.go:42\ngoroutine 1 [running]", Data: map[string]any{"attempt": 1}}

	got, _ := describeEvent(ev, func(string) string { return "Add login" })

	for _, bad := range []string{"panic", "goroutine", ".go", "/home"} {
		if strings.Contains(got.Text, bad) {
			t.Errorf("the line %q shows %q", got.Text, bad)
		}
	}
}

// The raw text is not thrown away: it sits behind the line, for the person who
// wants to expand it.
func TestTheRawFailureTextIsKeptAsDetailOnly(t *testing.T) {
	ev := bus.Event{Type: bus.EventTicketFailed, Ticket: "T-1", Message: "exit status 1: ./login.go:42: undefined: Check", Data: map[string]any{"attempt": 1}}

	got, _ := describeEvent(ev, func(string) string { return "Add login" })

	if got.Detail != ev.Message {
		t.Errorf("detail = %q, want the raw message", got.Detail)
	}
	if strings.Contains(got.Text, "undefined") {
		t.Errorf("the sentence shows the raw text: %q", got.Text)
	}
}

func TestEventsNobodyNeedsToReadAreLeftOut(t *testing.T) {
	for _, typ := range []string{bus.EventRunUsage, bus.EventAsk, bus.EventAnswer, bus.EventNote, "something.else"} {
		if _, ok := describeEvent(bus.Event{Type: typ}, func(string) string { return "" }); ok {
			t.Errorf("%s was shown in the feed", typ)
		}
	}
}

func TestAMergedLineOffersItsCommit(t *testing.T) {
	got, _ := describeEvent(bus.Event{Type: bus.EventTicketMerged, Message: "x", Data: map[string]any{"sha": "0123456789abcdef"}}, func(string) string { return "" })

	if got.Commit != "0123456" || got.Kind != kindDone {
		t.Errorf("line = %+v, want the short commit and the done kind", got)
	}
}

func TestProvidersAreNamedAfterTheServiceNotTheirIDs(t *testing.T) {
	accounts := []pool.Account{
		{ID: "agentrun_1", ProviderType: pool.ProviderAgentRun, BaseURL: "https://api.agentrun.ai/v2", DailyBudgetUSD: 6, SpentTodayUSD: 1, RemainingTodayUSD: 5, State: pool.StateReady},
		{ID: "agentrun_2", ProviderType: pool.ProviderAgentRun, BaseURL: "https://api.agentrun.ai/v2", DailyBudgetUSD: 6, SpentTodayUSD: 2, RemainingTodayUSD: 4, InFlight: 1, State: pool.StateBusy},
		{ID: "openai_1", ProviderType: pool.ProviderOpenAICompatible, BaseURL: "https://api.openai.com/v1", DailyBudgetUSD: 10, RemainingTodayUSD: 0, State: pool.StateReady},
		{ID: "gateway_1", ProviderType: pool.ProviderOpenAICompatible, BaseURL: "http://localhost:11434/v1", DailyBudgetUSD: 5, RemainingTodayUSD: 5},
	}
	seats := []pool.Seat{{ID: "codex-1", Provider: pool.ProviderCodex, State: pool.StateCooldown}}

	views := providerViews(accounts, seats)

	got := map[string]string{}
	for _, v := range views {
		got[v.Name] = v.Detail + "/" + v.State
	}
	want := map[string]string{
		"AgentRun Cloud": "2 keys/busy", "OpenAI": "1 key/out of budget",
		"Local model": "1 key/ready", "ChatGPT subscription": "1 seat/resting",
	}
	for name, detail := range want {
		if got[name] != detail {
			t.Errorf("%s = %q, want %q (all: %v)", name, got[name], detail, got)
		}
	}
	if agent := views[0]; agent.Name != "AgentRun Cloud" || agent.SpentTodayUSD != 3 || agent.DailyCapUSD != 12 || agent.Active != 1 {
		t.Errorf("AgentRun = %+v, want $3 of $12 with 1 active", agent)
	}
}

func TestGoalsAreRememberedNewestFirstWithTheirLatestState(t *testing.T) {
	log := newGoalLog(t.TempDir())
	now := time.Now()
	older := goalRecord{ID: "g1", Title: "first", Created: now.Add(-time.Minute), State: goalPlanning}
	newer := goalRecord{ID: "g2", Title: "second", Created: now, State: goalPlanning}
	for _, rec := range []goalRecord{older, newer} {
		if err := log.append(rec); err != nil {
			t.Fatal(err)
		}
	}
	older.State, older.Tasks = goalPlanned, 4
	if err := log.append(older); err != nil {
		t.Fatal(err)
	}

	goals, err := log.list()

	if err != nil || len(goals) != 2 || goals[0].ID != "g2" || goals[1].State != goalPlanned || goals[1].Tasks != 4 {
		t.Errorf("goals = %+v, err = %v, want newest first with g1 planned (4 tasks)", goals, err)
	}
}

func TestPlanningFailuresAreExplainedInOneSentence(t *testing.T) {
	cases := map[string]string{
		"no orchestrator account is free right now; carry on": "busy or resting",
		"the orchestrator account is resting; carry on":       "resting after a rate limit",
		"something with /tmp/x.go:12 inside":                  "atrui connect",
	}
	for raw, want := range cases {
		if got := plainPlanError(errors.New(raw)); !strings.Contains(got, want) || strings.Contains(got, "/tmp") {
			t.Errorf("%q became %q, want it to mention %q and hide the raw text", raw, got, want)
		}
	}
	if got := plainPlanError(context.DeadlineExceeded); !strings.Contains(got, "too long") {
		t.Errorf("a timeout became %q", got)
	}
}
