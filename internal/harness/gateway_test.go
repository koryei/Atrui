package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "sk-test-SECRET-123"

// ---- a scripted fake of the OpenAI-compatible API ---------------------

type scripted struct {
	status  int
	headers map[string]string
	body    any
	delay   time.Duration
}

// fakeAPI answers requests from a script, in order, and records what it was
// sent. When the script runs out it repeats the last answer.
type fakeAPI struct {
	t      *testing.T
	mu     sync.Mutex
	script []scripted
	seen   []chatRequest
	auth   []string
	server *httptest.Server
}

func newFakeAPI(t *testing.T, script ...scripted) *fakeAPI {
	t.Helper()
	f := &fakeAPI{t: t, script: script}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	var body chatRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	n := len(f.seen)
	f.seen = append(f.seen, body)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	step := f.script[min(n, len(f.script)-1)]
	f.mu.Unlock()

	time.Sleep(step.delay)
	for k, v := range step.headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/json")
	status := step.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(step.body)
}

func (f *fakeAPI) requests() []chatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]chatRequest(nil), f.seen...)
}

func usage(prompt, completion int) map[string]any {
	return map[string]any{"prompt_tokens": prompt, "completion_tokens": completion, "prompt_tokens_details": map[string]any{"cached_tokens": 0}}
}

func answer(content string) scripted {
	return scripted{body: map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
		"usage":   usage(1000, 50),
	}}
}

// toolsAsk is a model answer that asks for tools; each call is {name, args}.
func toolsAsk(calls ...[2]string) scripted {
	var out []any
	for i, c := range calls {
		out = append(out, map[string]any{"id": fmt.Sprintf("call_%d", i), "type": "function",
			"function": map[string]any{"name": c[0], "arguments": c[1]}})
	}
	return scripted{body: map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": out}}},
		"usage":   usage(1000, 50),
	}}
}

// ---- a fake meter with real arithmetic --------------------------------

// fakeMeter prices requests at $1 per million prompt tokens and $2 per million
// completion tokens, and refuses to reserve once `cap` dollars are committed.
type fakeMeter struct {
	mu        sync.Mutex
	cap       float64
	committed float64
	reserved  int
	settled   int
	cancelled int
}

type fakeReservation struct {
	m   *fakeMeter
	max float64
}

func (m *fakeMeter) Reserve(prompt, maxCompletion int) (Reservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	worst := float64(prompt)/1e6 + float64(maxCompletion)*2/1e6
	if m.cap > 0 && m.committed+worst > m.cap {
		return nil, ErrBudgetExhausted
	}
	m.committed += worst
	m.reserved++
	return &fakeReservation{m: m, max: worst}, nil
}

func (r *fakeReservation) MaxCostUSD() float64 { return r.max }

func (r *fakeReservation) Settle(u Usage) (float64, error) {
	cost := float64(u.PromptTokens)/1e6 + float64(u.CompletionTokens)*2/1e6
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	r.m.committed += cost - r.max
	r.m.settled++
	return cost, nil
}

func (r *fakeReservation) Cancel() {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	r.m.committed -= r.max
	r.m.cancelled++
}

// ---- helpers ----------------------------------------------------------

func gatewayRequest(t *testing.T, api *fakeAPI, meter Meter) (Request, string) {
	t.Helper()
	dir := t.TempDir()
	return Request{
		TicketID: "T-1", Title: "x", Prompt: "Add a greeting file.", Agent: AgentGateway,
		WorkDir: dir, Endpoint: api.server.URL + "/v1", APIKey: testKey, Model: "test-model",
		FileScope: []string{"greeting.txt", "docs/"}, Check: "test -f greeting.txt", Meter: meter,
	}, dir
}

