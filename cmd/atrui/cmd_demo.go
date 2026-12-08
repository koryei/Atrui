package main

// `atrui demo` serves the real dashboard app with one fixed picture of a bad
// day, for design work and repeatable screenshots. Every number is invented but
// internally consistent (the providers add up to the budget, the tasks add up
// to the goals), so what a screenshot shows could be a real day. Nothing here
// reads or writes a project, spends money or starts work.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/koryei/atrui/internal/web"
)

const (
	// demoCommit is the one change the feed, the task list and the diff
	// inspector all point at, so every path to a diff opens the same files.
	demoCommit = "9f2c1a7d4b8e0f3a6c5d2e1b0a9f8e7d6c5b4a39"
	// demoNewGoalID is the goal a build request in the prompt bar says it started.
	demoNewGoalID = "g-8f31"
	// demoDoneGoalID is the finished goal, the one that offers Ship, Rollback
	// and the replay player.
	demoDoneGoalID = "g-9a02"
	// demoFeedEvery is how often the fixed picture is pushed again. It never
	// changes, but the streams must keep sending so a reconnect and the
	// elapsed-time refresh behave exactly as they do against the daemon.
	demoFeedEvery = 5 * time.Second
)

// runDemo is `atrui demo`: serve the dashboard with sample data until Ctrl-C.
func runDemo(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("demo", flag.ContinueOnError)
	flags.SetOutput(stderr)
	addr := flags.String("addr", web.DefaultAddr, "address the demo dashboard listens on")
	login := flags.Bool("login", false, "start at the sign-in screen (the code is printed)")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := serveDemoWith(ctx, *addr, stdout, *login)
	if err != nil {
		return err
	}
	<-ctx.Done()

	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// serveDemo starts the demo dashboard and returns it at once, so a test can
// stop it by cancelling ctx instead of sending a signal and waiting.
func serveDemo(ctx context.Context, addr string, stdout io.Writer) (web.Server, error) {
	return serveDemoWith(ctx, addr, stdout, false)
}

// serveDemoWith is serveDemo with the choice of starting at the sign-in
// screen, so the login view can be looked at without a real dashboard.
func serveDemoWith(ctx context.Context, addr string, stdout io.Writer, login bool) (web.Server, error) {
	demo := newDemoSite()
	opts := web.Options{
		Actions:    demo,
		Controller: demo,
		Safety:     demo,
		Replay:     demo,
		Swarm:      demo,
		Stream:     demo,
		OwnerName:  "Aarav",
	}
	if login {
		// A fixed folder in the temp area keeps the code the same between runs.
		passcode, err := web.NewPasscode(filepath.Join(os.TempDir(), "atrui-demo"))
		if err != nil {
			return nil, err
		}
		opts.Passcode = passcode
		fmt.Fprintf(stdout, "Passcode: %s (atrui demo --login)\n", passcode.Code())
	}
	srv, err := web.StartServerWith(ctx, addr, demo, opts)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(stdout, "Demo dashboard: %s\n", dashboardURL(srv.Addr()))
	fmt.Fprintln(stdout, "Sample data: nothing is built, spent or saved. Press Ctrl-C to stop.")
	return srv, nil
}

// demoSite is the whole demo: one fixed picture, the canned answers, and the
// repeating signal the live streams listen to. It is the StatusProvider, the
// Actions, the Controller and both feeds at once.
type demoSite struct {
	status web.Status
	swarm  web.SwarmView
}

// The demo must fit the same boundaries the daemon does; this fails to compile
// if one of them drifts.
var (
	_ web.StatusProvider = (*demoSite)(nil)
	_ web.Actions        = (*demoSite)(nil)
	_ web.Controller     = (*demoSite)(nil)
	_ web.Safety         = (*demoSite)(nil)
	_ web.ReplayFeed     = (*demoSite)(nil)
	_ web.SwarmFeed      = (*demoSite)(nil)
	_ web.StatusFeed     = (*demoSite)(nil)
)

func newDemoSite() *demoSite {
	now := time.Now()
	swarm := demoSwarm(now)
	return &demoSite{status: demoStatus(now, swarm), swarm: swarm}
}

// Status answers with the same picture every time, stamped now: the page then
// says "just now" for a demo that has been open all afternoon.
func (d *demoSite) Status(context.Context) (web.Status, error) {
	status := d.status
	status.GeneratedAt = time.Now()
	return status, nil
}

// Swarm is the live theater part of the same picture.
func (d *demoSite) Swarm() web.SwarmView { return d.swarm }

// Watch serves both the StatusFeed and the SwarmFeed with one timer.
func (d *demoSite) Watch() (<-chan struct{}, func()) { return watchEvery(demoFeedEvery) }

// watchEvery signals on a timer until stopped. The sample data never changes,
// so the signal is only there to keep the streams doing something: without it
// the swarm stream would send one frame and then sit on a heartbeat forever.
func watchEvery(every time.Duration) (<-chan struct{}, func()) {
	changes := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				select {
				case changes <- struct{}{}:
				default: // one signal already waiting is enough
				}
			case <-done:
				close(changes)
				return
			}
		}
	}()
	var once sync.Once
	return changes, func() { once.Do(func() { close(done) }) }
}

