package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// This test runs a whole ticket the way a real session would, with everything
// real except the AgentRun service: the work loop, the real harness adapter, the
// real pool and ledger, a real git repository. The service is a small fake that
// follows AgentRun's published /v2 routes.

// agentRunRoster is a ten-account roster like the shipped one. agentrun_1 comes
// first in the waterfall (priority 1), the others follow (priority 2).
func agentRunRoster() string {
	var b strings.Builder
	b.WriteString("global_daily_budget_usd: 60\nglobal_sleep_fraction: 0.95\naccounts:\n")
	for n := 1; n <= 10; n++ {
		priority := 2
		if n == 1 {
			priority = 1
		}
		fmt.Fprintf(&b, `  - id: agentrun_%[1]d
    provider_type: agentrun
    base_url: "${AGENTRUN_BASE_URL}"
    api_key_env: AGENTRUN_KEY_%[1]d
    tiers:
      tier1_particle: { model: particle/particle-1, daily_budget_usd: 1.00, run_cap_usd: 0.10, prices: { input_per_mtok: 0.25, output_per_mtok: 1 } }
      tier2_openai:   { model: openai/gpt-6.2-sol, daily_budget_usd: 5.00, run_cap_usd: 1.00, prices: { input_per_mtok: 2, output_per_mtok: 10 } }
    priority: %[2]d
    max_concurrent: 3
    daily_budget_usd: 6.00
    total_budget_usd: 600.00
`, n, priority)
	}
	return b.String()
}

// fakeAgentRunService answers like AgentRun, but finishes every run at once so
// the test does not wait on polling. The account whose key is refusedKey is
// rate limited.
type fakeAgentRunService struct {
	srv        *httptest.Server
	refusedKey string
	// downKey is the account whose run requests get 503 "unavailable"; "*" means every account.
	downKey string
	// wrongKey is the account whose key AgentRun refuses (401).
	wrongKey string
	cost     float64
	files    map[string]string // what every run "wrote"
	// plan is what a planning run answers (lines of NEW_TICKET: ...); every
	// other run answers "Done."
	plan string
	// auditAnswer and qaAnswer replace the reviewers' answers (default: the goal
	// is complete and passes).
	auditAnswer, qaAnswer string
	// chat is what the prompt bar's conversation answers. Empty means the
	// service answers a plain reply, which is what a model that understood the
	// line would do.
	chat string
	// prompts holds the body of every run that was started.
	prompts []string

	mu     sync.Mutex
	starts []string // the key of every attempt to start a run, in order
	caps   []any    // the max_cost_usd of every run that was accepted
	agents map[string]bool
}

