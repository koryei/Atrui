package connect

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// answering starts a stand-in provider that replies with one fixed status and
// records what it was asked.
func answering(t *testing.T, status int) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestAGoodKeyIsAccepted(t *testing.T) {
	srv, seen := answering(t, http.StatusOK)

	err := Validate(context.Background(), Gateway, srv.URL+"/v1", "sk-good")

	if err != nil {
		t.Fatalf("err = %v, want the key accepted", err)
	}
	if len(*seen) != 1 || (*seen)[0].URL.Path != "/v1/models" || (*seen)[0].Header.Get("Authorization") != "Bearer sk-good" {
		t.Errorf("request = %+v, want GET /v1/models with the key as a bearer token", *seen)
	}
}

func TestAWrongKeyGetsAPlainEnglishAnswer(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv, _ := answering(t, status)

		err := Validate(context.Background(), Gateway, srv.URL, "sk-bad")

		if !errors.Is(err, ErrKeyRejected) || !strings.Contains(err.Error(), "Copy the key again") {
			t.Errorf("status %d: err = %v, want a rejected-key message that says what to do", status, err)
		}
	}
}

func TestAnAgentRunKeyIsCheckedAgainstAnAgentThatDoesNotExist(t *testing.T) {
	srv, seen := answering(t, http.StatusNotFound)

	err := Validate(context.Background(), AgentRun, srv.URL, "ar_live_x")

	if err != nil {
		t.Fatalf("err = %v: a valid key gets 'not found' for an unknown agent and must be accepted", err)
	}
	if got := (*seen)[0].URL.Path; got != "/v2/agents/atrui-key-check" {
		t.Errorf("path = %q, want the /v2 agent lookup", got)
	}
}

func TestAnUnreachableAddressIsExplained(t *testing.T) {
	srv, _ := answering(t, http.StatusOK)
	address := srv.URL
	srv.Close()

	err := Validate(context.Background(), Gateway, address, "sk-x")

	if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "Check the address") {
		t.Errorf("err = %v, want an unreachable message that says what to check", err)
	}
}

func TestBadInputIsRefusedBeforeAnyRequest(t *testing.T) {
	cases := map[string][2]string{
		"empty key":      {"https://example.com/v1", ""},
		"key with space": {"https://example.com/v1", "sk a"},
		"not an address": {"example.com", "sk-x"},
		"password in it": {"https://user:pw@example.com", "sk-x"},
	}
	for name, c := range cases {
		if err := Validate(context.Background(), Gateway, c[0], c[1]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A key must never follow a redirect to another address.
func TestAKeyIsNeverSentToARedirectTarget(t *testing.T) {
	other, seen := answering(t, http.StatusOK)
	redirector := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	t.Cleanup(redirector.Close)

	err := Validate(context.Background(), Gateway, redirector.URL, "sk-secret")

	if err == nil {
		t.Error("a redirect was treated as success")
	}
	if len(*seen) != 0 {
		t.Errorf("the redirect target was contacted %d time(s), with the key", len(*seen))
	}
}

func TestKeylessLoopbackOllamaIsValidatedAndSavedWithoutAuthorization(t *testing.T) {
	srv, seen := answering(t, http.StatusOK)

	if err := Validate(context.Background(), Gateway, srv.URL+"/v1", ""); err != nil {
		t.Fatalf("Validate keyless loopback = %v, want nil", err)
	}
	if len(*seen) != 1 || (*seen)[0].Header.Get("Authorization") != "" {
		t.Errorf("request headers = %+v, want no Authorization header", (*seen)[0].Header)
	}
	if err := Validate(context.Background(), Gateway, "https://api.example.com/v1", ""); err == nil {
		t.Error("Validate empty key on remote https host succeeded, want error")
	}

	dir := t.TempDir()
	saved, err := Save(dir, Connection{Kind: Gateway, Address: "http://127.0.0.1:11434/v1", Model: "qwen2.5-coder"})
	if err != nil {
		t.Fatalf("Save keyless loopback = %v", err)
	}
	if len(saved.Accounts) != 1 || saved.EnvFile != "" {
		t.Errorf("saved = %+v, want 1 account and no .env file", saved)
	}
	accounts := loadRoster(t, dir).ListAccounts()
	if len(accounts) != 1 || accounts[0].APIKeyEnv != "" || accounts[0].BaseURL != "http://127.0.0.1:11434/v1" {
		t.Errorf("accounts = %+v", accounts)
	}
	if !Configured(dir) {
		t.Error("Configured = false for keyless loopback gateway")
	}
}