// ---- what the prompt bar does ---------------------------------------------

// Say answers a question and "starts" a goal for anything else, in the words
// the real orchestrator uses. The goal is not added to the picture: the demo is
// one fixed day, and a rail that changed would make two screenshots differ.
func (d *demoSite) Say(_ context.Context, project, text, by string) (web.SayResult, error) {
	if looksLikeAQuestion(text) {
		return web.SayResult{Answer: demoReply(text), Handled: true}, nil
	}
	return web.SayResult{
		Answer: "Planning “" + goalTitle(text) + "”. Watch it in the goal list.",
		GoalID: demoNewGoalID,
	}, nil
}

// Talk answers in the demo and never "starts" anything: a request for code
// gets the same note the real orchestrator gives.
func (d *demoSite) Talk(_ context.Context, project, text, by string) (web.SayResult, error) {
	if looksLikeAQuestion(text) {
		return web.SayResult{Answer: demoReply(text), Handled: true}, nil
	}
	return web.SayResult{Answer: talkNotBuild, Handled: true}, nil
}

// Build "starts" the line as a goal, in the real orchestrator's words.
func (d *demoSite) Build(_ context.Context, project, text, by string) (web.SayResult, error) {
	return web.SayResult{
		Answer: "Planning “" + goalTitle(text) + "”. Watch it in the goal list.",
		GoalID: demoNewGoalID,
	}, nil
}

// looksLikeAQuestion reads the line the way a person would: a question mark,
// or a first word that only starts a question. Anything else is a request to
// build, which is what the prompt bar is mostly for.
func looksLikeAQuestion(text string) bool {
	trimmed := strings.TrimSpace(text)
	if strings.HasSuffix(trimmed, "?") {
		return true
	}
	first, _, _ := strings.Cut(strings.ToLower(trimmed), " ")
	switch first {
	case "what", "why", "how", "when", "where", "who", "which",
		"is", "are", "was", "were", "does", "do", "did",
		"can", "could", "should", "would", "will":
		return true
	}
	return false
}

// demoReply is the canned answer to a question, picked by the words in it so
// the same demo answers about money and about problems differently.
func demoReply(text string) string {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "cost"), strings.Contains(lower, "money"),
		strings.Contains(lower, "spend"), strings.Contains(lower, "budget"):
		return "Today has cost $11.10 of $14.00, and $1.50 more is held for two runs that have not settled yet. Remy accounts for $7.60 of it and Atrui for $3.50. Between them the provider keys have $1.40 left, so a heavy wave may wait until midnight UTC."
	case strings.Contains(lower, "stuck"), strings.Contains(lower, "wait"),
		strings.Contains(lower, "wrong"), strings.Contains(lower, "fail"):
		return "One goal is waiting for you: Add Stripe webhooks to billing. A duplicate delivery pays an invoice twice, and the fix needs the invoice table, which the task was not allowed to touch. You can retry it with a wider scope, skip it, or cancel the goal. The settings goal's last wave failed its audit, but it is already planning wave 3 on its own."
	default:
		return "Two agents are at work. In Atrui, T-041 is testing the upload retry: the third try is not reached yet. In Remy, T-032 is re-running the slow settings test after the last wave failed its audit. Spend is $11.10 of $14.00 today, with $1.50 held. The Stripe webhook goal is the one waiting for you."
	}
}

// Answer carries out one of the three choices on a goal that is waiting.
func (d *demoSite) Answer(_ context.Context, goalID, choice, by string) (string, error) {
	switch choice {
	case "retry":
		return "Put " + goalID + " back in the queue with a wider file scope; the stuck tasks will try again.", nil
	case "skip":
		return "Skipped the stuck task of " + goalID + ". The rest of the goal carries on.", nil
	case "cancel":
		return "Cancelled " + goalID + ". Work it already committed stays.", nil
	}
	return "", fmt.Errorf("%q is not a choice; use retry, skip or cancel", choice)
}

