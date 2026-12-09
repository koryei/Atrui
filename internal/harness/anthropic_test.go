package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAnthropic struct {
	t      *testing.T
	mu     sync.Mutex
	script []scripted
	seen   []anthropicRequest
	paths  []string
	keys   []string
	vers   []string
	auths  []string
	server *httptest.Server
}

func newFakeAnthropic(t *testing.T, script ...scripted) *fakeAnthropic {
	t.Helper()
	f := &fakeAnthropic{t: t, script: script}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAnthropic) handle(w http.ResponseWriter, r *http.Request) {
	var body anthropicRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	n := len(f.seen)
	f.seen = append(f.seen, body)
	f.paths = append(f.paths, r.URL.Path)
	f.keys = append(f.keys, r.Header.Get("x-api-key"))
	f.vers = append(f.vers, r.Header.Get("anthropic-version"))
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	step := f.script[min(n, len(f.script)-1)]
	f.mu.Unlock()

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

func anthropicAnswer(text string) scripted {
	return scripted{body: map[string]any{
		"id":          "msg_1",
		"type":        "message",
		"role":        "assistant",
		"content":     []any{map[string]any{"type": "text", "text": text}},
		"stop_reason": "end_turn",
		"usage": map[string]any{
			"input_tokens":                800,
			"cache_creation_input_tokens": 100,
			"cache_read_input_tokens":     100,
			"output_tokens":               50,
		},
	}}
}

func anthropicToolUse(calls ...[2]string) scripted {
	var content []any
	for i, c := range calls {
		content = append(content, map[string]any{
			"type":  "tool_use",
			"id":    "toolu_" + string(rune('a'+i)),
			"name":  c[0],
			"input": json.RawMessage(c[1]),
		})
	}
	return scripted{body: map[string]any{
		"id":          "msg_tool",
		"type":        "message",
		"role":        "assistant",
		"content":     content,
		"stop_reason": "tool_use",
		"usage": map[string]any{
			"input_tokens":                900,
			"cache_creation_input_tokens": 0,
			"cache_read_input_tokens":     100,
			"output_tokens":               50,
		},
	}}
}

func TestAnthropicWritesFilesRunsCheckAndFinishes(t *testing.T) {
	api := newFakeAnthropic(t,
		anthropicToolUse([2]string{"write_file", `{"path":"greeting.txt","content":"hello from claude\n"}`}),
		anthropicToolUse([2]string{"run_check", `{}`}),
		anthropicAnswer("Added the greeting file."),
	)
	meter := &fakeMeter{}
	dir := t.TempDir()
	res, err := New().ExecuteTicket(context.Background(), Request{
		TicketID:  "T-1",
		Title:     "x",
		Prompt:    "Add greeting.txt",
		Agent:     AgentAnthropic,
		WorkDir:   dir,
		Endpoint:  api.server.URL + "/v1",
		APIKey:    testKey,
		Model:     "claude-sonnet-4-6",
		FileScope: []string{"greeting.txt"},
		Check:     "test -f greeting.txt",
		Meter:     meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || res.Summary != "Added the greeting file." {
		t.Fatalf("result = %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "greeting.txt")); string(data) != "hello from claude\n" {
		t.Errorf("greeting.txt = %q", data)
	}
	if res.Turns != 3 || res.Usage.PromptTokens != 3000 || res.Usage.CachedTokens != 300 || res.Usage.CompletionTokens != 150 {
		t.Errorf("turns=%d usage=%+v", res.Turns, res.Usage)
	}
	if meter.settled != 3 || meter.cancelled != 0 {
		t.Errorf("meter settled=%d cancelled=%d", meter.settled, meter.cancelled)
	}
	if len(api.paths) != 3 || api.paths[0] != "/v1/messages" {
		t.Errorf("paths = %v", api.paths)
	}
	if api.keys[0] != testKey || api.vers[0] != anthropicVersion || api.auths[0] != "" {
		t.Errorf("headers key=%q version=%q auth=%q", api.keys[0], api.vers[0], api.auths[0])
	}
	if len(api.seen[1].Messages) != 3 || api.seen[1].Messages[2].Role != "user" || api.seen[1].Messages[2].Content[0].Type != "tool_result" {
		t.Errorf("second request messages = %+v", api.seen[1].Messages)
	}
}

func TestAnthropicAskIsOneRequestWithoutTools(t *testing.T) {
	api := newFakeAnthropic(t, anthropicAnswer("Keep it in internal/pool."))
	meter := &fakeMeter{}
	got, err := New().Ask(context.Background(), Question{
		Agent:    AgentAnthropic,
		Text:     "Where should limits live?",
		Context:  "ticket T-2",
		Endpoint: api.server.URL + "/v1",
		APIKey:   testKey,
		Model:    "claude-sonnet-4-6",
		Meter:    meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Keep it in internal/pool." || got.CostUSD <= 0 {
		t.Fatalf("answer = %+v", got)
	}
	if len(api.seen) != 1 || len(api.seen[0].Tools) != 0 || api.seen[0].System == "" {
		t.Fatalf("seen = %+v", api.seen)
	}
}

func TestAnthropicHandlesRateLimitAndScrubsKey(t *testing.T) {
	api := newFakeAnthropic(t, scripted{
		status:  http.StatusTooManyRequests,
		headers: map[string]string{"Retry-After": "12"},
		body:    map[string]any{"type": "error", "error": map[string]any{"type": "rate_limit_error", "message": "rate limited for " + testKey}},
	})
	meter := &fakeMeter{}
	res, err := New().ExecuteTicket(context.Background(), Request{
		TicketID: "T-1", Title: "x", Prompt: "do x", Agent: AgentAnthropic,
		WorkDir: t.TempDir(), Endpoint: api.server.URL + "/v1", APIKey: testKey, Model: "claude-sonnet-4-6",
		Meter: meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.RateLimited || res.RetryAfter != 12*time.Second {
		t.Errorf("res = %+v, want rate limited with 12s retry-after", res)
	}
	if meter.cancelled != 1 || meter.settled != 0 {
		t.Errorf("meter cancelled=%d settled=%d", meter.cancelled, meter.settled)
	}

	got, err := New().Ask(context.Background(), Question{
		Agent: AgentAnthropic, Text: "q", Endpoint: api.server.URL + "/v1", APIKey: testKey, Model: "claude-sonnet-4-6", Meter: meter,
	})
	if err != nil || !got.RateLimited {
		t.Fatalf("ask = %+v, err = %v", got, err)
	}

	badAuth := newFakeAnthropic(t, scripted{
		status: http.StatusUnauthorized,
		body:   map[string]any{"error": map[string]any{"message": "bad key " + testKey}},
	})
	res, err = New().ExecuteTicket(context.Background(), Request{
		TicketID: "T-1", Title: "x", Prompt: "do x", Agent: AgentAnthropic,
		WorkDir: t.TempDir(), Endpoint: badAuth.server.URL + "/v1", APIKey: testKey, Model: "claude-sonnet-4-6",
		Meter: meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.KeyRefused || strings.Contains(res.Summary, testKey) || !strings.Contains(res.Summary, "[key hidden]") {
		t.Errorf("res = %+v, want KeyRefused with scrubbed key", res)
	}
}

func TestAnthropicNeverFollowsRedirects(t *testing.T) {
	target := newFakeAnthropic(t, anthropicAnswer("nope"))
	redirector := httptest.NewServer(http.RedirectHandler(target.server.URL+"/v1/messages", http.StatusFound))
	t.Cleanup(redirector.Close)

	meter := &fakeMeter{}
	res, err := New().ExecuteTicket(context.Background(), Request{
		TicketID: "T-1", Title: "x", Prompt: "do x", Agent: AgentAnthropic,
		WorkDir: t.TempDir(), Endpoint: redirector.URL + "/v1", APIKey: testKey, Model: "claude-sonnet-4-6",
		Meter: meter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Success {
		t.Fatalf("redirect succeeded unexpectedly: %+v", res)
	}
	if len(target.seen) != 0 {
		t.Errorf("redirect target received %d request(s) with API key", len(target.seen))
	}
}
