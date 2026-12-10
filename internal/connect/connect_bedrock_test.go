package connect

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestBedrockIsSavedWithOneSetOfNamesPerAccount(t *testing.T) {
	dir := t.TempDir()

	saved, err := Save(dir, Connection{
		Kind: Bedrock, Keys: []string{"AKID"}, Secret: "SECRET", SessionToken: "TOKEN",
		Region: "eu-west-1", Model: "amazon.nova-lite-v1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Accounts) != 1 || saved.Accounts[0] != "bedrock_1" {
		t.Errorf("accounts = %v", saved.Accounts)
	}
	env := read(t, filepath.Join(dir, ".env"))
	for _, want := range []string{
		"BEDROCK_1_ACCESS_KEY_ID=AKID", "BEDROCK_1_SECRET_ACCESS_KEY=SECRET",
		"BEDROCK_1_SESSION_TOKEN=TOKEN", "BEDROCK_1_REGION=eu-west-1",
	} {
		if !strings.Contains(env, want) {
			t.Errorf(".env lacks %q:\n%s", want, env)
		}
	}
	roster := loadRoster(t, dir)
	accounts := roster.ListAccounts()
	if len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
	a := accounts[0]
	if a.ProviderType != "bedrock" || a.APIKeyEnv != "BEDROCK_1_ACCESS_KEY_ID" ||
		a.SecretKeyEnv != "BEDROCK_1_SECRET_ACCESS_KEY" || a.SessionTokenEnv != "BEDROCK_1_SESSION_TOKEN" {
		t.Errorf("account = %+v", a)
	}
	if a.BaseURL != "https://bedrock-runtime.${BEDROCK_1_REGION}.amazonaws.com" {
		t.Errorf("base_url = %q", a.BaseURL)
	}
}

func TestBedrockApiKeyNeedsNoSecret(t *testing.T) {
	dir := t.TempDir()
	if _, err := Save(dir, Connection{Kind: Bedrock, Keys: []string{"bedrock-api-key"}}); err != nil {
		t.Fatal(err)
	}
	env := read(t, filepath.Join(dir, ".env"))
	if strings.Contains(env, "SECRET_ACCESS_KEY") || strings.Contains(env, "SESSION_TOKEN") {
		t.Errorf(".env = %s, want no secret for a bearer key", env)
	}
	if a := loadRoster(t, dir).ListAccounts()[0]; a.SecretKeyEnv != "" {
		t.Errorf("secret_key_env = %q, want empty", a.SecretKeyEnv)
	}
}

func TestBedrockCredentialCheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   error
	}{
		{"a refused model still means the credential is good", http.StatusBadRequest, nil},
		{"not found means the credential is good", http.StatusNotFound, nil},
		{"rate limited means it was recognised", http.StatusTooManyRequests, nil},
		{"a bad credential is refused", http.StatusForbidden, ErrKeyRejected},
		{"a server error is an outage", http.StatusBadGateway, ErrUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, seen := answering(t, tc.status)
			err := ValidateConnection(context.Background(), Connection{
				Kind: Bedrock, Address: srv.URL, Region: "us-east-1",
				Keys: []string{"AKID"}, Secret: "SECRET", SessionToken: "TOKEN",
			})
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			req := (*seen)[0]
			if req.URL.Path != "/model/atrui-key-check/converse" {
				t.Errorf("path = %q", req.URL.Path)
			}
			auth := req.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKID/") || !strings.Contains(auth, "x-amz-security-token") {
				t.Errorf("authorization = %q, want a signed request including the session token", auth)
			}
			if req.Header.Get("x-amz-security-token") != "TOKEN" {
				t.Errorf("session token header = %q", req.Header.Get("x-amz-security-token"))
			}
		})
	}
}

func TestBedrockApiKeyIsCheckedAsABearerToken(t *testing.T) {
	srv, seen := answering(t, http.StatusBadRequest)
	err := ValidateConnection(context.Background(), Connection{Kind: Bedrock, Address: srv.URL, Keys: []string{"my-api-key"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := (*seen)[0].Header.Get("Authorization"); got != "Bearer my-api-key" {
		t.Errorf("authorization = %q", got)
	}
}

func TestBedrockRefusesAnImpossibleRegion(t *testing.T) {
	err := ValidateConnection(context.Background(), Connection{Kind: Bedrock, Keys: []string{"AKID"}, Region: "us east 1"})
	if err == nil || !strings.Contains(err.Error(), "region") {
		t.Errorf("err = %v, want a region complaint", err)
	}
}