// Steer pauses, resumes, retries, skips or cancels a goal's work.
func (d *demoSite) Steer(_ context.Context, project, action, task, by string) (string, error) {
	what := "the goal"
	if task != "" {
		what = task
	}
	switch action {
	case "pause":
		return "Paused " + what + ". Nothing new will start until you resume.", nil
	case "resume":
		return "Resumed " + what + ".", nil
	case "retry":
		return "Queued " + what + " again.", nil
	case "skip":
		return "Skipped " + what + ". The rest of the goal carries on.", nil
	case "cancel":
		return "Cancelled " + what + ". Work already committed stays.", nil
	}
	return "", fmt.Errorf("%q is not an action; use pause, resume, retry, skip or cancel", action)
}

// Recover carries out the choice offered when a goal could not start because
// the project's own tests already fail.
func (d *demoSite) Recover(_ context.Context, goalID, choice, by string) (string, error) {
	switch choice {
	case "fix":
		return "Started a repair goal that fixes the failing tests first. " + goalID + " waits behind it.", nil
	case "build":
		return "Using the build check instead. " + goalID + " is planning again.", nil
	}
	return "", fmt.Errorf("%q is not a choice; use fix or build", choice)
}

// SetBudget changes a project's daily limit.
func (d *demoSite) SetBudget(_ context.Context, project string, usd float64, by string) (string, error) {
	return fmt.Sprintf("The daily budget for %s is now $%.2f.", project, usd), nil
}

// ---- the sample picture ---------------------------------------------------

// The sample commit is the only change the demo knows; asking for any other
// one is answered like the daemon answers a commit it cannot find.
const demoNoSuchCommit = "there is no change %s in the demo"

// SubmitGoal accepts a goal, as the daemon does, and does nothing with it.
func (d *demoSite) SubmitGoal(context.Context, string, string) error { return nil }

// Diff shows the sample commit. The short id the feed carries is accepted too,
// because a prefix is all a person clicks.
func (d *demoSite) Diff(_ context.Context, sha string) (string, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if len(sha) < 7 || !strings.HasPrefix(demoCommit, sha) {
		return "", fmt.Errorf(demoNoSuchCommit, sha)
	}
	return demoDiff, nil
}

// goal finds one sample goal by id.
func (d *demoSite) goal(goalID string) (web.ThreadView, bool) {
	for _, thread := range d.status.Threads {
		if thread.ID == goalID {
			return thread, true
		}
	}
	return web.ThreadView{}, false
}

// ShipGoal and RollbackGoal are the two one-tap controls on a finished goal.
// The demo changes nothing, so each says what a real dashboard would have done.
func (d *demoSite) ShipGoal(_ context.Context, goalID, by string) (string, error) {
	if _, ok := d.goal(goalID); !ok {
		return "", web.ErrNotFound
	}
	return "Nothing was sent in the demo: on a real dashboard this opens a pull request with " + goalID + "'s commits to main.", nil
}

func (d *demoSite) RollbackGoal(_ context.Context, goalID, by string) (string, error) {
	if _, ok := d.goal(goalID); !ok {
		return "", web.ErrNotFound
	}
	return "Nothing was undone in the demo: on a real dashboard this undoes every commit of " + goalID + " in one new commit.", nil
}

// Replay is the saved build of a goal, for the replay player. The frames are
// fixed and short, but they are one of every kind the player draws, so the
// player can be looked at without a real build behind it.
func (d *demoSite) Replay(_ context.Context, goalID string) (web.ReplayView, error) {
	thread, ok := d.goal(goalID)
	if !ok {
		return web.ReplayView{}, web.ErrNotFound
	}
	frames := []web.ReplayFrame{
		{AtMS: 0, Kind: "plan", Project: thread.Project, Text: "Planned 4 tasks for " + thread.Title},
		{AtMS: 600, Kind: "spawn", Project: thread.Project, Ticket: "T-050", Agent: "worker-1", Role: "builder", Model: "particle-1"},
		{AtMS: 2400, Kind: "file", Ticket: "T-050", Path: "internal/web/static/tokens.css", Added: 18, Removed: 2},
		{AtMS: 4800, Kind: "test_start", Ticket: "T-050", Text: "go test ./internal/web"},
		{AtMS: 8600, Kind: "test", Ticket: "T-050", OK: true, Tail: "ok  github.com/koryei/atrui/internal/web"},
		{AtMS: 9400, Kind: "merged", Ticket: "T-050", Text: "T-050 merged to stage"},
		{AtMS: 10000, Kind: "completed", Project: thread.Project, Text: "Every task merged; the final check passed"},
	}
	return web.ReplayView{
		Goal:       web.ReplayGoal{ID: thread.ID, Title: thread.Title, Project: thread.Project, State: thread.State},
		Tasks:      thread.Tasks,
		DurationMS: 10000,
		Frames:     frames,
	}, nil
}