func runGateway(t *testing.T, req Request) Result {
	t.Helper()
	res, err := New().ExecuteTicket(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// ---- scenarios --------------------------------------------------------

func TestGatewayWritesFilesRunsTheCheckAndFinishes(t *testing.T) {
	api := newFakeAPI(t,
		toolsAsk([2]string{"write_file", `{"path":"greeting.txt","content":"hello\n"}`}),
		toolsAsk([2]string{"run_check", `{}`}),
		answer("Added the greeting file."),
	)
	meter := &fakeMeter{}
	req, dir := gatewayRequest(t, api, meter)

	res := runGateway(t, req)

	if !res.Success || res.Summary != "Added the greeting file." {
		t.Fatalf("result = %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "greeting.txt")); string(data) != "hello\n" {
		t.Errorf("greeting.txt = %q", data)
	}
	if res.Turns != 3 || res.Usage.PromptTokens != 3000 || res.Usage.CompletionTokens != 150 {
		t.Errorf("turns %d, usage %+v", res.Turns, res.Usage)
	}
	if want := 3000.0/1e6 + 150*2.0/1e6; res.CostUSD != want {
		t.Errorf("cost = %v, want %v", res.CostUSD, want)
	}
	if meter.settled != 3 || meter.cancelled != 0 {
		t.Errorf("meter: settled %d, cancelled %d", meter.settled, meter.cancelled)
	}

	seen := api.requests()
	for i, a := range api.auth {
		if a != "Bearer "+testKey {
			t.Errorf("request %d authorization = %q", i, a)
		}
	}
	if seen[0].Model != "test-model" || seen[0].MaxCompletionTokens != DefaultLimits.MaxCompletionTokens || seen[0].MaxTokens != 0 || len(seen[0].Tools) != 4 {
		t.Errorf("first request = model %q, max_completion_tokens %d, max_tokens %d, tools %d", seen[0].Model, seen[0].MaxCompletionTokens, seen[0].MaxTokens, len(seen[0].Tools))
	}
	// The check really ran, and its result was shown to the model.
	last := seen[2].Messages[len(seen[2].Messages)-1]
	if last.Role != "tool" || !strings.Contains(*last.Content, "check passed") {
		t.Errorf("last tool message = %+v", last)
	}
}

func TestGatewayRefusesToWriteOutsideTheFileScopeAndTellsTheModel(t *testing.T) {
	api := newFakeAPI(t,
		toolsAsk([2]string{"write_file", `{"path":"secrets.go","content":"x"}`}),
		answer("Gave up."),
	)
	req, dir := gatewayRequest(t, api, &fakeMeter{})
	res := runGateway(t, req)

	if _, err := os.Stat(filepath.Join(dir, "secrets.go")); err == nil {
		t.Error("an out-of-scope file was written")
	}
	reply := api.requests()[1].Messages
	if got := *reply[len(reply)-1].Content; !strings.Contains(got, "outside the files you may change") {
		t.Errorf("the model was told %q", got)
	}
	if !res.Success {
		t.Errorf("the run itself should still end normally: %+v", res)
	}
}

func TestGatewayStopsAfterDefaultToolTurns(t *testing.T) {
	api := newFakeAPI(t, toolsAsk([2]string{"list_files", `{}`})) // asks for a tool forever
	meter := &fakeMeter{}
	req, _ := gatewayRequest(t, api, meter)

	res := runGateway(t, req)

	if res.Success || res.Tripped != "turns" {
		t.Fatalf("result = %+v, want the turn breaker", res)
	}
	wantLimit := fmt.Sprintf("%d", DefaultLimits.MaxTurns)
	if !strings.Contains(res.Summary, wantLimit) {
		t.Errorf("summary = %q, want %s", res.Summary, wantLimit)
	}
	// DefaultLimits.MaxTurns tool turns were allowed; the next request stopped the run.
	if got, want := len(api.requests()), DefaultLimits.MaxTurns+1; got != want {
		t.Errorf("%d requests were sent, want %d", got, want)
	}
}

func TestGatewayNeverLetsARunPassItsCostLimit(t *testing.T) {
	api := newFakeAPI(t, toolsAsk([2]string{"list_files", `{}`}))
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	// Each request costs about $0.001; the run may spend $0.0025.
	req.Limits = Limits{MaxCostUSD: 0.0025}

	res := runGateway(t, req)

	if res.Tripped != "cost" || res.Success {
		t.Fatalf("result = %+v, want the cost breaker", res)
	}
	if res.CostUSD > 0.0025 {
		t.Errorf("the run spent $%v, past its $0.0025 limit", res.CostUSD)
	}
}

func TestGatewayStopsWithoutSendingWhenTheAccountIsOutOfBudget(t *testing.T) {
	api := newFakeAPI(t, answer("never reached"))
	req, _ := gatewayRequest(t, api, &fakeMeter{cap: 0.000001})

	res := runGateway(t, req)

	if !res.BudgetExhausted || res.Success {
		t.Fatalf("result = %+v", res)
	}
	if n := len(api.requests()); n != 0 {
		t.Errorf("%d requests were sent although there was no budget", n)
	}
}

func TestGatewayReportsRateLimitsWithRetryAfterAndRefundsTheReservation(t *testing.T) {
	api := newFakeAPI(t, scripted{
		status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "120"},
		body: map[string]any{"error": map[string]any{"message": "slow down"}},
	})
	meter := &fakeMeter{}
	req, _ := gatewayRequest(t, api, meter)

	res := runGateway(t, req)

	if !res.RateLimited || res.RetryAfter != 2*time.Minute || res.Success {
		t.Fatalf("result = %+v", res)
	}
	if meter.cancelled != 1 || meter.committed > 1e-12 {
		t.Errorf("a refused request must cost nothing: cancelled %d, committed %v", meter.cancelled, meter.committed)
	}
}

func TestGatewayNeverRevealsTheKeyInResults(t *testing.T) {
	api := newFakeAPI(t, scripted{
		status: http.StatusUnauthorized,
		body:   map[string]any{"error": map[string]any{"message": "bad key " + testKey}},
	})
	req, _ := gatewayRequest(t, api, &fakeMeter{})

	res := runGateway(t, req)

	if res.Success || strings.Contains(res.Summary+res.Output, testKey) {
		t.Errorf("result leaks the key or succeeded: %+v", res)
	}
	if !strings.Contains(res.Summary, "[key hidden]") {
		t.Errorf("summary = %q", res.Summary)
	}
}

func TestGatewayHistoryIsAppendOnly(t *testing.T) {
	// The agent keeps re-reading a big file until the conversation is full.
	var script []scripted
	for i := 0; i < 30; i++ {
		script = append(script, toolsAsk([2]string{"read_file", `{"path":"big.txt"}`}))
	}
	script = append(script, answer("done"))
	api := newFakeAPI(t, script...)
	req, dir := gatewayRequest(t, api, &fakeMeter{})
	must(t, os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("line of text\n", 3000)), 0o644))
	// A small cap on purpose: the point is what happens when the conversation
	// outgrows it, not the default size.
	req.Limits = Limits{MaxTurns: 40, MaxContextTokens: 200_000}
	req.CacheKey = "atrui/p/internal/pool"

	res := runGateway(t, req)
	if res.Success || !strings.Contains(res.Summary, "context limit") {
		t.Fatalf("a run that outgrew its context should stop with a reason; got %+v", res)
	}

	// Every request starts with exactly the messages of the one before it.
	reqs := api.requests()
	if len(reqs) < 2 {
		t.Fatalf("only %d requests", len(reqs))
	}
	for i := 1; i < len(reqs); i++ {
		prev, cur := reqs[i-1].Messages, reqs[i].Messages
		if len(cur) <= len(prev) {
			t.Fatalf("request %d did not grow", i)
		}
		for j := range prev {
			a, _ := json.Marshal(prev[j])
			b, _ := json.Marshal(cur[j])
			if string(a) != string(b) {
				t.Fatalf("request %d rewrote message %d", i, j)
			}
		}
	}
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == "tool" && len(*m.Content) > maxToolMessageBytes+3 {
			t.Errorf("a tool answer of %d bytes was added uncut", len(*m.Content))
		}
	}
	if reqs[0].PromptCacheKey != "atrui/p/internal/pool" {
		t.Errorf("prompt_cache_key = %q", reqs[0].PromptCacheKey)
	}
}

