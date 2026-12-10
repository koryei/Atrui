package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// testAccountsYAML has a cheap one-tier account and a two-tier account. Prices
// are round numbers: $1 per million prompt tokens is 1 micro-dollar per token.
const testAccountsYAML = `
accounts:
  - id: vibe_1
    provider_type: openai_compatible
    base_url: "${VIBE_BASE_URL}"
    api_key_env: VIBE_API_KEY
    tier: tier1_particle
    model: "${VIBE_MODEL}"
    prices: { input_per_mtok: 1, output_per_mtok: 2 }
    priority: 1
    max_concurrent: 2
    daily_budget_usd: 0.05
    total_budget_usd: 1
  - id: agentrun_1
    provider_type: openai_compatible
    base_url: "${AGENTRUN_BASE_URL}"
    api_key_env: AGENTRUN_API_KEY_1
    tiers:
      tier1_particle: { model: volume-model, prices: { input_per_mtok: 1, output_per_mtok: 2 } }
      tier2_openai:  { model: brain-model,  prices: { input_per_mtok: 5, output_per_mtok: 10 } }
    priority: 2
    max_concurrent: 3
    daily_budget_usd: 0.20
    total_budget_usd: 2
`

func loadTestAccounts(t *testing.T) pool.Pool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seats.yaml")
	must(t, os.WriteFile(path, []byte(testAccountsYAML), 0o644))
	p, err := pool.Load(path)
	must(t, err)
	t.Cleanup(func() { p.Close() })
	return p
}

func setAccountEnv(t *testing.T) {
	t.Helper()
	t.Setenv("VIBE_BASE_URL", "https://vibe.example.test/v1")
	t.Setenv("VIBE_MODEL", "cheap-1")
	t.Setenv("VIBE_API_KEY", "key-vibe")
	t.Setenv("AGENTRUN_BASE_URL", "https://agentrun.example.test/v1")
	t.Setenv("AGENTRUN_API_KEY_1", "key-agentrun")
}

func TestExpandEnvFillsPlaceholdersAndNamesWhatIsMissing(t *testing.T) {
	t.Setenv("HOST_FOR_TEST", "api.example.test")
	t.Setenv("EMPTY_FOR_TEST", "")
	if got, err := expandEnv("https://${HOST_FOR_TEST}/v1"); err != nil || got != "https://api.example.test/v1" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := expandEnv("no placeholders"); err != nil || got != "no placeholders" {
		t.Errorf("got %q, %v", got, err)
	}
	_, err := expandEnv("${HOST_FOR_TEST}/${EMPTY_FOR_TEST}/${NEVER_SET_FOR_TEST}")
	if err == nil || !strings.Contains(err.Error(), "EMPTY_FOR_TEST") || !strings.Contains(err.Error(), "NEVER_SET_FOR_TEST") {
		t.Errorf("err = %v, want both missing names", err)
	}
}

func TestCredentialsComeFromTheEnvironmentPerTier(t *testing.T) {
	setAccountEnv(t)
	accounts := loadTestAccounts(t).ListAccounts()

	creds, err := credentialsFor(accounts[1], pool.TierBrain)
	if err != nil {
		t.Fatal(err)
	}
	if creds.Endpoint != "https://agentrun.example.test/v1" || creds.Model != "brain-model" || creds.APIKey != "key-agentrun" {
		t.Errorf("credentials = %+v", creds)
	}
	if vibe, _ := credentialsFor(accounts[0], pool.TierVolume); vibe.Model != "cheap-1" {
		t.Errorf("model placeholder was not expanded: %+v", vibe)
	}
	if _, err := credentialsFor(accounts[0], pool.TierBrain); err == nil {
		t.Error("vibe_1 does not serve the brain tier")
	}
}

func TestStartupCheckListsEveryMissingSetting(t *testing.T) {
	accounts := loadTestAccounts(t).ListAccounts()
	for _, name := range []string{"VIBE_BASE_URL", "VIBE_MODEL", "VIBE_API_KEY", "AGENTRUN_BASE_URL", "AGENTRUN_API_KEY_1"} {
		t.Setenv(name, "")
	}

	err := checkAccountsReady(accounts)
	if err == nil || !strings.Contains(err.Error(), "vibe_1") || !strings.Contains(err.Error(), "agentrun_1") || !strings.Contains(err.Error(), ".env.example") {
		t.Fatalf("err = %v", err)
	}

	setAccountEnv(t)
	if err := checkAccountsReady(accounts); err != nil {
		t.Errorf("with everything set: %v", err)
	}
}