// demoStatus builds the fixed web.Status. It is one bad day: two providers near
// their cap, one goal waiting for a person, one wave that failed its audit, one
// task stuck on a database lock, and one goal finished so the ship, rollback
// and replay controls can be seen too.
func demoStatus(now time.Time, swarm web.SwarmView) web.Status {
	accounts, budget := demoAccounts()
	return web.Status{
		GeneratedAt: now,
		Accounts:    accounts,
		Budget:      budget,
		Routing: []web.RoutingView{
			{
				Tier: "tier1_particle", Rule: "Normal tasks on their first try",
				Steps: []web.RoutingStep{
					{AccountID: "agentrun_1", Model: "particle-1", Priority: 1, State: "busy", InFlight: 1},
					{AccountID: "agentrun_2", Model: "particle-1", Priority: 2, State: "busy"},
					{AccountID: "mistral_1", Model: "mistral-large-latest", Priority: 3, State: "ready"},
				},
			},
			{
				Tier: "tier2_openai", Rule: "Complex tasks, orchestrator work and second tries",
				Steps: []web.RoutingStep{
					{AccountID: "agentrun_1", Model: "gpt-6.2-sol", Priority: 1, State: "busy", InFlight: 1},
					{AccountID: "agentrun_2", Model: "gpt-6.2-sol", Priority: 2, State: "busy"},
				},
			},
			{
				Tier: "tier3_astra", Rule: "Moonshot projects and third tries",
				Steps: []web.RoutingStep{
					{AccountID: "agentrun_2", Model: "gpt-6.2-astra", Priority: 1, State: "busy"},
				},
			},
		},
		ActiveRoutes: []web.ActiveRouteView{
			{TicketID: "T-041", AccountID: "agentrun_1", Tier: "tier2_openai", Model: "gpt-6.2-sol", Since: now.Add(-4 * time.Minute)},
		},
		Projects: []web.ProjectView{
			{
				Name: "Remy", Path: "/Users/aarav/Code/remy",
				Purpose: "A personal finance app that turns receipts into a clean monthly picture.",
				Stack:   "TypeScript, pnpm, Vite", Mode: "standard",
				Todo: 1, InProgress: 1, Done: 3, Blocked: 1,
				SpentTodayUSD: 7.60, DailyBudgetUSD: 8,
			},
			{
				Name: "Atrui", Path: "/Users/aarav/Code/atrui",
				Purpose: "An autonomous engineering factory that plans, builds, tests and commits work.",
				Stack:   "Go, SQLite, plain JS", Mode: "moonshot",
				Todo: 1, InProgress: 1, Done: 1,
				SpentTodayUSD: 3.50, DailyBudgetUSD: 6,
			},
		},
		Threads:   demoThreads(now),
		Activity:  demoActivity(now),
		Providers: demoProviders(),
		Swarm:     swarm,
		KPIs:      demoKPIs(),
		IPC:       &web.IPCView{Samples: 10, P50Micros: 24, P95Micros: 74, WithinBudget: true},
		// A goal that could not start because the project's own tests already
		// fail, so the two ways out can be seen and tried.
		Recovery: &web.RecoveryView{
			Goal: "g-6b12", Project: "Remy",
			Message:  "A goal could not start: the project's own tests fail before any work begins (2 tests in the settings suite).",
			Detail:   "FAIL src/settings/settings.test.ts\n  ● settings > saves the theme\n    expected 'dark' to be 'light'\n\nTest Suites: 1 failed, 12 passed\nTests:       2 failed, 240 passed",
			BuildCmd: "pnpm build",
		},
		Commits: []web.CommitView{
			{SHA: demoCommit, Subject: "feat(upload): retry a failed upload", TicketID: "T-040", At: now.Add(-6 * time.Minute)},
			{SHA: "e2a9d5f36b1c4a80d9e7f2b5c6a1d0e8f4b3c2a1", Subject: "perf(settings): debounce the search box", TicketID: "T-031", At: now.Add(-14 * time.Minute)},
		},
		Worktrees: []web.WorktreeView{
			{
				TicketID: "T-041", Path: "/Users/aarav/Code/atrui/.atrui/worktrees/T-041", Branch: "atrui/T-041",
				FileScope: []string{"cmd/atrui/upload.go", "cmd/atrui/upload_test.go"},
				CreatedAt: now.Add(-4 * time.Minute),
			},
		},
	}
}