func TestGatewaySystemPrefixReplacesInstructions(t *testing.T) {
	api := newFakeAPI(t, answer("done"))
	req, dir := gatewayRequest(t, api, &fakeMeter{})
	must(t, os.WriteFile(filepath.Join(dir, "SPEC.md"), []byte("# Spec\nline\n"), 0o644))
	req.SystemPrefix = "FROZEN PREFIX"
	runGateway(t, req)
	msgs := api.requests()[0].Messages
	if *msgs[0].Content != "FROZEN PREFIX" || strings.Contains(*msgs[1].Content, "Project spec") {
		t.Fatalf("messages = %q / %q", *msgs[0].Content, *msgs[1].Content)
	}
}

func TestGatewayTimeoutIsAFailedRunNotACrash(t *testing.T) {
	api := newFakeAPI(t, scripted{delay: 600 * time.Millisecond, body: answer("late").body})
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	req.Timeout = 100 * time.Millisecond

	res := runGateway(t, req)

	if res.Success || !strings.Contains(res.Summary, "timed out") {
		t.Errorf("result = %+v", res)
	}
}

func TestGatewayRequestValidation(t *testing.T) {
	api := newFakeAPI(t, answer("x"))
	good, _ := gatewayRequest(t, api, &fakeMeter{})
	bad := map[string]func(*Request){
		"no meter":              func(r *Request) { r.Meter = nil },
		"no key on remote host": func(r *Request) { r.Endpoint = "https://api.example.test/v1"; r.APIKey = "" },
		"no endpoint":           func(r *Request) { r.Endpoint = "" },
		"endpoint not http":     func(r *Request) { r.Endpoint = "file:///etc/passwd" },
		"password in address":   func(r *Request) { r.Endpoint = "https://user:pw@example.test/v1" },
		"no model":              func(r *Request) { r.Model = "" },
		"model with spaces":     func(r *Request) { r.Model = "a b" },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			req := good
			mutate(&req)
			if _, err := New().ExecuteTicket(context.Background(), req); err == nil {
				t.Error("expected an error")
			}
		})
	}
	// A gateway run needs no seat home, unlike the command-line agents.
	if good.SeatHome != "" {
		t.Fatal("test setup: the gateway request should have no seat home")
	}
}

