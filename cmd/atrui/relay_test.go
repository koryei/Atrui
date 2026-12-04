package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/relay"
	"github.com/koryei/atrui/internal/share"
	"github.com/koryei/atrui/internal/web"
)

type emptyStatus struct{}

func (emptyStatus) Status(context.Context) (web.Status, error) { return web.Status{}, nil }

// refusesViewers has actions, but a look-only visitor is turned away before any
// of them runs, so the embedded value is never called.
type refusesViewers struct{ web.Actions }

// A real dashboard, a real relay and the real tunnel, with a stranger on the
// far side. The stranger must need an invite even though the tunnel runs on the
// same computer as the dashboard.
func TestRelayedVisitorsNeedAnInviteAndStayInTheirFolder(t *testing.T) {
	dir := t.TempDir()
	book, err := share.Open(filepath.Join(dir, stateDirName, invitesFile))
	if err != nil {
		t.Fatal(err)
	}
	_, viewerToken, err := book.Create(share.Viewer, "Sam", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dash, err := web.StartServerWith(ctx, "127.0.0.1:0", emptyStatus{}, web.Options{Access: inviteAccess{book}, Actions: refusesViewers{}})
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(relay.NewServer(relay.Options{}))
	defer relaySrv.Close()

	secret := relay.NewSecret()
	ready := make(chan string, 1)
	go relay.Connect(ctx, relay.Config{URL: relaySrv.URL, Secret: secret, Upstream: "http://" + dash.Addr(),
		OnReady: func(a string) { ready <- a }})
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the tunnel never came up")
	}

	room := "/r/" + relay.RoomID(secret)
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	fetch := func(path string) (*http.Response, string) {
		resp, err := browser.Get(relaySrv.URL + room + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}

	// No invite: refused, although the request really came from this computer.
	if resp, _ := fetch("/api/status"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a relayed visitor without an invite got %d, want 401", resp.StatusCode)
	}
	// The invite link works, and its cookie and redirect stay inside the folder.
	resp, _ := fetch("/?token=" + viewerToken)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != room+"/" {
		t.Errorf("invite link: %d, redirect to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if cookie := resp.Header.Get("Set-Cookie"); !strings.Contains(cookie, "Path="+room+"/") {
		t.Errorf("the invite cookie %q is not limited to this room", cookie)
	}
	// With the invite a visitor can look...
	req, _ := http.NewRequest("GET", relaySrv.URL+room+"/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+viewerToken)
	if got, err := browser.Do(req); err != nil || got.StatusCode != http.StatusOK {
		t.Errorf("a visitor with an invite could not look: %v %v", got, err)
	}
	// ...but a look-only invite does not let them act as the owner.
	post, _ := http.NewRequest("POST", relaySrv.URL+room+"/api/goals", strings.NewReader(`{"text":"x"}`))
	post.Header.Set("Authorization", "Bearer "+viewerToken)
	post.Header.Set("Content-Type", "application/json")
	if got, err := browser.Do(post); err != nil || got.StatusCode != http.StatusForbidden {
		t.Errorf("a look-only visitor adding a goal: %v %v", got, err)
	}
}

func TestRelaySettingsAreKeptPrivateAndKeepTheKeyWhenTheUrlChanges(t *testing.T) {
	dir := t.TempDir()
	first, err := relaySettings(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.URL != defaultRelayURL || len(first.Secret) < 32 {
		t.Fatalf("first settings: %+v", first)
	}
	if info, err := os.Stat(relayConfigPath(dir)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key file must be readable by its owner only: %v %v", info, err)
	}

	first.Address = "https://old/r/x/"
	if err := saveRelayConfig(dir, first); err != nil {
		t.Fatal(err)
	}
	second, _ := relaySettings(dir, "https://mine.example", "")
	if second.Secret != first.Secret {
		t.Error("changing the relay must not change the room key")
	}
	if second.Address != "" {
		t.Error("the old relay's address must be forgotten")
	}
}

func TestShareAlsoPrintsTheLinkThatWorksThroughTheRelay(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := relaySettings(dir, "", "")
	cfg.Address = "https://app.atrui.tech/r/abc/"
	if err := saveRelayConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	out, code := runShareCmd(t, dir, "--host", "box")
	if code != 0 || !strings.Contains(out, "https://app.atrui.tech/r/abc/?token=") {
		t.Errorf("exit %d, no relay link in:\n%s", code, out)
	}
}

func TestRelayAsksForARunningDashboard(t *testing.T) {
	var out, errOut strings.Builder
	code := run([]string{"relay", "--dir", t.TempDir()}, &out, &errOut)
	if code == 0 || !strings.Contains(errOut.String(), "not running") {
		t.Errorf("exit %d: %s", code, errOut.String())
	}
}