// demoAccounts is the money: three API accounts nearly used up, so the whole
// day sits close to its cap without being over it.
func demoAccounts() ([]web.AccountView, web.BudgetView) {
	accounts := []web.AccountView{
		{
			ID: "agentrun_1", Tiers: []string{"tier1_particle", "tier2_openai", "tier3_astra"},
			Priority: 1, State: "busy", InFlight: 1, MaxConcurrent: 3,
			DailyBudgetUSD: 6, SpentTodayUSD: 4.30, HeldTodayUSD: 1.00, RemainingTodayUSD: 0.70,
			TotalBudgetUSD: 600, SpentTotalUSD: 58.40, RemainingTotalUSD: 541.60,
			BurnPerDayUSD: 4.80, DaysLeftAtBurn: 112.8,
		},
		{
			ID: "agentrun_2", Tiers: []string{"tier1_particle", "tier2_openai", "tier3_astra"},
			Priority: 2, State: "busy", InFlight: 1, MaxConcurrent: 3,
			DailyBudgetUSD: 6, SpentTodayUSD: 5.30, HeldTodayUSD: 0.50, RemainingTodayUSD: 0.20,
			TotalBudgetUSD: 600, SpentTotalUSD: 54.50, RemainingTotalUSD: 545.50,
			BurnPerDayUSD: 4.80, DaysLeftAtBurn: 113.6,
		},
		{
			ID: "mistral_1", Tiers: []string{"tier1_particle"},
			Priority: 3, State: "ready", MaxConcurrent: 2,
			DailyBudgetUSD: 2, SpentTodayUSD: 1.50, RemainingTodayUSD: 0.50,
			TotalBudgetUSD: 100, SpentTotalUSD: 12.10, RemainingTotalUSD: 87.90,
			BurnPerDayUSD: 1.20, DaysLeftAtBurn: 73.2,
		},
	}
	budget := web.BudgetView{
		DailyBudgetUSD: 14, SpentTodayUSD: 11.10, HeldTodayUSD: 1.50, RemainingTodayUSD: 1.40,
		TotalBudgetUSD: 1300, SpentTotalUSD: 125, RemainingTotalUSD: 1175,
		BurnPerDayUSD: 10.80, DaysLeftAtBurn: 108.8,
	}
	return accounts, budget
}