func TestAutoWorkersIsOnePerRequestSlotUpToTwentyFour(t *testing.T) {
	if got := autoWorkers(loadTestAccounts(t).ListAccounts()); got != 5 {
		t.Errorf("workers = %d, want 2 + 3 slots", got)
	}
	// The shipped roster has 30 slots (10 accounts x 3): the burst is capped at 24.
	shipped, err := pool.Load("../../swarm/seats.yaml")
	must(t, err)
	defer shipped.Close()
	if got := autoWorkers(shipped.ListAccounts()); got != 24 {
		t.Errorf("workers with the shipped roster = %d, want 24", got)
	}
	if got := autoWorkers(nil); got != 2 {
		t.Errorf("without accounts, workers = %d, want 2", got)
	}
}

func TestMeterChargesTheLedgerAndMapsBudgetErrors(t *testing.T) {
	p := loadTestAccounts(t)
	meter := ledgerMeter{ledger: p, accountID: "vibe_1", ticketID: "T-1", tier: pool.TierVolume}

	reservation, err := meter.Reserve(10000, 0) // worst case $0.01
	if err != nil {
		t.Fatal(err)
	}
	cost, err := reservation.Settle(harness.Usage{PromptTokens: 10000, CachedTokens: 0, CompletionTokens: 100})
	if err != nil || cost != 0.0102 {
		t.Fatalf("cost %v, err %v; want 0.0102", cost, err)
	}
	if spent := p.ListAccounts()[0].SpentTodayUSD; spent != 0.0102 {
		t.Errorf("the ledger recorded %v", spent)
	}

	// The daily ceiling is $0.05: fill it, then the meter must say "exhausted".
	for i := 0; i < 4; i++ {
		meter.Reserve(10000, 0)
	}
	if _, err := meter.Reserve(10000, 0); !errors.Is(err, harness.ErrBudgetExhausted) {
		t.Errorf("err = %v, want harness.ErrBudgetExhausted", err)
	}
}

func TestBedrockCredentialsIncludeTheSecretAndSessionToken(t *testing.T) {
	const yaml = `
accounts:
  - id: bedrock_1
    provider_type: bedrock
    base_url: "https://bedrock-runtime.${BEDROCK_1_REGION}.amazonaws.com"
    api_key_env: BEDROCK_1_ACCESS_KEY_ID
    secret_key_env: BEDROCK_1_SECRET_ACCESS_KEY
    session_token_env: BEDROCK_1_SESSION_TOKEN
    tier: tier1_particle
    model: amazon.nova-lite-v1:0
    prices: { input_per_mtok: 0.3, output_per_mtok: 1.2 }
    daily_budget_usd: 5
    total_budget_usd: 50
`
	path := filepath.Join(t.TempDir(), "seats.yaml")
	must(t, os.WriteFile(path, []byte(yaml), 0o644))
	p, err := pool.Load(path)
	must(t, err)
	defer p.Close()

	t.Setenv("BEDROCK_1_REGION", "eu-west-1")
	t.Setenv("BEDROCK_1_ACCESS_KEY_ID", "AKID")
	t.Setenv("BEDROCK_1_SECRET_ACCESS_KEY", "SECRET")
	t.Setenv("BEDROCK_1_SESSION_TOKEN", "TOKEN")

	creds, err := credentialsFor(p.ListAccounts()[0], pool.TierVolume)
	must(t, err)
	if creds.Endpoint != "https://bedrock-runtime.eu-west-1.amazonaws.com" ||
		creds.APIKey != "AKID" || creds.SecretKey != "SECRET" || creds.SessionToken != "TOKEN" ||
		creds.Model != "amazon.nova-lite-v1:0" {
		t.Errorf("credentials = %+v", creds)
	}
}

func TestKeylessLoopbackAccountPassesStartupChecks(t *testing.T) {
	const ollamaYAML = `
accounts:
  - id: ollama_1
    provider_type: openai_compatible
    base_url: "http://127.0.0.1:11434/v1"
    tier: tier1_particle
    model: qwen2.5-coder
    prices: { input_per_mtok: 1, output_per_mtok: 2 }
    daily_budget_usd: 1
    total_budget_usd: 10
`
	path := filepath.Join(t.TempDir(), "seats.yaml")
	must(t, os.WriteFile(path, []byte(ollamaYAML), 0o644))
	p, err := pool.Load(path)
	must(t, err)
	defer p.Close()

	accounts := p.ListAccounts()
	if len(accounts) != 1 {
		t.Fatalf("accounts = %+v", accounts)
	}
	if hasPlaceholderKey(accounts[0]) {
		t.Error("hasPlaceholderKey = true for keyless loopback account, want false")
	}
	if err := checkAccountsReady(accounts); err != nil {
		t.Errorf("checkAccountsReady = %v, want nil", err)
	}
	creds, err := credentialsFor(accounts[0], pool.TierVolume)
	if err != nil {
		t.Fatalf("credentialsFor = %v", err)
	}
	if creds.Endpoint != "http://127.0.0.1:11434/v1" || creds.Model != "qwen2.5-coder" || creds.APIKey != "" {
		t.Errorf("creds = %+v", creds)
	}
}
