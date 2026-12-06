package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- helpers ----------------------------------------------------------

// quickAdapter is the real AgentRun adapter with its waiting times made tiny,
// so a test that polls a run does not sit around.
func quickAdapter() *agentRunAdapter {
	a := newAgentRunAdapter()
	a.pollMin, a.pollMax = time.Millisecond, 5*time.Millisecond
	a.filesWait, a.cancelWait = 2*time.Second, 2*time.Second
	a.retry = retryPolicy{retries: 3, base: time.Millisecond, max: 5 * time.Millisecond}
	a.settleWait, a.settleEvery = 60*time.Millisecond, 2*time.Millisecond
	return a
}

// writeTree creates files (name -> content) under dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

// fakePEMHeader is the first line of a private key file, written in two pieces
// so that this test file itself does not look like it holds a key.
const fakePEMHeader = "-----BEGIN " + "PRIVATE KEY-----"

// ticketFolder is a small project: two files the ticket may change, a couple of
// files for reading, and two files that must never leave the machine.
func ticketFolder(t *testing.T) string {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"greeting.txt":    "old greeting\n",
		"docs/readme.txt": "old docs\n",
		"README.md":       "# project\n",
		"go.mod":          "module example\n",
		".env":            "SECRET=1\n",
		"server.pem":      fakePEMHeader + "\nabc\n",
	})
	return dir
}

func agentRunRequest(f *fakeAgentRun, meter RunMeter, dir string) Request {
	return Request{
		TicketID: "T-1", Title: "greet", Prompt: "Change the greeting.", Agent: AgentAgentRun,
		WorkDir: dir, Endpoint: f.endpoint(), APIKey: testKey, Model: "particle/particle-1",
		FileScope: []string{"greeting.txt", "docs/"}, Check: "test -f greeting.txt",
		RunMeter: meter, Limits: Limits{MaxCostUSD: 2},
	}
}

func runAgentRun(t *testing.T, a *agentRunAdapter, req Request) (Result, error) {
	t.Helper()
	return NewWith(a).ExecuteTicket(context.Background(), req)
}

