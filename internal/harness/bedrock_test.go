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
)

// ---- a scripted fake of the Bedrock Converse API -----------------------

type bedrockStep struct {
	status  int
	headers map[string]string
	body    any
}

type fakeBedrock struct {
	mu     sync.Mutex
	script []bedrockStep
	seen   []converseRequest
	auth   []string
	paths  []string
	server *httptest.Server
}

func newFakeBedrock(t *testing.T, script ...bedrockStep) *fakeBedrock {
	t.Helper()
	f := &fakeBedrock{script: script}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeBedrock) handle(w http.ResponseWriter, r *http.Request) {
	var body converseRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	n := len(f.seen)
	f.seen = append(f.seen, body)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.paths = append(f.paths, r.URL.Path)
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

func converseUsage(in, out, cached int) map[string]any {
	return map[string]any{"inputTokens": in, "outputTokens": out, "cacheReadInputTokens": cached, "cacheWriteInputTokens": 0}
}

func converseAnswer(text string) bedrockStep {
	return bedrockStep{body: map[string]any{
		"output":     map[string]any{"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"text": text}}}},
		"stopReason": "end_turn",
		"usage":      converseUsage(1000, 50, 200),
	}}
}

func converseToolAsk(id, name string, input map[string]any) bedrockStep {
	return bedrockStep{body: map[string]any{
		"output": map[string]any{"message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"toolUse": map[string]any{"toolUseId": id, "name": name, "input": input}},
		}}},
		"stopReason": "tool_use",
		"usage":      converseUsage(1000, 50, 200),
	}}
}

func bedrockRequest(t *testing.T, api *fakeBedrock, meter Meter) (Request, string) {
	t.Helper()
	t.Setenv("AWS_REGION", "us-east-1") // the fake server's address names no region
	dir := t.TempDir()
	return Request{
		TicketID: "T-1", Title: "x", Prompt: "Add a greeting file.", Agent: AgentBedrock,
		WorkDir: dir, Endpoint: api.server.URL, APIKey: "AKIDEXAMPLE", SecretKey: "SECRETKEYEXAMPLE",
		SessionToken: "SESSIONTOKEN", Model: "amazon.nova-lite-v1:0",
		FileScope: []string{"greeting.txt"}, Check: "test -f greeting.txt", Meter: meter,
	}, dir
}

func TestBedrockWritesFilesRunsTheCheckAndFinishes(t *testing.T) {
	api := newFakeBedrock(t,
		converseToolAsk("tu-1", "write_file", map[string]any{"path": "greeting.txt", "content": "hello\n"}),
		converseToolAsk("tu-2", "run_check", map[string]any{}),
		converseAnswer("Added the greeting file."),
	)
	meter := &fakeMeter{}
	req, dir := bedrockRequest(t, api, meter)

	res, err := New().ExecuteTicket(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	if !res.Success || res.Summary != "Added the greeting file." {
		t.Fatalf("result = %+v", res)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "greeting.txt")); string(data) != "hello\n" {
		t.Errorf("greeting.txt = %q", data)
	}
	if res.Turns != 3 || res.Usage.PromptTokens != 3000 || res.Usage.CompletionTokens != 150 || res.Usage.CachedTokens != 600 {
		t.Errorf("turns %d, usage %+v", res.Turns, res.Usage)
	}
	if meter.settled != 3 || meter.cancelled != 0 {
		t.Errorf("meter: settled %d, cancelled %d", meter.settled, meter.cancelled)
	}

	// The request is signed with the AWS credential and goes to the Converse route.
	if got := api.paths[0]; got != "/model/amazon.nova-lite-v1:0/converse" {
		t.Errorf("path = %q", got)
	}
	for i, a := range api.auth {
		if !strings.HasPrefix(a, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") {
			t.Errorf("request %d authorization = %q", i, a)
		}
		if !strings.Contains(a, "x-amz-security-token") {
			t.Errorf("request %d does not sign the session token: %s", i, a)
		}
	}

	first := api.seen[0]
	if first.InferenceConfig == nil || first.InferenceConfig.MaxTokens != DefaultLimits.MaxCompletionTokens {
		t.Errorf("inference config = %+v", first.InferenceConfig)
	}
	if len(first.ToolConfig.Tools) != 4 || first.ToolConfig.Tools[0].ToolSpec.InputSchema.JSON["type"] != "object" {
		t.Errorf("tools = %+v", first.ToolConfig.Tools)
	}
	// The system prompt is in Bedrock's own field, not in the messages.
	if len(first.System) != 1 || first.Messages[0].Role != "user" {
		t.Errorf("system %d blocks, first message %q", len(first.System), first.Messages[0].Role)
	}
	// The check really ran, and its result went back as a toolResult block.
	last := api.seen[2].Messages[len(api.seen[2].Messages)-1]
	if last.Role != "user" || last.Content[0].ToolResult == nil ||
		!strings.Contains(blockText(last.Content[0].ToolResult.Content[0]), "check passed") {
		t.Errorf("last tool message = %+v", last)
	}
}

