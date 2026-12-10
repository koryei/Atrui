package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/connect"
	"github.com/koryei/atrui/internal/pool"
)

// doctorProject is a folder with a connected AgentRun roster and one real key
// (agentrun_1), the way `atrui connect` leaves a project.
func doctorProject(t *testing.T, service *fakeAgentRunService) string {
	t.Helper()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "swarm"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte(agentRunRoster()), 0o644))
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	// The other nine keys are still placeholders and must be left out.
	for n := 2; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), "REPLACE_WITH_YOUR_KEY")
	}
	withValidator(t, func(connect.Kind, string) error { return nil })
	return dir
}

// A healthy provider is reported as answering, with what it said and what it cost.
func TestDoctorReportsAProviderThatAnswers(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	dir := doctorProject(t, service)

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir}, &out, &errs); err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out.String())
	}
	for _, want := range []string{"agentrun_1", "the provider accepted the key", `answered "Done."`, "cost $0.0123", "Everything answered"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

// When the provider refuses the key, doctor shows the provider's own words
// instead of the workspace's one-line "check your provider".
func TestDoctorShowsTheProvidersOwnErrorText(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	service.wrongKey = "key-1"
	dir := doctorProject(t, service)

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir}, &out, &errs); err == nil {
		t.Fatalf("doctor should fail when the key is refused:\n%s", out.String())
	}
	for _, want := range []string{"FAIL", "Send an AgentRun API key as Authorization: Bearer"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

// With nothing connected, doctor says how to connect instead of failing.
func TestDoctorWithNothingConnectedSaysHowToConnect(t *testing.T) {
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "swarm"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte("accounts: []\n"), 0o644))
	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir}, &out, &errs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "atrui connect") {
		t.Errorf("doctor did not point at atrui connect:\n%s", out.String())
	}
}

// A roster written before AgentRun's $1.00 run minimum has a Particle day of
// $1.00, which now fits one run. Doctor says so and says what to change.
func TestDoctorWarnsWhenADailyBudgetFitsOnlyOneRun(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	dir := doctorProject(t, service)

	var out, errs strings.Builder
	_ = runDoctor([]string{"--dir", dir}, &out, &errs)
	if !strings.Contains(out.String(), "Note: agentrun_1 tier1_particle has a daily budget of $1.00") ||
		!strings.Contains(out.String(), "daily_budget_usd") {
		t.Errorf("doctor did not warn about the small daily budget:\n%s", out.String())
	}
}

// Someone who commented out the first keys and filled in later slots must have
// those later accounts tested, not the ones with no key.
func TestDoctorTestsOnlyAccountsThatHaveAKey(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	dir := doctorProject(t, service)
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), "")
	}
	for n := 4; n <= 6; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir, "--all"}, &out, &errs); err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out.String())
	}
	for _, want := range []string{"3 provider account(s)", "Testing agentrun_4", "Testing agentrun_5", "Testing agentrun_6"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestDoctorConnectKindCoversAllProviders(t *testing.T) {
	cases := []struct {
		name string
		acct pool.Account
		want connect.Kind
	}{
		{"agentrun", pool.Account{ProviderType: pool.ProviderAgentRun}, connect.AgentRun},
		{"anthropic", pool.Account{ProviderType: pool.ProviderAnthropic, BaseURL: "https://api.anthropic.com/v1"}, connect.ClaudeKey},
		{"openai", pool.Account{ProviderType: pool.ProviderOpenAICompatible, BaseURL: "https://api.openai.com/v1"}, connect.OpenAIKey},
		{"mistral", pool.Account{ProviderType: pool.ProviderOpenAICompatible, BaseURL: "https://api.mistral.ai/v1"}, connect.Gateway},
		{"ollama", pool.Account{ProviderType: pool.ProviderOpenAICompatible, BaseURL: "http://127.0.0.1:11434/v1"}, connect.Gateway},
	}
	for _, tc := range cases {
		got, ok := connectKind(tc.acct)
		if !ok || got != tc.want {
			t.Errorf("%s: connectKind = (%q, %v), want (%q, true)", tc.name, got, ok, tc.want)
		}
	}
}

func TestDoctorSupportsOpenAIAnthropicOllamaAndAgentRun(t *testing.T) {
	agentRun := newFakeAgentRunService(t, "", nil)

	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-openai" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1"}]}`))
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "gpt-4.1" {
			http.Error(w, "unexpected model "+body.Model, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`))
	}))
	defer openaiSrv.Close()

	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-ant" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-6"}]}`))
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "claude-sonnet-4-6" {
			http.Error(w, "unexpected model "+body.Model, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":2}}`))
	}))
	defer anthropicSrv.Close()

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "unexpected auth header", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen2.5-coder"}]}`))
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "qwen2.5-coder" {
			http.Error(w, "unexpected model "+body.Model, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}],"usage":{"prompt_tokens":8,"completion_tokens":1}}`))
	}))
	defer ollamaSrv.Close()

	roster := fmt.Sprintf(`accounts:
  - id: openai_1
    provider_type: openai_compatible
    base_url: %q
    api_key_env: OPENAI_API_KEY
    tiers:
      tier2_openai:
        model: gpt-4.1
        prices: { input_per_mtok: 2, output_per_mtok: 8 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 10
    total_budget_usd: 100
  - id: anthropic_1
    provider_type: anthropic
    base_url: %q
    api_key_env: ANTHROPIC_API_KEY
    tiers:
      tier2_openai:
        model: claude-sonnet-4-6
        prices: { input_per_mtok: 3, output_per_mtok: 15 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 10
    total_budget_usd: 100
  - id: ollama_1
    provider_type: openai_compatible
    base_url: %q
    tiers:
      tier1_particle:
        model: qwen2.5-coder
        prices: { input_per_mtok: 1, output_per_mtok: 2 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 10
    total_budget_usd: 100
  - id: agentrun_1
    provider_type: agentrun
    base_url: %q
    api_key_env: AGENTRUN_KEY_1
    tiers:
      tier1_particle:
        model: particle/particle-1
        prices: { input_per_mtok: 0.1, output_per_mtok: 0.5 }
    priority: 1
    max_concurrent: 1
    daily_budget_usd: 3
    total_budget_usd: 100
`, openaiSrv.URL+"/v1", anthropicSrv.URL+"/v1", ollamaSrv.URL+"/v1", agentRun.srv.URL+"/v2")

	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "swarm"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte(roster), 0o644))
	t.Setenv("OPENAI_API_KEY", "sk-openai")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant")
	t.Setenv("AGENTRUN_KEY_1", "key-1")

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir, "--all"}, &out, &errs); err != nil {
		t.Fatalf("doctor --all failed: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"4 provider account(s)",
		"Testing openai_1",
		"model gpt-4.1",
		"Testing anthropic_1",
		"model claude-sonnet-4-6",
		"Testing ollama_1",
		"model qwen2.5-coder, keyless",
		"the local server answered",
		"Testing agentrun_1",
		"model particle/particle-1",
		"Everything answered",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}
