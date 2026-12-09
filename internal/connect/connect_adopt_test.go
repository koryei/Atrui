package connect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/pool"
)

func writeEnvFile(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetectFindsEveryKnownKeyInDotEnv(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "AGENTRUN_KEY_2=ar_live_b\nAGENTRUN_KEY_1=ar_live_a\nAGENTRUN_KEY_3=REPLACE_WITH_AGENTRUN_KEY_3\n"+
		"OPENAI_API_KEY=sk-test\nANTHROPIC_API_KEY=\nDEEPSEEK_API_KEY=ds-test\nUNRELATED=1\n")

	found := Detect(dir)

	names := map[Kind]Found{}
	for _, f := range found {
		names[f.Kind] = f
	}
	if len(found) != 3 {
		t.Fatalf("found %d providers, want 3: %+v", len(found), found)
	}
	if got := names[AgentRun].Vars; len(got) != 2 || got[0] != "AGENTRUN_KEY_1" || got[1] != "AGENTRUN_KEY_2" {
		t.Errorf("AgentRun vars = %v, want the two real keys in order", got)
	}
	if _, ok := names[ClaudeKey]; ok {
		t.Error("an empty ANTHROPIC_API_KEY counted as a key")
	}
	if names[OpenAIKey].Keys[0] != "sk-test" {
		t.Error("the key value was not carried along for validation")
	}
}

func TestDetectFindsNothingWithoutAFileOrWithOnlyPlaceholders(t *testing.T) {
	dir := t.TempDir()
	if got := Detect(dir); len(got) != 0 {
		t.Errorf("found %v in an empty folder", got)
	}
	writeEnvFile(t, dir, "AGENTRUN_KEY_1=REPLACE_WITH_AGENTRUN_KEY_1\n")
	if got := Detect(dir); len(got) != 0 {
		t.Errorf("a placeholder counted as a key: %v", got)
	}
}

func TestAdoptingKeysMakesAccountsThatPointAtThem(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "AGENTRUN_KEY_1=ar_live_a\nAGENTRUN_KEY_2=ar_live_b\nOPENAI_API_KEY=sk-test\n")

	for _, f := range Detect(dir) {
		if _, err := Adopt(dir, f); err != nil {
			t.Fatal(err)
		}
	}

	if got := len(loadRoster(t, dir).ListAccounts()); got != 3 {
		t.Errorf("the roster has %d accounts, want 3", got)
	}
	env := read(t, filepath.Join(dir, ".env"))
	if strings.Count(env, "ar_live_a") != 1 || strings.Count(env, "sk-test") != 1 {
		t.Errorf("a key was copied instead of left where it is:\n%s", env)
	}
	if !strings.Contains(env, "AGENTRUN_BASE_URL=") {
		t.Error("the AgentRun address was not filled in")
	}
	if !strings.Contains(read(t, filepath.Join(dir, ".gitignore")), ".env") {
		t.Error(".env is not ignored by git")
	}
	if !Configured(dir) {
		t.Error("the project does not count as set up after adopting its keys")
	}
}

func TestAdoptingTwiceAddsNothingTheSecondTime(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "AGENTRUN_KEY_1=ar_live_a\nOPENAI_API_KEY=sk-test\n")
	for round := 0; round < 2; round++ {
		for _, f := range Detect(dir) {
			saved, err := Adopt(dir, f)
			if err != nil {
				t.Fatal(err)
			}
			if round == 1 && len(saved.Accounts) != 0 {
				t.Errorf("round 2 added %v", saved.Accounts)
			}
		}
	}
	if got := len(loadRoster(t, dir).ListAccounts()); got != 2 {
		t.Errorf("the roster has %d accounts, want 2", got)
	}
}

func TestASubqKeyInDotEnvIsRecognised(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "SUBQ_API_KEY=sq-test\n")

	found := Detect(dir)
	if len(found) != 1 || found[0].Name != "Subq" {
		t.Fatalf("detected %v, want one Subq key", found)
	}
	if _, err := Adopt(dir, found[0]); err != nil {
		t.Fatal(err)
	}

	byID := map[string]pool.Account{}
	for _, a := range loadRoster(t, dir).ListAccounts() {
		byID[a.ID] = a
	}
	s, ok := byID["subq_1"]
	if !ok {
		t.Fatalf("no subq_1 account among %v", byID)
	}
	if s.BaseURL != "https://api.subq.ai/v1" || s.APIKeyEnv != "SUBQ_API_KEY" || s.ProviderType != pool.ProviderOpenAICompatible {
		t.Errorf("subq account is %q / %q / %q", s.BaseURL, s.APIKeyEnv, s.ProviderType)
	}
	if s.Tiers[pool.TierVolume].Model != "subq-savant-1.4" {
		t.Errorf("subq model is %q", s.Tiers[pool.TierVolume].Model)
	}
}

func TestAMistralKeyInDotEnvIsRecognisedAndAddedBesideAgentRun(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "AGENTRUN_KEY_1=ar_live_a\nMISTRAL_API_KEY=mk-test\n")

	for _, f := range Detect(dir) {
		if _, err := Adopt(dir, f); err != nil {
			t.Fatal(err)
		}
	}

	accounts := loadRoster(t, dir).ListAccounts()
	byID := map[string]pool.Account{}
	for _, a := range accounts {
		byID[a.ID] = a
	}
	m, ok := byID["mistral_1"]
	if !ok {
		t.Fatalf("no mistral_1 account among %v", accounts)
	}
	if m.BaseURL != "https://api.mistral.ai/v1" || m.APIKeyEnv != "MISTRAL_API_KEY" {
		t.Errorf("mistral account points at %q / %q", m.BaseURL, m.APIKeyEnv)
	}
	if byID["agentrun_1"].ProviderType != pool.ProviderAgentRun || m.ProviderType != pool.ProviderOpenAICompatible {
		t.Error("the two providers did not keep their own kinds in one roster")
	}
}

func TestAnAnthropicKeyInDotEnvAdoptsWithProviderAnthropic(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "ANTHROPIC_API_KEY=sk-ant-adopt\n")

	found := Detect(dir)
	if len(found) != 1 || found[0].Kind != ClaudeKey {
		t.Fatalf("detected %+v, want one ClaudeKey", found)
	}
	if _, err := Adopt(dir, found[0]); err != nil {
		t.Fatal(err)
	}
	accounts := loadRoster(t, dir).ListAccounts()
	if len(accounts) != 1 || accounts[0].ProviderType != pool.ProviderAnthropic {
		t.Fatalf("accounts = %+v, want ProviderAnthropic", accounts)
	}
	if accounts[0].Tiers[pool.TierBrain].Model != "claude-sonnet-4-6" {
		t.Errorf("model = %q, want claude-sonnet-4-6", accounts[0].Tiers[pool.TierBrain].Model)
	}
}