// finishedWork is the shortest run that is allowed to end: one file written
// and a passing check, then the closing words. A run that stops before that is
// reminded to carry on (see TestGatewayRemindsAModelThatStopsBeforeSavingAnything).
func finishedWork(closing string) []scripted {
	return []scripted{
		toolsAsk([2]string{"write_file", `{"path":"greeting.txt","content":"hello\n"}`}),
		toolsAsk([2]string{"run_check", `{}`}),
		answer(closing),
	}
}

func TestGatewayOmitsAuthorizationHeaderWhenKeylessOnLoopback(t *testing.T) {
	api := newFakeAPI(t, finishedWork("Local model ready.")...)
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	req.APIKey = ""

	res := runGateway(t, req)
	if !res.Success {
		t.Fatalf("result = %+v", res)
	}
	if len(api.auth) != 3 {
		t.Fatalf("%d requests sent, want 3", len(api.auth))
	}
	for i, a := range api.auth {
		if a != "" {
			t.Errorf("request %d Authorization header = %q, want empty", i, a)
		}
	}
}

func TestRetryAfterHeaderForms(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"30":      30 * time.Second,
		"":        0,
		"garbage": 0,
		"-5":      0,
		now.Add(90 * time.Second).Format(http.TimeFormat): 90 * time.Second,
		now.Add(-time.Minute).Format(http.TimeFormat):     0,
	}
	for header, want := range cases {
		if got := parseRetryAfterHeader(header, now); got != want {
			t.Errorf("%q: got %v, want %v", header, got, want)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestGatewayClassifiesOutageAndAuthErrors(t *testing.T) {
	t.Run("502/503/504 become Unavailable with RetryAfter", func(t *testing.T) {
		for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
			api := newFakeAPI(t, scripted{status: status, headers: map[string]string{"Retry-After": "45"}, body: `{"error":{"message":"upstream down"}}`})
			req, _ := gatewayRequest(t, api, &fakeMeter{})
			res := runGateway(t, req)
			if res.Success || !res.Unavailable || res.RateLimited || res.KeyRefused {
				t.Fatalf("status %d: res = %+v, want Unavailable", status, res)
			}
			if res.RetryAfter != 45*time.Second {
				t.Errorf("status %d: RetryAfter = %v, want 45s", status, res.RetryAfter)
			}
		}
	})
	t.Run("401/403 become KeyRefused", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			api := newFakeAPI(t, scripted{status: status, body: `{"error":{"message":"invalid api key"}}`})
			req, _ := gatewayRequest(t, api, &fakeMeter{})
			res := runGateway(t, req)
			if res.Success || !res.KeyRefused || res.RateLimited || res.Unavailable {
				t.Fatalf("status %d: res = %+v, want KeyRefused", status, res)
			}
		}
	})
}