// demoThreads is the four goals: one waiting for a person, one whose wave
// failed its audit, one being built right now, and one that is finished and
// can be shipped, rolled back or replayed. Between them the tasks are in
// every state a task can be in, and every control a goal can offer is shown.
func demoThreads(now time.Time) []web.ThreadView {
	return []web.ThreadView{
		{
			ID: "g-7c21", Title: "Add Stripe webhooks to billing", Project: "Remy",
			State: "needs you", Created: now.Add(-2 * time.Hour), Author: "Aarav",
			Wave: 2, Progress: "Wave 2 · 1 of 3 tasks merged · Waiting for you",
			NeedsYou: "The invoice test failed twice in a row with the same database lock. The fix is in the invoice table, which this task was not allowed to touch, so I stopped instead of working around it. Only you can decide whether the handler should change that table or quietly ignore a duplicate delivery. When you have decided, choose retry to try again with a wider scope, or skip to keep the one delivery that already worked.",
			Checks: []string{
				"A real Stripe test webhook reaches the billing endpoint on the deployed server",
				"A duplicate delivery leaves the invoice paid exactly once",
			},
			Tasks: []web.TaskView{
				{ID: "T-021", Title: "Add the webhook route and signature check", State: "done", Commit: "4d81b02"},
				{
					ID: "T-022", Title: "Record each delivery once", State: "stuck",
					Note: "Two deliveries at the same moment both tried to mark the same invoice paid; the second one hit a lock on the invoices table.",
				},
				{ID: "T-023", Title: "Test a duplicate delivery", State: "waiting"},
			},
		},
		{
			ID: "g-3b90", Title: "Make the settings page faster", Project: "Remy",
			State: "working", Created: now.Add(-5 * time.Hour), Author: "Sam",
			Wave: 3, Progress: "Wave 3 · 5 of 7 tasks merged · Last wave failed its audit: the settings test still takes 4.2 s",
			Tasks: []web.TaskView{
				{ID: "T-030", Title: "Cache the provider list", State: "done", Commit: "b7e0c14"},
				{ID: "T-031", Title: "Debounce the search box", State: "done", Commit: "e2a9d5f"},
				{ID: "T-032", Title: "Re-run the slow settings test", State: "working"},
			},
		},
		{
			ID: "g-5e44", Title: "Add a retry to the uploader", Project: "Atrui",
			State: "working", Created: now.Add(-40 * time.Minute),
			Wave: 2, Progress: "Wave 2 · 1 of 3 tasks merged · Building",
			Tasks: []web.TaskView{
				{ID: "T-040", Title: "Add retry with backoff", State: "done", Commit: demoCommit[:7]},
				{ID: "T-041", Title: "Test the third try", State: "working"},
				{ID: "T-042", Title: "Document the retry limit", State: "waiting"},
			},
		},
		{
			ID: demoDoneGoalID, Title: "Dark mode for the docs site", Project: "Atrui",
			State: "done", Created: now.Add(-26 * time.Hour), Author: "Aarav",
			Wave: 1, Progress: "Wave 1 · 4 of 4 tasks merged · Final check passed",
			CanShip: true, CanRollback: true, Frames: 7,
			ShipURL:    "https://github.com/koryei/atrui/pull/79",
			PreviewURL: "https://atrui.tech",
			Tasks: []web.TaskView{
				{ID: "T-050", Title: "Add the dark tokens", State: "done", Commit: "c1a2b3d"},
				{ID: "T-051", Title: "Switch the docs pages", State: "done", Commit: "f9e8d7c"},
				{ID: "T-052", Title: "Remember the choice", State: "done", Commit: "a4b5c6d"},
				{ID: "T-053", Title: "Test both themes", State: "done", Commit: "e7f8a9b"},
			},
		},
	}
}

// demoActivity is the feed, newest first, with every kind of line in it: plans,
// work, commits, problems and plain information, some with a cost and one with
// the sample commit attached.
func demoActivity(now time.Time) []web.ActivityView {
	return []web.ActivityView{
		{At: now.Add(-40 * time.Second), Kind: "work", Text: "Worker T-041 is editing cmd/atrui/upload.go", CostUSD: 0.06, Thread: "g-5e44"},
		{
			At: now.Add(-2 * time.Minute), Kind: "problem", Text: "T-022 hit the same database lock twice",
			Detail: "ERROR: deadlock detected while updating invoices (SQLSTATE 40P01)", Thread: "g-7c21",
		},
		{At: now.Add(-3 * time.Minute), Kind: "info", Text: "Waiting for you: Add Stripe webhooks to billing", Thread: "g-7c21"},
		{At: now.Add(-4 * time.Minute), Kind: "problem", Text: "A goal could not start: the settings tests fail before any work begins", Thread: "g-6b12"},
		{At: now.Add(-6 * time.Minute), Kind: "done", Text: "T-040 merged: Add retry with backoff", CostUSD: 0.08, Commit: demoCommit[:7], Thread: "g-5e44"},
		{At: now.Add(-8 * time.Minute), Kind: "plan", Text: "Planned Wave 3 for Make the settings page faster: 2 tasks", Thread: "g-3b90"},
		{At: now.Add(-9 * time.Minute), Kind: "work", Text: "T-032 started on Sol (tier 2)", Thread: "g-3b90"},
		{At: now.Add(-11 * time.Minute), Kind: "problem", Text: "Wave 2 audit failed for Make the settings page faster: 2 warnings left", Thread: "g-3b90"},
		{At: now.Add(-14 * time.Minute), Kind: "done", Text: "T-031 merged: Debounce the search box", CostUSD: 0.05, Commit: "e2a9d5f", Thread: "g-3b90"},
		{At: now.Add(-18 * time.Minute), Kind: "info", Text: "Budget: $1.40 left of $14.00 today, $1.50 of it held"},
		{At: now.Add(-21 * time.Minute), Kind: "plan", Text: "Planned Add a retry to the uploader: 3 tasks", Thread: "g-5e44"},
		{At: now.Add(-24 * time.Minute), Kind: "info", Text: "AgentRun settled a held run at $0.07", CostUSD: 0.07, CostOnly: true},
	}
}