func newFakeAgentRunService(t *testing.T, refusedKey string, files map[string]string) *fakeAgentRunService {
	f := &fakeAgentRunService{refusedKey: refusedKey, cost: 0.0123, files: files, agents: map[string]bool{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeAgentRunService) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	path := strings.TrimPrefix(r.URL.Path, "/v2")

	switch {
	case r.Method == http.MethodPost && path == "/agents" && key == f.wrongKey:
		reply(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{
			"code": "unauthenticated", "message": "Send an AgentRun API key as Authorization: Bearer <key>"}})
	case r.Method == http.MethodPost && path == "/agents":
		var body struct{ Definition struct{ ID string } }
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		if f.agents[key+body.Definition.ID] {
			reply(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "agent_exists", "message": "exists"}})
			return
		}
		f.agents[key+body.Definition.ID] = true
		reply(w, http.StatusCreated, map[string]any{"agent_id": body.Definition.ID})
	case r.Method == http.MethodPost && path == "/files":
		reply(w, http.StatusCreated, map[string]any{
			"file":   map[string]any{"file_id": "file_1"},
			"upload": map[string]any{"method": "PUT", "url": f.srv.URL + "/v2/uploads/file_1"},
		})
	case r.Method == http.MethodPut:
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/runs"):
		f.starts = append(f.starts, key)
		if key == f.refusedKey {
			reply(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{
				"code": "rate_limited", "message": "slow down", "retryable": true, "retry_after_ms": 30000}})
			return
		}
		if f.downKey == "*" || key == f.downKey {
			reply(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]any{
				"code": "unavailable", "message": "AgentRun cloud cannot answer right now", "retryable": true, "retry_after_ms": 1}})
			return
		}
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		f.caps = append(f.caps, body["max_cost_usd"])
		f.prompts = append(f.prompts, string(data))
		answer := "Done."
		if f.plan != "" && strings.Contains(string(data), "Cut the goal into small tickets") {
			answer = f.plan
		}
		// The goal's reviewers (see goal_audit.go) are satisfied unless a test
		// says otherwise through reviewAnswer.
		switch {
		case strings.Contains(string(data), "You review a goal"):
			answer = ifEmptyString(f.auditAnswer, "VERDICT: COMPLETE")
		case strings.Contains(string(data), "final, strict quality reviewer"):
			answer = ifEmptyString(f.qaAnswer, "VERDICT: PASS")
		case strings.Contains(string(data), "talking to the person who owns this workspace"):
			answer = ifEmptyString(f.chat, "ACTION: reply_only\nNothing is running yet.")
		}
		reply(w, http.StatusAccepted, map[string]any{
			"run_id": "run_1", "status": "completed",
			"result": map[string]any{"final_answer": answer},
			"cost": map[string]any{"usd": f.cost, "basis": "metered",
				"tokens": map[string]any{"input": 900, "output": 100, "cache_read": 0, "cache_write": 0, "requests": 3}},
		})
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/files"):
		var list []map[string]any
		for name, content := range f.files {
			list = append(list, map[string]any{"path": name, "size_bytes": len(content)})
		}
		reply(w, http.StatusOK, map[string]any{"files": list, "complete": true})
	case r.Method == http.MethodGet && strings.Contains(path, "/files/"):
		_, _ = io.WriteString(w, f.files[path[strings.Index(path, "/files/")+len("/files/"):]])
	default:
		reply(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "not_found", "message": path}})
	}
}

func TestRateLimitedFirstAccountHandsTheTicketToTheNextOneAtOnce(t *testing.T) {
	service := newFakeAgentRunService(t, "key-1", map[string]string{"T-1.txt": "done\n"})
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}
	f := newSwarmWith(t, agentRunRoster(), scopedTicket("T-1"))
	f.o.agents = harness.New() // the real adapter, talking to the fake service

	started := time.Now()
	f.run()
	elapsed := time.Since(started)

	if got := f.ticket("T-1"); got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done", got.Status, got.Note)
	}
	if elapsed > time.Second {
		t.Errorf("the ticket took %v; moving to the next account should take well under a second", elapsed)
	}

	// The first account was tried, refused, and the next one finished the job.
	service.mu.Lock()
	starts, caps := service.starts, service.caps
	service.mu.Unlock()
	if len(starts) != 2 || starts[0] != "key-1" || starts[1] == "key-1" {
		t.Errorf("run attempts by key = %v, want key-1 first and then another account", starts)
	}
	if len(caps) != 1 || caps[0] != 1.0 {
		t.Errorf("accepted runs asked for caps %v, want one run capped at AgentRun's $1.00 minimum", caps)
	}

	// The ledger shows the real cost, on the account that did the work, and
	// nothing on the one that was refused or anywhere else.
	var total float64
	var worker string
	for _, a := range f.pool.ListAccounts() {
		total += a.SpentTodayUSD
		if a.SpentTodayUSD > 0 {
			worker = a.ID
		}
		if a.InFlight != 0 {
			t.Errorf("%s still has %d run(s) in flight: something was not released", a.ID, a.InFlight)
		}
	}
	if worker == "" || worker == "agentrun_1" || total < 0.0123-1e-9 || total > 0.0123+1e-9 {
		t.Errorf("spent $%.6f in total, on %q; want $0.0123 on an account other than agentrun_1", total, worker)
	}
	if first := f.account("agentrun_1"); first.State != pool.StateCooldown {
		t.Errorf("agentrun_1 is %s, want it resting after the 429", first.State)
	}
}