// blockText is a small helper so the test reads like a sentence.
func blockText(b converseBlock) string {
	if b.Text == nil {
		return ""
	}
	return *b.Text
}

func TestBedrockApiKeyIsSentAsABearerToken(t *testing.T) {
	api := newFakeBedrock(t, converseAnswer("done"))
	req, _ := bedrockRequest(t, api, &fakeMeter{})
	req.SecretKey, req.SessionToken = "", ""

	if _, err := New().ExecuteTicket(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := api.auth[0]; got != "Bearer AKIDEXAMPLE" {
		t.Errorf("authorization = %q, want a bearer token", got)
	}
}

func TestBedrockReportsRateLimitsAndRefundsTheReservation(t *testing.T) {
	api := newFakeBedrock(t, bedrockStep{
		status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "30"},
		body: map[string]any{"message": "Too many requests"},
	})
	req, _ := bedrockRequest(t, api, &fakeMeter{})

	res, err := New().ExecuteTicket(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !res.RateLimited || res.RetryAfter.Seconds() != 30 {
		t.Errorf("result = %+v, want a rate limit of 30s", res)
	}
	if meter := req.Meter.(*fakeMeter); meter.cancelled != 1 || meter.settled != 0 {
		t.Errorf("meter: cancelled %d, settled %d", meter.cancelled, meter.settled)
	}
}

func TestBedrockNeverRevealsTheCredentialInResults(t *testing.T) {
	api := newFakeBedrock(t, bedrockStep{status: http.StatusForbidden, body: map[string]any{
		"message": "Signature does not match for SECRETKEYEXAMPLE",
	}})
	req, _ := bedrockRequest(t, api, &fakeMeter{})

	res, err := New().ExecuteTicket(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Summary, "SECRETKEYEXAMPLE") {
		t.Errorf("the secret key reached the result: %q", res.Summary)
	}
	if !strings.Contains(res.Summary, "[key hidden]") {
		t.Errorf("summary = %q, want the key hidden", res.Summary)
	}
}

func TestConverseMessagesMergeResultsAndKeepToolInputAsAnObject(t *testing.T) {
	call := func(id, name, args string) toolCall {
		var c toolCall
		c.ID, c.Type = id, "function"
		c.Function.Name, c.Function.Arguments = name, args
		return c
	}
	_, msgs, err := converseMessages([]chatMessage{
		{Role: "system", Content: text("rules")},
		{Role: "user", Content: text("do it")},
		{Role: "assistant", ToolCalls: []toolCall{
			call("a", "list_files", `{"path":"."}`),
			call("b", "read_file", "not json"),
		}},
		{Role: "tool", ToolCallID: "a", Content: text("one")},
		{Role: "tool", ToolCallID: "b", Content: text("two")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("%d messages, want 3 (user, assistant, merged tool results)", len(msgs))
	}
	if got := len(msgs[2].Content); got != 2 || msgs[2].Content[0].ToolResult.ToolUseID != "a" || msgs[2].Content[1].ToolResult.ToolUseID != "b" {
		t.Errorf("tool results were not merged: %+v", msgs[2])
	}
	for _, block := range msgs[1].Content {
		if block.ToolUse != nil && !json.Valid(block.ToolUse.Input) {
			t.Errorf("tool input %q is not valid JSON", block.ToolUse.Input)
		}
	}
}