// demoProviders is what is connected and what it has cost: money paid and
// money only set aside are kept apart, as on the real page.
func demoProviders() []web.ProviderView {
	return []web.ProviderView{
		{Name: "AgentRun", Detail: "2 keys · 3 models", State: "busy", Active: 2, SpentTodayUSD: 9.60, HeldTodayUSD: 1.50, DailyCapUSD: 12},
		{Name: "Mistral", Detail: "1 key", State: "ready", SpentTodayUSD: 1.50, DailyCapUSD: 2},
	}
}

// demoKPIs is the Wrapped scorecard for the last day.
func demoKPIs() *web.KPIView {
	return &web.KPIView{
		Commits: 23, CommitsPerHour: 2.9, FirstPassPct: 68, CacheHitPct: 94.2, HasCacheData: true,
		CostPerCommitUSD: 0.38, LinesAdded: 1840, LinesRemoved: 612,
		SpendByProject: map[string]float64{"Remy": 7.60, "Atrui": 3.50},
		MergedUSD:      8.70, WastedUSD: 2.40, HeldUSD: 1.50, WastePct: 21.6,
		StageSeconds: map[string]float64{"workspace": 4.2, "agent": 96.5, "gate": 71.3},
		Hours:        demoHours(time.Now()),
	}
}

// demoHours is a sample day hour by hour: quiet overnight, busy through the
// working day. Its merges add up to the scorecard's 23 commits, its failures
// to the wasted tries, and its money to the $11.10 spent.
func demoHours(now time.Time) []web.HourView {
	commits := []int{0, 0, 0, 0, 0, 0, 0, 1, 1, 0, 3, 1, 2, 1, 0, 2, 4, 1, 2, 1, 3, 1, 0, 0}
	failed := []int{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 0, 1, 0, 2, 1, 0, 1, 0, 1, 0, 0, 1, 1, 0}
	spent := []float64{0, 0, 0, 0, 0, 0, 0.05, 0.42, 0.61, 0.38, 0.74, 0.56, 1.02, 0.91, 0.47, 0.66, 1.32, 0.58, 0.87, 0.52, 0.79, 0.64, 0.41, 0.15}
	last := now.Truncate(time.Hour)
	hours := make([]web.HourView, len(commits))
	for i := range hours {
		hours[i] = web.HourView{Start: last.Add(-time.Duration(len(commits)-1-i) * time.Hour), Commits: commits[i], Failed: failed[i], SpentUSD: spent[i]}
	}
	return hours
}

// demoSwarm is the theater: three agents with their live edits, the messages
// between them, and the orchestrator at the centre.
func demoSwarm(now time.Time) web.SwarmView {
	return web.SwarmView{
		Agents: []web.SwarmAgentView{
			{
				ID: "Atrui/T-041", Project: "Atrui", Ticket: "T-041",
				Name: "Worker T-041", Title: "Test the third try", Role: "worker", Model: "Sol",
				State: "testing", Step: "Running go test ./cmd/atrui",
				Started: now.Add(-4 * time.Minute), CostUSD: 0.07, Added: 42, Removed: 8,
				Files: []string{"cmd/atrui/upload.go", "cmd/atrui/upload_test.go"},
				Stream: []web.SwarmStreamView{
					{At: now.Add(-3 * time.Minute), Kind: "file", Text: "cmd/atrui/upload.go", Path: "cmd/atrui/upload.go", Added: 32, Removed: 6},
					{
						At: now.Add(-2 * time.Minute), Kind: "check", Text: "go test ./cmd/atrui", Done: true,
						Tail: "--- FAIL: TestUploadRetriesTheThirdTry (0.02s)\n    upload_test.go:48: got 2 tries, want 3",
					},
					{At: now.Add(-1 * time.Minute), Kind: "step", Text: "Reading the failing test before changing the backoff"},
				},
			},
			{
				ID: "Remy/T-032", Project: "Remy", Ticket: "T-032",
				Name: "Worker T-032", Title: "Re-run the slow settings test", Role: "worker", Model: "Particle-1",
				State: "working", Step: "Editing src/settings/cache.ts",
				Started: now.Add(-9 * time.Minute), CostUSD: 0.03, Added: 12, Removed: 3,
				Files: []string{"src/settings/cache.ts", "src/settings/cache.test.ts"},
				Stream: []web.SwarmStreamView{
					{At: now.Add(-6 * time.Minute), Kind: "file", Text: "src/settings/cache.ts", Path: "src/settings/cache.ts", Added: 12, Removed: 3},
					{At: now.Add(-5 * time.Minute), Kind: "check", Text: "pnpm test -- settings"},
				},
			},
			{
				ID: "Remy/T-022", Project: "Remy", Ticket: "T-022",
				Name: "QA T-022", Title: "Record each delivery once", Role: "qa", Model: "Astra",
				State: "stopped", Step: "Stopped: the fix is outside this task's file scope",
				Started: now.Add(-22 * time.Minute), Ended: now.Add(-2 * time.Minute), CostUSD: 0.11,
				Files: []string{"src/billing/webhook.ts"},
				Stream: []web.SwarmStreamView{
					{
						At: now.Add(-4 * time.Minute), Kind: "check", Text: "pnpm test -- billing", Done: true,
						Tail: "FAIL src/billing/webhook.test.ts\n  duplicate delivery pays the invoice twice",
					},
					{At: now.Add(-2 * time.Minute), Kind: "step", Text: "Asked the orchestrator whether the invoice table may be changed"},
				},
			},
		},
		Collab: []web.SwarmCollabView{
			{At: now.Add(-5 * time.Minute), Project: "Atrui", From: "Orchestrator", To: "Worker T-041", Text: "The upload test fails on the third try; read the backoff before you change it."},
			{At: now.Add(-4 * time.Minute), Project: "Remy", From: "Worker T-041", To: "QA T-022", Text: "The lock is on invoices, not on deliveries."},
			{At: now.Add(-3 * time.Minute), Project: "Remy", From: "QA T-022", To: "Orchestrator", Text: "This needs a person: the fix is outside the file scope."},
			{At: now.Add(-1 * time.Minute), Project: "Remy", From: "Orchestrator", To: "Worker T-032", Text: "Wave 3: re-run the settings test before changing the cache."},
		},
		Projects:     []string{"Remy", "Atrui"},
		Orchestrator: web.SwarmOrchestrator{Name: "Orchestrator", Model: "Sol", Busy: true},
	}
}

