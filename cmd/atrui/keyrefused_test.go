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

	if hasPlaceholderKey(accounts[0]) || !hasPlaceholderKey(accounts[1]) {
		t.Fatal("only the account with the REPLACE_WITH key should count as a placeholder")
	}
	got := placeholderWarnings(accounts[1:])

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

// --no-stage merges into main, so a checkout on another branch must be
// refused before any agent run is paid for.
func TestRequireMainBranchRefusesAnotherBranch(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "chore: start"},
	} {
		if _, err := execRunner(t.Context(), dir, "git", args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := requireMainBranch(dir); err != nil {
		t.Fatalf("on main: %v, want no error", err)
	}

	if _, err := execRunner(t.Context(), dir, "git", "switch", "-q", "-c", "feature"); err != nil {
		t.Fatal(err)
	}
	err := requireMainBranch(dir)

	if err == nil || !strings.Contains(err.Error(), "feature") || !strings.Contains(err.Error(), "git checkout main") {
		t.Errorf("err = %v, want it to name the branch and say how to fix it", err)
	}
}

// Someone with two keys must be able to run on two accounts even though the
// shipped roster lists ten: an account whose key is not in .env at all is left
// out, exactly like one with a placeholder, instead of stopping the start.
func TestAccountWithNoKeyIsLeftOutNotFatal(t *testing.T) {
	t.Setenv("AGENTRUN_KEY_1", "ar_live_real")
	t.Setenv("AGENTRUN_KEY_3", "")
	account := pool.Account{ID: "agentrun_3", APIKeyEnv: "AGENTRUN_KEY_3"}

	if !hasPlaceholderKey(account) {
		t.Fatal("an account with an empty key should be left out")
	}
	warnings := placeholderWarnings([]pool.Account{account})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "is not set in .env") || !strings.Contains(warnings[0], "agentrun_3") {
		t.Errorf("warnings = %v, want one saying AGENTRUN_KEY_3 is not set", warnings)
	}
	if err := errNoAccountKeys([]pool.Account{account}); !strings.Contains(err.Error(), "no account has an API key") {
		t.Errorf("error = %v, want the one-line no-keys message", err)
	}
}