// mustRun runs a ticket that is expected to reach a result without a Go error.
func mustRun(t *testing.T, a *agentRunAdapter, req Request) Result {
	t.Helper()
	res, err := runAgentRun(t, a, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	noKey(t, res, err)
	return res
}

// noKey fails when the secret key shows up in anything handed back.
func noKey(t *testing.T, res Result, err error) {
	t.Helper()
	text := res.Summary + res.Output
	if err != nil {
		text += err.Error()
	}
	if strings.Contains(text, testKey) {
		t.Errorf("the key leaked into a result: %q", text)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

// ---- the normal run ---------------------------------------------------

func TestAgentRunRunsATicketFromUploadToFiles(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onPoll = func(n int) map[string]any {
		if n < 3 {
			return workingRun()
		}
		return completedRun(0.0123)
	}
	f.outFiles = map[string]string{
		"greeting.txt":     "hello\n",
		"docs/new.txt":     "a new page\n",
		"src/outside.go":   "package src\n",   // not in the file scope
		"../escape.txt":    "must not appear", // tries to leave the folder
		"ATRUI_CONTEXT.md": "never copied back",
	}
	meter := newRunMeter(t, 5)
	dir := ticketFolder(t)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, dir))

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	f.snapshot(func() {
		// The cap sent to AgentRun is exactly what the ledger granted.
		if got := f.runBodies[0]["max_cost_usd"]; got != 2.0 {
			t.Errorf("max_cost_usd = %v, want 2", got)
		}
		if !slices.Equal(meter.granted, []float64{2}) {
			t.Errorf("granted = %v, want [2]", meter.granted)
		}
		// Files up: the two in-scope files and the context bundle, never secrets.
		for _, name := range []string{"greeting.txt", "docs/readme.txt", "ATRUI_CONTEXT.md"} {
			if _, ok := f.uploaded[name]; !ok {
				t.Errorf("%s was not uploaded; uploaded = %v", name, keys(f.uploaded))
			}
		}
		for name := range f.uploaded {
			if name == ".env" || name == "server.pem" {
				t.Errorf("%s must never be uploaded", name)
			}
		}
		if ids := f.runBodies[0]["file_ids"].([]any); len(ids) != 3 {
			t.Errorf("file_ids = %v, want 3 ids", ids)
		}
		if !strings.Contains(f.uploaded["ATRUI_CONTEXT.md"], "module example") {
			t.Error("the context bundle should carry go.mod")
		}
		input := f.runBodies[0]["input"].(map[string]any)["content"].(string)
		if !strings.Contains(input, "Change the greeting.") || !strings.Contains(input, "test -f greeting.txt") {
			t.Errorf("the run's input lacks the ticket text or the check: %q", input)
		}

		// The agent: created with the model, and without a shell.
		def := f.agentBodies[0]["definition"].(map[string]any)
		if def["model"] != "particle/particle-1" {
			t.Errorf("agent model = %v", def["model"])
		}
		if tools := def["tools"].([]any); slices.Contains(tools, any("bash")) || len(tools) != 3 {
			t.Errorf("agent tools = %v, want read, write and edit only", tools)
		}

		// Every call to the API carried the key.
		for _, auth := range f.apiAuth {
			if auth != "Bearer "+testKey {
				t.Errorf("a call carried Authorization %q", auth)
			}
		}
		if f.polls < 3 {
			t.Errorf("polled %d times, want at least 3 to see the run complete", f.polls)
		}
	})

	// Files back: only inside the file scope.
	if got := readFile(t, filepath.Join(dir, "greeting.txt")); got != "hello\n" {
		t.Errorf("greeting.txt = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "docs", "new.txt")); got != "a new page\n" {
		t.Errorf("docs/new.txt = %q", got)
	}
	for _, name := range []string{"src/outside.go", "ATRUI_CONTEXT.md", "../escape.txt"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			t.Errorf("%s was written, but it is outside the file scope", name)
		}
	}
	if !strings.Contains(res.Summary, "outside the file scope ignored") {
		t.Errorf("summary should mention the ignored files: %q", res.Summary)
	}

	// The money: the real cost replaced the reserved cap.
	if !slices.Equal(meter.settled, []float64{0.0123}) || meter.cancelled != 0 {
		t.Errorf("settled = %v, cancelled = %d, want [0.0123] and 0", meter.settled, meter.cancelled)
	}
	if res.CostUSD != 0.0123 || res.RemoteRunID != "run_1" || res.Turns != 4 {
		t.Errorf("result = cost %v, run %q, turns %d", res.CostUSD, res.RemoteRunID, res.Turns)
	}
	if want := (Usage{PromptTokens: 1300, CompletionTokens: 200, CachedTokens: 300}); res.Usage != want {
		t.Errorf("usage = %+v, want %+v", res.Usage, want)
	}
	if res.Output != "I changed the files." {
		t.Errorf("output = %q", res.Output)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestAgentRunSendsTheCapTheLedgerGrantedNotTheOneAskedFor(t *testing.T) {
	f := newFakeAgentRun(t)
	meter := newRunMeter(t, 1.5) // less than the 2 the ticket asks for

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	f.snapshot(func() {
		if got := f.runBodies[0]["max_cost_usd"]; got != 1.5 {
			t.Errorf("max_cost_usd = %v, want the granted 1.5", got)
		}
	})
}

// ---- the agent is created once ----------------------------------------

func TestAgentRunCreatesTheAgentOnceForManyRunsAtTheSameTime(t *testing.T) {
	f := newFakeAgentRun(t)
	adapter := quickAdapter()
	meter := newRunMeter(t, 100)

	const runs = 8
	var wg sync.WaitGroup
	results := make([]Result, runs)
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = runAgentRun(t, adapter, agentRunRequest(f, meter, ticketFolder(t)))
		}()
	}
	wg.Wait()

	for i, res := range results {
		if !res.Success {
			t.Errorf("run %d failed: %s", i, res.Summary)
		}
	}
	f.snapshot(func() {
		if f.agentCreates != 1 {
			t.Errorf("the agent was created %d times, want 1", f.agentCreates)
		}
		if len(f.runBodies) != runs {
			t.Errorf("%d runs started, want %d", len(f.runBodies), runs)
		}
	})
}

func TestAgentRunToleratesAnAgentThatAlreadyExists(t *testing.T) {
	f := newFakeAgentRun(t)
	// The agent is already there from an earlier session (the fake knows it
	// under the id it was asked for), so creating it again answers 409.
	known := definitionFor("particle/particle-1", testKey).ID
	f.agents[known], f.agentAskedFor[known] = true, known

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !res.Success {
		t.Fatalf("a 409 agent_exists should be fine: %s", res.Summary)
	}
}

// ---- files and keys ---------------------------------------------------

func TestAgentRunNeverSendsTheKeyToAnotherHost(t *testing.T) {
	f := newFakeAgentRun(t)
	f.useOtherUploadHost()

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	f.snapshot(func() {
		if len(f.storageAuth) == 0 {
			t.Fatal("the files were never sent to the storage host")
		}
		for _, auth := range f.storageAuth {
			if auth != "" {
				t.Errorf("the storage host received Authorization %q", auth)
			}
		}
		if f.uploaded["greeting.txt"] != "old greeting\n" {
			t.Errorf("greeting.txt did not reach the storage host: %v", keys(f.uploaded))
		}
	})
}

func TestAgentRunNeverWritesOutsideTheFolderEvenWithAnOpenScope(t *testing.T) {
	outside := t.TempDir()
	cases := map[string]string{
		"a path with ..":        "../escape.txt",
		"a nested path with ..": "docs/../../escape.txt",
		"an absolute path":      filepath.ToSlash(filepath.Join(outside, "escape.txt")),
	}
	for name, evil := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeAgentRun(t)
			f.outFiles = map[string]string{evil: "must not appear"}
			parent := t.TempDir()
			dir := filepath.Join(parent, "work")
			must(t, os.MkdirAll(dir, 0o755))
			req := agentRunRequest(f, newRunMeter(t, 5), dir)
			req.FileScope = []string{"."} // everything is in scope, so only the path checks protect us

			res := mustRun(t, quickAdapter(), req)

			// Either the file is ignored or the run is failed; what matters is that
			// nothing lands outside the work folder.
			for _, where := range []string{filepath.Join(parent, "escape.txt"), filepath.Join(outside, "escape.txt")} {
				if _, err := os.Stat(where); err == nil {
					t.Errorf("a file was written to %s (result: %+v)", where, res)
				}
			}
		})
	}
}

