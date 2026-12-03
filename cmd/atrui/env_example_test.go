package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/pool"
)

// .env.example must name every variable the shipped roster needs. If someone
// adds an account or a model to swarm/seats.yaml and forgets the example, a
// new user would hit a missing-variable error on their first run.
func TestEnvExampleCoversTheShippedRoster(t *testing.T) {
	example, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, ".env"), example, 0o600))

	names := []string{"AGENTRUN_BASE_URL", "ATRUI_NOTIFY_PROVIDER", "ATRUI_WEBHOOK_URL", "ATRUI_BOT_TOKEN", "ATRUI_CHAT_ID"}
	for n := 1; n <= 10; n++ {
		names = append(names, fmt.Sprintf("AGENTRUN_KEY_%d", n))
	}
	forgetEnv(t, names...)
	// loadDotEnv sets variables for the whole process; the forgetEnv calls above
	// put each one back to unset when the test ends.
	if _, _, err := loadDotEnv(dir); err != nil {
		t.Fatal(err)
	}

	roster, err := pool.Load("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer roster.Close()
	if err := checkAccountsReady(roster.ListAccounts()); err != nil {
		t.Errorf(".env.example does not satisfy the shipped roster: %v", err)
	}

	// The roster talks to AgentRun Cloud, so the example must point at it and
	// the models must be the vendor-prefixed names AgentRun uses.
	if got := os.Getenv("AGENTRUN_BASE_URL"); got != "https://api.agentrun.ai/v2" {
		t.Errorf("AGENTRUN_BASE_URL in .env.example = %q, want the hosted AgentRun address", got)
	}
	for _, account := range roster.ListAccounts() {
		if account.ProviderType != pool.ProviderAgentRun {
			t.Errorf("%s has provider_type %q, want %q", account.ID, account.ProviderType, pool.ProviderAgentRun)
		}
		for tier := range account.Tiers {
			creds, err := credentialsFor(account, tier)
			if err != nil {
				t.Errorf("%s/%s: %v", account.ID, tier, err)
			} else if !strings.Contains(creds.Model, "/") {
				t.Errorf("%s/%s model %q should look like vendor/model", account.ID, tier, creds.Model)
			}
		}
	}
}

// The example must never carry something that looks like a real secret.
func TestEnvExampleHoldsOnlyPlaceholders(t *testing.T) {
	example, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(example), "\n") {
		name, value, found := strings.Cut(line, "=")
		if !found || strings.HasPrefix(strings.TrimSpace(name), "#") {
			continue
		}
		if strings.HasSuffix(name, "_KEY") || strings.Contains(name, "API_KEY") {
			if !strings.HasPrefix(value, "REPLACE") {
				t.Errorf("%s should be a REPLACE_... placeholder, got %q", name, value)
			}
		}
	}
}
