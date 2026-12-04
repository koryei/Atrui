package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// An account whose key AgentRun refuses (often the placeholder from
// .env.example) must not use up the ticket's attempts: the ticket moves to the
// next account and the bad one rests for a long while.
func TestARefusedKeyRestsTheAccountAndNeverCostsAnAttempt(t *testing.T) {
	service := newFakeAgentRunService(t, "", map[string]string{"T-1.txt": "done\n"})
	service.wrongKey = "key-1"
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}
	f := newSwarmWith(t, agentRunRoster(), scopedTicket("T-1"))
	f.o.agents = harness.New()

	f.run()

	got := f.ticket("T-1")
	if got.Status != blackboard.StatusDone {
		t.Fatalf("ticket is %s (%s), want done on an account with a good key", got.Status, got.Note)
	}
	first := f.account("agentrun_1")
	if first.State != pool.StateCooldown || !strings.Contains(first.CooldownReason, "refused the key") || !strings.Contains(first.CooldownReason, "AGENTRUN_KEY_1") {
		t.Errorf("agentrun_1 is %s (%q), want it resting with the reason and the .env name to fix", first.State, first.CooldownReason)
	}
}

func TestPlaceholderKeysAreNamedAtStartup(t *testing.T) {
	t.Setenv("AGENTRUN_KEY_1", "ar_live_real")
	t.Setenv("AGENTRUN_KEY_2", "REPLACE_WITH_AGENTRUN_KEY_2")
	accounts := []pool.Account{{ID: "agentrun_1", APIKeyEnv: "AGENTRUN_KEY_1"}, {ID: "agentrun_2", APIKeyEnv: "AGENTRUN_KEY_2"}}

	got := placeholderWarnings(accounts)

	if len(got) != 1 || !strings.Contains(got[0], "AGENTRUN_KEY_2") || !strings.Contains(got[0], "agentrun_2") {
		t.Errorf("warnings = %v, want exactly one, naming AGENTRUN_KEY_2 and agentrun_2", got)
	}
}

func TestPushHintExplainsAMissingGitHubLogin(t *testing.T) {
	err := fmt.Errorf("git push origin stage failed: exit status 128: fatal: could not read Username for 'https://github.com': terminal prompts disabled")
	if hint := pushHint(err); !strings.Contains(hint, "gh auth login") || !strings.Contains(hint, "--no-stage") {
		t.Errorf("hint = %q, want advice on logging in or using --no-stage", hint)
	}
	if hint := pushHint(fmt.Errorf("remote rejected")); hint != "" {
		t.Errorf("hint = %q, want none for an unrelated failure", hint)
	}
}