// ---- refusals from AgentRun ------------------------------------------

func TestAgentRunRateLimitIsReportedAtOnceAndTheMoneyGoesBack(t *testing.T) {
	cases := map[string]func(*fakeAgentRun){
		"creating the agent": func(f *fakeAgentRun) {
			f.onCreateAgent = func(int) (int, any) { return 429, errorBody("rate_limited", "slow down", 250) }
		},
		"starting the run": func(f *fakeAgentRun) {
			f.onStartRun = func(int) (int, any) { return 429, errorBody("rate_limited", "slow down", 250) }
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeAgentRun(t)
			arrange(f)
			meter := newRunMeter(t, 5)

			started := time.Now()
			res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

			if time.Since(started) > 500*time.Millisecond {
				t.Errorf("the 429 took %v to report; it must not wait", time.Since(started))
			}
			if res.Success || !res.RateLimited || res.RetryAfter != 250*time.Millisecond {
				t.Errorf("result = %+v, want a rate limit with RetryAfter 250ms", res)
			}
			if meter.cancelled != 1 || len(meter.settled) != 0 || meter.booked != 0 || meter.room != 5 {
				t.Errorf("cancelled = %d, settled = %v, room = %v: the reservation should be given back untouched",
					meter.cancelled, meter.settled, meter.room)
			}
			if res.CostUSD != 0 {
				t.Errorf("cost = %v, want 0", res.CostUSD)
			}
		})
	}
}

