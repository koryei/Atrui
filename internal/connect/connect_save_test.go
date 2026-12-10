package connect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/pool"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// loadRoster proves the file Save wrote is one the real program accepts.
func loadRoster(t *testing.T, dir string) pool.Pool {
	t.Helper()
	p, err := pool.Load(filepath.Join(dir, rosterFile))
	if err != nil {
		t.Fatalf("the saved roster is not valid: %v", err)
	}
	return p
}

func TestConnectingAgentRunKeysMakesOneAccountEach(t *testing.T) {
	dir := t.TempDir()

	saved, err := Save(dir, Connection{Kind: AgentRun, Keys: []string{"ar_live_1", "ar_live_2"}})

	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Accounts) != 2 || saved.Accounts[0] != "agentrun_1" || saved.Accounts[1] != "agentrun_2" {
		t.Errorf("accounts = %v", saved.Accounts)
	}
	env := read(t, filepath.Join(dir, ".env"))
	for _, want := range []string{"AGENTRUN_KEY_1=ar_live_1", "AGENTRUN_KEY_2=ar_live_2", "AGENTRUN_BASE_URL=https://api.agentrun.ai/v2"} {
		if !strings.Contains(env, want) {
			t.Errorf(".env lacks %q:\n%s", want, env)
		}
	}
	if info, _ := os.Stat(filepath.Join(dir, ".env")); info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v, want 0600 because it holds keys", info.Mode().Perm())
	}
	if !strings.Contains(read(t, filepath.Join(dir, ".gitignore")), ".env") {
		t.Error(".env was not added to .gitignore")
	}
	if got := len(loadRoster(t, dir).ListAccounts()); got != 2 {
		t.Errorf("the roster has %d accounts, want 2", got)
	}
}

// Connecting again adds accounts; it must not replace a key that already works.
func TestConnectingAgainKeepsTheKeysThatAlreadyWork(t *testing.T) {
	dir := t.TempDir()
	if _, err := Save(dir, Connection{Kind: AgentRun, Keys: []string{"ar_live_first"}}); err != nil {
		t.Fatal(err)
	}

	saved, err := Save(dir, Connection{Kind: AgentRun, Keys: []string{"ar_live_second"}})

	if err != nil {
		t.Fatal(err)
	}
	env := read(t, filepath.Join(dir, ".env"))
	if !strings.Contains(env, "AGENTRUN_KEY_1=ar_live_first") || !strings.Contains(env, "AGENTRUN_KEY_2=ar_live_second") {
		t.Errorf(".env = %s, want both keys", env)
	}
	if len(saved.Accounts) != 1 || saved.Accounts[0] != "agentrun_2" {
		t.Errorf("accounts = %v, want only the new agentrun_2", saved.Accounts)
	}
}

// The shipped roster already lists ten AgentRun accounts with placeholder keys;
// connecting must fill the keys in and not list the accounts twice.
func TestAShippedRosterOnlyNeedsItsKeysFilledIn(t *testing.T) {
	dir := t.TempDir()
	shipped, err := os.ReadFile("../../swarm/seats.yaml")
	if err != nil {
		t.Fatal(err)
	}
	must(t, os.MkdirAll(filepath.Join(dir, "swarm"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, rosterFile), shipped, 0o644))
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("# my keys\nAGENTRUN_KEY_1=REPLACE_WITH_AGENTRUN_KEY_1\n"), 0o600))

	saved, err := Save(dir, Connection{Kind: AgentRun, Keys: []string{"ar_live_real"}})

	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Accounts) != 0 {
		t.Errorf("accounts added = %v, want none: agentrun_1 is already listed", saved.Accounts)
	}
	env := read(t, filepath.Join(dir, ".env"))
	if !strings.Contains(env, "# my keys") || !strings.Contains(env, "AGENTRUN_KEY_1=ar_live_real") || strings.Contains(env, "REPLACE_WITH_AGENTRUN_KEY_1") {
		t.Errorf(".env = %s, want the comment kept and the placeholder replaced", env)
	}
	if !strings.Contains(read(t, filepath.Join(dir, rosterFile)), "# A \"seat\" is one AI subscription login") && !strings.Contains(read(t, filepath.Join(dir, rosterFile)), "Atrui seat roster") {
		t.Error("the comments of the existing roster were lost")
	}
	if !Configured(dir) {
		t.Error("Configured = false after a real key was saved")
	}
}

func TestAGatewayGetsOneAccountThatServesEveryKindOfWork(t *testing.T) {
	dir := t.TempDir()

	saved, err := Save(dir, Connection{Kind: Gateway, Keys: []string{"sk-or-1"}, Address: "https://openrouter.ai/api/v1/", Model: "deepseek/deepseek-chat", DailyBudgetUSD: 4})

	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Accounts) != 1 || saved.Accounts[0] != "gateway_1" || len(saved.Notes) == 0 {
		t.Errorf("saved = %+v, want gateway_1 and a note about estimated prices", saved)
	}
	accounts := loadRoster(t, dir).ListAccounts()
	if len(accounts) != 1 || accounts[0].DailyBudgetUSD != 4 || accounts[0].BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("accounts = %+v", accounts)
	}
	if len(accounts[0].Tiers) != 2 || accounts[0].Tiers[pool.TierBrain].Model != "deepseek/deepseek-chat" {
		t.Errorf("tiers = %+v, want both tiers on the chosen model", accounts[0].Tiers)
	}
	if !strings.Contains(read(t, filepath.Join(dir, ".env")), "GATEWAY_KEY_1=sk-or-1") {
		t.Error("the key was not saved to .env")
	}
}