func TestGatewayReadsLargeSpecWithoutTruncation(t *testing.T) {
	spec := strings.Repeat(`{"openapi":"3.1.0","paths":{"/items":{"get":{"summary":"list"}}}}`+"\n", 2000) // ~132 KB
	api := newFakeAPI(t,
		toolsAsk([2]string{"read_file", `{"path":"openapi.json"}`}),
		answer("Read the full spec."),
	)
	req, dir := gatewayRequest(t, api, &fakeMeter{})
	must(t, os.WriteFile(filepath.Join(dir, "openapi.json"), []byte(spec), 0o644))
	req.Limits = Limits{MaxContextTokens: 3_500_000, MaxTurns: 40, MaxCostUSD: 500}

	res := runGateway(t, req)
	if !res.Success {
		t.Fatalf("large spec read failed: %+v", res)
	}
	second := api.requests()[1]
	var toolContent string
	for _, m := range second.Messages {
		if m.Role == "tool" && m.Content != nil {
			toolContent = *m.Content
		}
	}
	if len(toolContent) != len(spec) {
		t.Errorf("tool content len = %d, want full %d bytes without truncation", len(toolContent), len(spec))
	}
}

// An agent that answers with words before it has saved anything would end the
// run with nothing to commit. It must be told to carry on, and the run must end
// normally once it does.
func TestGatewayRemindsAModelThatStopsBeforeSavingAnything(t *testing.T) {
	api := newFakeAPI(t,
		answer("Here is my plan: I will add a greeting file."),
		toolsAsk([2]string{"write_file", `{"path":"greeting.txt","content":"hello\n"}`}),
		toolsAsk([2]string{"run_check", `{}`}),
		answer("Added the greeting file."),
	)
	req, dir := gatewayRequest(t, api, &fakeMeter{})

	res := runGateway(t, req)

	if !res.Success || res.Summary != "Added the greeting file." {
		t.Fatalf("result = %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "greeting.txt")); string(data) != "hello\n" {
		t.Errorf("greeting.txt = %q, want the file written after the reminder", data)
	}
	seen := api.requests()
	reminder := seen[1].Messages[len(seen[1].Messages)-1]
	if reminder.Role != "user" || !strings.Contains(*reminder.Content, "not written any file") {
		t.Errorf("second request ended with %+v, want the reminder to write a file", reminder)
	}
}

// A model that never listens must not be reminded for ever: after the limit
// the run ends and the usual "nothing to commit" handling takes over.
func TestGatewayStopsRemindingAfterThreeTimes(t *testing.T) {
	api := newFakeAPI(t, answer("I am done."))
	req, _ := gatewayRequest(t, api, &fakeMeter{})

	res := runGateway(t, req)

	if got := len(api.requests()); got != 1+maxNudges {
		t.Errorf("%d requests sent, want %d (the first plus %d reminders)", got, 1+maxNudges, maxNudges)
	}
	if !res.Success {
		t.Errorf("result = %+v, the run still ends normally", res)
	}
}

// Saying "done" after a failed check is the other way to stop too early.
func TestGatewayRemindsAModelWhoseLastCheckFailed(t *testing.T) {
	api := newFakeAPI(t,
		toolsAsk([2]string{"write_file", `{"path":"other.txt","content":"x\n"}`}),
		toolsAsk([2]string{"run_check", `{}`}), // greeting.txt is missing, so the check fails
		answer("Finished."),
		toolsAsk([2]string{"write_file", `{"path":"greeting.txt","content":"hello\n"}`}),
		toolsAsk([2]string{"run_check", `{}`}),
		answer("Fixed it."),
	)
	req, _ := gatewayRequest(t, api, &fakeMeter{})
	req.FileScope = []string{"greeting.txt", "other.txt"}

	res := runGateway(t, req)

	if !res.Success || res.Summary != "Fixed it." || res.FailedCheck != "" {
		t.Fatalf("result = %+v, want a run that ends on a passing check", res)
	}
	seen := api.requests()
	reminder := seen[3].Messages[len(seen[3].Messages)-1]
	if reminder.Role != "user" || !strings.Contains(*reminder.Content, "last check failed") {
		t.Errorf("request 4 ended with %+v, want the failed-check reminder", reminder)
	}
}