func TestAgentRunOutOfCreditParksTheAccountAndSpendsNothing(t *testing.T) {
	for _, code := range []string{"insufficient_credits", "spend_cap_reached"} {
		t.Run(code, func(t *testing.T) {
			f := newFakeAgentRun(t)
			f.onStartRun = func(int) (int, any) { return 402, errorBody(code, "no money", 0) }
			meter := newRunMeter(t, 5)

			res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

			if res.Success || !res.BudgetExhausted || res.RateLimited {
				t.Errorf("result = %+v, want BudgetExhausted", res)
			}
			if meter.cancelled != 1 || meter.booked != 0 {
				t.Errorf("cancelled = %d, booked = %v, want the reservation cancelled", meter.cancelled, meter.booked)
			}
		})
	}
}

func TestAgentRunStopsBeforeAnyCallWhenTheLedgerHasNoRoom(t *testing.T) {
	f := newFakeAgentRun(t)
	meter := newRunMeter(t, 0.001) // under the least a run is worth starting with

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if !res.BudgetExhausted || res.Success {
		t.Errorf("result = %+v, want BudgetExhausted", res)
	}
	f.snapshot(func() {
		if len(f.hits) != 0 {
			t.Errorf("AgentRun was called anyway: %v", f.hits)
		}
	})
}

func TestAgentRunExplainsAnAgentModelTheServerRejects(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onCreateAgent = func(int) (int, any) {
		return 422, errorBody("invalid_request", "unknown field: definition.model", 0)
	}
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if res.Success || res.RateLimited || res.BudgetExhausted {
		t.Errorf("result = %+v, want a plain failure", res)
	}
	if !strings.Contains(res.Summary, `"particle/particle-1"`) || !strings.Contains(res.Summary, "may not accept a model") {
		t.Errorf("the summary should hint at the model: %q", res.Summary)
	}
	if meter.cancelled != 1 {
		t.Errorf("cancelled = %d, want the reservation given back", meter.cancelled)
	}
}

func TestAgentRunSaysToCheckTheKeyWhenItIsRefused(t *testing.T) {
	f := newFakeAgentRun(t)
	f.onCreateAgent = func(int) (int, any) { return 401, errorBody("unauthorized", "bad key", 0) }

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if res.Success || !strings.Contains(res.Summary, "check the account's key") {
		t.Errorf("summary = %q", res.Summary)
	}
	if !res.KeyRefused {
		t.Error("a refused key must be reported as such, so the account can rest instead of failing the ticket")
	}
}

func TestAgentRunDoesNotFollowRedirects(t *testing.T) {
	elsewhere := newFakeAgentRun(t) // somewhere the key must never arrive
	f := newFakeAgentRun(t)
	f.redirectAgent = elsewhere.endpoint() + "/agents"

	res := mustRun(t, quickAdapter(), agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t)))

	if res.Success {
		t.Error("a redirect must not count as success")
	}
	elsewhere.snapshot(func() {
		if len(elsewhere.hits) != 0 || len(elsewhere.apiAuth) != 0 {
			t.Errorf("the redirect target was called: %v", elsewhere.hits)
		}
	})
}

func TestAgentRunKeepsTheKeyOutOfNetworkErrors(t *testing.T) {
	f := newFakeAgentRun(t)
	req := agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t))
	f.api.Close() // nothing is listening any more

	res, err := runAgentRun(t, quickAdapter(), req)

	noKey(t, res, err)
	if res.Success {
		t.Error("a dead server cannot be a success")
	}
}

