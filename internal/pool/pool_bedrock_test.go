package pool

import (
	"strings"
	"testing"
)

const bedrockRoster = `
accounts:
  - id: bedrock_1
    provider_type: bedrock
    base_url: "https://bedrock-runtime.${AWS_REGION}.amazonaws.com"
    api_key_env: AWS_ACCESS_KEY_ID
    secret_key_env: AWS_SECRET_ACCESS_KEY
    session_token_env: AWS_SESSION_TOKEN
    tier: tier1_particle
    model: amazon.nova-lite-v1:0
    prices: {input_per_mtok: 0.06, output_per_mtok: 0.24}
    daily_budget_usd: 5
    total_budget_usd: 50
`

func TestBedrockAccountKeepsItsCredentialNames(t *testing.T) {
	file, err := parseRoster([]byte(bedrockRoster))
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(file.Accounts))
	}
	a := file.Accounts[0]
	if a.ProviderType != ProviderBedrock {
		t.Errorf("provider = %q, want %q", a.ProviderType, ProviderBedrock)
	}
	if a.APIKeyEnv != "AWS_ACCESS_KEY_ID" || a.SecretKeyEnv != "AWS_SECRET_ACCESS_KEY" || a.SessionTokenEnv != "AWS_SESSION_TOKEN" {
		t.Errorf("credential names = %q/%q/%q, want the AWS ones", a.APIKeyEnv, a.SecretKeyEnv, a.SessionTokenEnv)
	}
	if got := a.Tiers[TierVolume].Model; got != "amazon.nova-lite-v1:0" {
		t.Errorf("model = %q, want amazon.nova-lite-v1:0", got)
	}
}

func TestBedrockSecretNamesAreOptional(t *testing.T) {
	// A Bedrock API key is one bearer token: no secret key, no session token.
	yaml := strings.Replace(strings.Replace(bedrockRoster, "    secret_key_env: AWS_SECRET_ACCESS_KEY\n", "", 1), "    session_token_env: AWS_SESSION_TOKEN\n", "", 1)
	file, err := parseRoster([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if a := file.Accounts[0]; a.SecretKeyEnv != "" || a.SessionTokenEnv != "" {
		t.Errorf("got %q/%q, want empty", a.SecretKeyEnv, a.SessionTokenEnv)
	}
}

func TestSecretNamesAreOnlyForBedrock(t *testing.T) {
	yaml := strings.Replace(bedrockRoster, "provider_type: bedrock", "provider_type: openai_compatible", 1)
	if _, err := parseRoster([]byte(yaml)); err == nil || !strings.Contains(err.Error(), "only for") {
		t.Fatalf("err = %v, want a complaint that secret_key_env is only for bedrock", err)
	}
}

func TestSecretNameMustBeAName(t *testing.T) {
	yaml := strings.Replace(bedrockRoster, "secret_key_env: AWS_SECRET_ACCESS_KEY", "secret_key_env: wJalrXUtnFEMI/K7MDENG", 1)
	if _, err := parseRoster([]byte(yaml)); err == nil || !strings.Contains(err.Error(), "secret_key_env") {
		t.Fatalf("err = %v, want a complaint about secret_key_env", err)
	}
}
