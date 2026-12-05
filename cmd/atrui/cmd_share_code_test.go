package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/relay"
)

var shownCode = regexp.MustCompile(`Code ready: (\d{3} \d{3})`)

// setUpRelay starts a relay and tells the project folder to use it.
func setUpRelay(t *testing.T, dir string, opts relay.Options) (url string) {
	t.Helper()
	srv := httptest.NewServer(relay.NewServer(opts))
	t.Cleanup(srv.Close)
	cfg := relayConfig{URL: srv.URL, Secret: relay.NewSecret(), Key: opts.RegisterKey}
	if err := saveRelayConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	return srv.URL
}

func TestShareCodeGivesSixDigitsThatOpenTheDashboard(t *testing.T) {
	dir := t.TempDir()
	url := setUpRelay(t, dir, relay.Options{})

	out, code := runShareCmd(t, dir, "--code", "--collaborator", "--label", "Sam")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	match := shownCode.FindStringSubmatch(out)
	if match == nil {
		t.Fatalf("no code in:\n%s", out)
	}
	for _, want := range []string{"look + add goals", "works once", "atrui share --revoke", "atrui relay"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output never said %q:\n%s", want, out)
		}
	}

	body, _ := json.Marshal(map[string]string{"code": match[1]})
	resp, err := http.Post(url+"/pair/redeem", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply struct{ URL string }
	json.NewDecoder(resp.Body).Decode(&reply)
	if resp.StatusCode != 200 || !strings.Contains(reply.URL, "?token=") {
		t.Fatalf("typing the code gave %d %q, want an address with the invite", resp.StatusCode, reply.URL)
	}
}

func TestShareCodeNeedsTheRelayFirst(t *testing.T) {
	out, code := runShareCmd(t, t.TempDir(), "--code")
	if code == 0 || !strings.Contains(out, "atrui relay") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestShareCodeLeavesNoInviteBehindWhenTheRelayRefuses(t *testing.T) {
	dir := t.TempDir()
	setUpRelay(t, dir, relay.Options{RegisterKey: "let-me-in"})
	cfg, _ := loadRelayConfig(dir)
	cfg.Key = "wrong"
	saveRelayConfig(dir, cfg)
	t.Setenv("ATRUI_RELAY_KEY", "")

	out, code := runShareCmd(t, dir, "--code")
	if code == 0 || !strings.Contains(out, "relay key") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if list, _ := runShareCmd(t, dir, "--list"); !strings.Contains(list, "No invites yet") {
		t.Fatalf("a working invite was left behind:\n%s", list)
	}
}