// ---- how a run ends ---------------------------------------------------

func TestAgentRunStopsARunParkedAtItsSpendingCap(t *testing.T) {
	f := newFakeAgentRun(t)
	parked := map[string]any{
		"run_id": "run_1", "status": "input_required", "poll_after_ms": 1,
		"pending": map[string]any{"kind": "budget", "cap_usd": 2},
		"cost":    map[string]any{"usd": 2, "basis": "metered"},
	}
	f.onPoll = func(n int) map[string]any {
		if n < 2 {
			return workingRun()
		}
		return parked
	}
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if res.Success || res.Tripped != "cost" {
		t.Errorf("result = %+v, want Tripped %q", res, "cost")
	}
	f.snapshot(func() {
		if !slices.Equal(f.cancels, []string{"run_1"}) {
			t.Errorf("cancels = %v, want the parked run cancelled", f.cancels)
		}
	})
	if !slices.Equal(meter.settled, []float64{2}) {
		t.Errorf("settled = %v, want the 2 the run spent", meter.settled)
	}
}

func TestAgentRunMapsAFailedRun(t *testing.T) {
	cases := []struct {
		name     string
		runError map[string]any
		check    func(Result) bool
	}{
		{"an ordinary failure", map[string]any{"code": "model_error", "message": "the model broke"},
			func(r Result) bool {
				return !r.BudgetExhausted && r.Tripped == "" && strings.Contains(r.Summary, "model_error")
			}},
		{"the dollar cap", map[string]any{"code": "spend_cap_reached", "message": "cap", "limit": "usd"},
			func(r Result) bool { return r.Tripped == "cost" }},
		{"the request cap", map[string]any{"code": "spend_cap_reached", "message": "cap", "limit": "requests"},
			func(r Result) bool { return r.Tripped == "turns" }},
		{"no credit", map[string]any{"code": "insufficient_credits", "message": "empty"},
			func(r Result) bool { return r.BudgetExhausted }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeAgentRun(t)
			failed := completedRun(0.03)
			failed["status"], failed["result"], failed["error"] = "failed", nil, c.runError
			f.onPoll = func(int) map[string]any { return failed }
			meter := newRunMeter(t, 5)

			res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

			if res.Success || !c.check(res) {
				t.Errorf("result = %+v", res)
			}
			// What a failed run spent is still booked.
			if !slices.Equal(meter.settled, []float64{0.03}) {
				t.Errorf("settled = %v, want [0.03]", meter.settled)
			}
		})
	}
}

