package main

import (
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

	forgetEnv(t, "VIBE_BASE_URL", "VIBE_API_KEY", "VIBE_MODEL", "AGENTRUN_BASE_URL",
		"AGENTRUN_API_KEY_1", "AGENTRUN_API_KEY_2", "AGENTRUN_API_KEY_3",
		"AGENTRUN_VOLUME_MODEL", "AGENTRUN_BRAIN_MODEL_1", "AGENTRUN_BRAIN_MODEL_2", "AGENTRUN_BRAIN_MODEL_3",
		"ATRUI_NOTIFY_PROVIDER", "ATRUI_WEBHOOK_URL", "ATRUI_BOT_TOKEN", "ATRUI_CHAT_ID")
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