func TestAnthropicKeySavesWithProviderAnthropicAndRealModel(t *testing.T) {
	dir := t.TempDir()

	saved, err := Save(dir, Connection{Kind: ClaudeKey, Keys: []string{"sk-ant-test-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Accounts) != 1 || saved.Accounts[0] != "claude_1" {
		t.Fatalf("saved = %+v", saved)
	}
	accounts := loadRoster(t, dir).ListAccounts()
	if len(accounts) != 1 {
		t.Fatalf("accounts = %+v", accounts)
	}
	a := accounts[0]
	if a.ProviderType != pool.ProviderAnthropic {
		t.Errorf("ProviderType = %q, want %q", a.ProviderType, pool.ProviderAnthropic)
	}
	if a.BaseURL != "https://api.anthropic.com/v1" {
		t.Errorf("BaseURL = %q", a.BaseURL)
	}
	if got := a.Tiers[pool.TierVolume].Model; got != "claude-sonnet-4-6" {
		t.Errorf("Model = %q, want claude-sonnet-4-6", got)
	}
	if !strings.Contains(read(t, filepath.Join(dir, ".env")), "CLAUDE_KEY_1=sk-ant-test-1") {
		t.Error("the key was not saved to .env")
	}
}

func TestSubscriptionsAddSeatsAndNoKey(t *testing.T) {
	dir := t.TempDir()

	saved, err := Save(dir, Connection{Kind: OpenAISubscription, Seats: 2})

	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Seats) != 2 || saved.Seats[0] != "codex-1" || saved.EnvFile != "" {
		t.Errorf("saved = %+v, want codex-1 and codex-2 and no .env", saved)
	}
	if got := len(loadRoster(t, dir).ListSeats()); got != 2 {
		t.Errorf("roster has %d seats, want 2", got)
	}
	if Configured(dir) {
		t.Error("Configured = true although no seat has signed in yet")
	}
}

func TestBadConnectionsAreRefusedWithoutWritingAnything(t *testing.T) {
	dir := t.TempDir()

	for name, c := range map[string]Connection{
		"no keys":            {Kind: AgentRun},
		"two gateway keys":   {Kind: Gateway, Keys: []string{"a", "b"}, Address: "https://x.example/v1", Model: "m"},
		"gateway no model":   {Kind: Gateway, Keys: []string{"a"}, Address: "https://x.example/v1"},
		"gateway no address": {Kind: Gateway, Keys: []string{"a"}, Model: "m"},
	} {
		if _, err := Save(dir, c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		t.Error("a refused connection still wrote .env")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A .env file is one setting per line, so a value carrying a line break would
// end its line early and write whatever follows as further settings: a mistyped
// key could replace another one, or point Atrui at another address. Such a value
// is refused, and the file is left exactly as it was.
func TestASettingValueWithALineBreakIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("OPENAI_API_KEY=sk-keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"sk-test\nOPENAI_API_KEY=sk-taken",
		"sk-test\rOPENAI_API_KEY=sk-taken",
	} {
		err := setEnv(path, map[string]string{"MISTRAL_API_KEY": bad}, []string{"MISTRAL_API_KEY"})
		if err == nil {
			t.Fatalf("a value with a line break was written: %q", bad)
		}
		if !strings.Contains(err.Error(), "one line") {
			t.Errorf("error = %v, want it to say the value must be one line", err)
		}
	}
	if got := read(t, path); got != "OPENAI_API_KEY=sk-keep\n" {
		t.Errorf("the file changed: %q", got)
	}
	// The name is a name, not a line of its own either.
	if err := setEnv(path, map[string]string{"A=B": "x"}, []string{"A=B"}); err == nil {
		t.Error("a name with an = in it was accepted")
	}
	if err := setEnv(path, map[string]string{"A B": "x"}, []string{"A B"}); err == nil {
		t.Error("a name with a space in it was accepted")
	}
	// A normal name and value still go in, so the check does not stand in the
	// way of the everyday case.
	if err := setEnv(path, map[string]string{"MISTRAL_API_KEY": "mk-test"}, []string{"MISTRAL_API_KEY"}); err != nil {
		t.Fatalf("an ordinary value was refused: %v", err)
	}
	if got := read(t, path); !strings.Contains(got, "MISTRAL_API_KEY=mk-test\n") {
		t.Errorf("the value was not written: %q", got)
	}
}

func TestAVibeSubscriptionAddsAVibeSeat(t *testing.T) {
	dir := t.TempDir()

	saved, err := Save(dir, Connection{Kind: VibeSubscription, Seats: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Seats) != 1 || saved.Seats[0] != "vibe-1" {
		t.Errorf("saved = %+v, want vibe-1", saved)
	}
	seats := loadRoster(t, dir).ListSeats()
	if len(seats) != 1 || seats[0].Provider != pool.ProviderVibe || !strings.HasSuffix(seats[0].Home, "/.atrui/seats/vibe-1") {
		t.Errorf("seats = %+v", seats)
	}
}