// demoDiff is the change of the sample commit, in the shape `git show` gives
// it: three files, real hunk counts, one test and one doc line changed.
const demoDiff = `diff --git a/cmd/atrui/upload.go b/cmd/atrui/upload.go
index 3f1c2a9..9f2c1a7 100644
--- a/cmd/atrui/upload.go
+++ b/cmd/atrui/upload.go
@@ -4,6 +4,7 @@ import (
 	"context"
 	"fmt"
 	"net/http"
+	"time"
 )
 
 // uploader sends one file to the file service.
@@ -18,18 +19,31 @@ func (u *uploader) send(ctx context.Context, path string) error {
 		if err == nil {
 			return nil
 		}
+		if !retryable(err) {
+			return err
+		}
 		if attempt == u.tries {
 			return fmt.Errorf("after %d tries: %w", attempt+1, err)
 		}
+		select {
+		case <-ctx.Done():
+			return ctx.Err()
+		case <-time.After(backoff(attempt)):
+		}
 	}
 }
 
+// backoff waits longer after each try, so a busy service is not hammered.
+func backoff(attempt int) time.Duration {
+	return time.Duration(1<<attempt) * 250 * time.Millisecond
+}
+
 func (u *uploader) post(ctx context.Context, path string) error {
 	body, err := readFile(path)
 	if err != nil {
 		return err
 	}
-	req, err := http.NewRequest("POST", u.base+"/files", body)
+	req, err := http.NewRequestWithContext(ctx, "POST", u.base+"/files", body)
 	if err != nil {
 		return err
 	}
diff --git a/cmd/atrui/upload_test.go b/cmd/atrui/upload_test.go
index 8a4d0e2..c71b3f5 100644
--- a/cmd/atrui/upload_test.go
+++ b/cmd/atrui/upload_test.go
@@ -8,3 +8,11 @@ func TestUploadSendsTheFile(t *testing.T) {
 		t.Fatal(err)
 	}
 }
+
+func TestUploadRetriesTheThirdTry(t *testing.T) {
+	server := failingServer(t, 2) // fails twice, then accepts
+	u := &uploader{base: server, tries: 3}
+	if err := u.send(t.Context(), "one.txt"); err != nil {
+		t.Fatal(err)
+	}
+}
diff --git a/docs/ADVANCED.md b/docs/ADVANCED.md
index 21e9c40..5b8a7d1 100644
--- a/docs/ADVANCED.md
+++ b/docs/ADVANCED.md
@@ -2,3 +2,7 @@
 
 The uploader sends each file once. A failure is reported to the task that
 asked for it, and the task is retried on the board.
+
+A refused connection or a server error is retried in the same run, three
+times, waiting a little longer after each try. A file that is missing or a
+permission error is not retried: trying again cannot help.
`