func TestAgentRunKeepsTheWholeCapHeldWhenTheCostIsUnknown(t *testing.T) {
	f := newFakeAgentRun(t)
	unknown := completedRun(0)
	unknown["cost"] = map[string]any{"usd": nil, "basis": "estimate"} // null: not known, never $0
	f.onPoll = func(int) map[string]any { return unknown }
	meter := newRunMeter(t, 5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	if len(meter.parked) != 1 || res.CostUSD != 2 || !res.ChargePending {
		t.Errorf("parked = %v, cost = %v, pending = %v, want the full 2 cap held and parked", meter.parked, res.CostUSD, res.ChargePending)
	}
}

func TestAgentRunCancelsTheRemoteRunOnShutdownAndStillBooksTheCost(t *testing.T) {
	f := newFakeAgentRun(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	f.onPoll = func(n int) map[string]any {
		switch {
		case n < 2:
			return workingRun()
		case n == 2:
			stop() // the program is shutting down while the run works
			return workingRun()
		}
		cancelled := completedRun(0.04)
		cancelled["status"], cancelled["result"] = "cancelled", nil
		return cancelled
	}
	meter := newRunMeter(t, 5)

	res, err := NewWith(quickAdapter()).ExecuteTicket(ctx, agentRunRequest(f, meter, ticketFolder(t)))

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	noKey(t, res, err)
	f.snapshot(func() {
		if !slices.Equal(f.cancels, []string{"run_1"}) {
			t.Errorf("cancels = %v, want the remote run cancelled", f.cancels)
		}
	})
	if !slices.Equal(meter.settled, []float64{0.04}) || meter.cancelled != 0 {
		t.Errorf("settled = %v, cancelled = %d, want the 0.04 booked once", meter.settled, meter.cancelled)
	}
}

func TestAgentRunRequestsAreChecked(t *testing.T) {
	f := newFakeAgentRun(t)
	good := agentRunRequest(f, newRunMeter(t, 5), t.TempDir())
	cases := map[string]func(*Request){
		"no run meter": func(r *Request) { r.RunMeter = nil },
		"no key":       func(r *Request) { r.APIKey = "" },
		"no model":     func(r *Request) { r.Model = "" },
		"bad address":  func(r *Request) { r.Endpoint = "ftp://example.test" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			req := good
			change(&req)
			if _, err := runAgentRun(t, quickAdapter(), req); !errors.Is(err, ErrInvalidRequest) {
				t.Errorf("err = %v, want ErrInvalidRequest", err)
			}
		})
	}
}

// The hosted AgentRun service refuses a run capped below $1.00 ("422
// input_invalid ... below the $1.00 minimum"). A roster that still says $0.10
// for a cheap model must not make every run fail: the cap is raised to $1.00.
func TestAgentRunNeverStartsARunCappedBelowTheHostedMinimum(t *testing.T) {
	f := newFakeAgentRun(t)
	meter := newRunMeter(t, 5)
	req := agentRunRequest(f, meter, ticketFolder(t))
	req.Limits = Limits{MaxCostUSD: 0.10}

	res := mustRun(t, quickAdapter(), req)

	if !res.Success {
		t.Fatalf("not successful: %s", res.Summary)
	}
	f.snapshot(func() {
		if got := f.runBodies[0]["max_cost_usd"]; got != 1.0 {
			t.Errorf("max_cost_usd = %v, want the hosted minimum of 1", got)
		}
	})
}

// With less than the minimum left in the day, the run is not started at all:
// the service would refuse it, and the money would have been set aside for nothing.
func TestAgentRunDoesNotStartWhenTheDayHasLessThanTheMinimumLeft(t *testing.T) {
	f := newFakeAgentRun(t)
	meter := newRunMeter(t, 0.5)

	res := mustRun(t, quickAdapter(), agentRunRequest(f, meter, ticketFolder(t)))

	if res.Success || !res.BudgetExhausted {
		t.Errorf("success = %v, budget exhausted = %v; want a refusal for lack of budget", res.Success, res.BudgetExhausted)
	}
	f.snapshot(func() {
		if len(f.runBodies) != 0 {
			t.Errorf("%d run(s) were started with too little budget", len(f.runBodies))
		}
	})
}

// Every account must get an agent of its own. Agent ids are unique across the
// whole service while each workspace sees only its own agents, so a shared id
// works for the first account and is "not found" for every other one.
func TestAgentRunGivesEveryAccountItsOwnAgent(t *testing.T) {
	f := newFakeAgentRun(t)
	adapter := quickAdapter()

	for _, key := range []string{testKey, "ar_live_second_account"} {
		req := agentRunRequest(f, newRunMeter(t, 5), ticketFolder(t))
		req.APIKey = key

		if res := mustRun(t, adapter, req); !res.Success {
			t.Fatalf("the account with key %q could not run: %s", key, res.Summary)
		}
	}

	f.snapshot(func() {
		if len(f.agents) != 2 {
			t.Errorf("%d agents were made, want one for each account", len(f.agents))
		}
		for id := range f.agents {
			if strings.Contains(id, testKey) || strings.Contains(id, "second_account") {
				t.Errorf("agent id %q contains the key itself", id)
			}
		}
	})
}
