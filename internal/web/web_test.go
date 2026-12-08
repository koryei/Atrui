package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fakeProvider struct {
	status Status
	err    error
}

func (f fakeProvider) Status(context.Context) (Status, error) { return f.status, f.err }

func startTestServer(t *testing.T, p StatusProvider) Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServer(ctx, "127.0.0.1:0", p)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestStatusEndpointReturnsSnapshot(t *testing.T) {
	srv := startTestServer(t, fakeProvider{status: Status{
		Seats:   []SeatView{{ID: "dev-01", State: "cooldown", CooldownUntil: time.Now().Add(time.Minute)}},
		Tickets: []TicketView{{ID: "T-1", Title: "x", Status: "todo"}},
	}})

	resp, body := get(t, "http://"+srv.Addr()+"/api/status")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("bad JSON %q: %v", body, err)
	}
	if len(got.Seats) != 1 || got.Seats[0].ID != "dev-01" || got.GeneratedAt.IsZero() {
		t.Errorf("snapshot = %+v", got)
	}
}

func TestIndexPageIsServed(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	resp, body := get(t, "http://"+srv.Addr()+"/")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Atrui") {
		t.Errorf("status %d, body %.60q", resp.StatusCode, body)
	}
}

func TestDashboardIsReadOnly(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	for _, path := range []string{"/", "/api/status"} {
		resp, err := http.Post("http://"+srv.Addr()+path, "text/plain", strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", path, resp.StatusCode)
		}
	}
}

func TestProviderErrorDoesNotLeakDetails(t *testing.T) {
	srv := startTestServer(t, fakeProvider{err: errors.New("secret /home/path detail")})
	resp, body := get(t, "http://"+srv.Addr()+"/api/status")
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "secret") {
		t.Errorf("status %d, body %q", resp.StatusCode, body)
	}
}

func TestStartServerValidatesAndStops(t *testing.T) {
	if _, err := StartServer(context.Background(), "127.0.0.1:0", nil); err == nil {
		t.Error("nil provider should be rejected")
	}

	srv := startTestServer(t, fakeProvider{})
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get("http://" + srv.Addr() + "/"); err == nil {
		t.Error("server still answering after Shutdown")
	}
}

func TestTheAppIsDarkAndNeverUsesInnerHTML(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, page := get(t, "http://"+srv.Addr()+"/")

	for _, want := range []string{`content="dark"`, `type="module"`, `static/app.js`} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// Server data must only ever reach the page as text.
	if strings.Contains(page, "innerHTML") {
		t.Error("page uses innerHTML; server text could inject markup")
	}
	for _, name := range []string{"app.js", "dom.js"} {
		_, body := get(t, "http://"+srv.Addr()+"/static/"+name)
		if strings.Contains(body, "innerHTML") {
			t.Errorf("%s uses innerHTML; server text could inject markup", name)
		}
	}
}

func TestStatusJSONCarriesWorktreeAge(t *testing.T) {
	started := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	srv := startTestServer(t, fakeProvider{status: Status{
		Worktrees: []WorktreeView{{TicketID: "T-1", Branch: "atrui/T-1", CreatedAt: started}},
	}})

	_, body := get(t, "http://"+srv.Addr()+"/api/status")
	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Worktrees) != 1 || !got.Worktrees[0].CreatedAt.Equal(started) {
		t.Errorf("worktrees = %+v", got.Worktrees)
	}
}

// The dashboard must use the Obsidian Forge kit from BRAND_KIT.md, so the
// browser, the terminal and atrui.tech read as one product.
func TestTheDashboardUsesTheObsidianForgeKit(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, tokens := get(t, "http://"+srv.Addr()+"/static/tokens.css")
	for _, want := range []string{"#09090B", "#111114", "#222228", "#F59E0B", "#10B981", "#38BDF8", "#EF4444"} {
		if !strings.Contains(tokens, want) {
			t.Errorf("the tokens are missing %q", want)
		}
	}
	_, page := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{"Star this on GitHub", "Made by Aarav Banshiwala / Koryei", "koryei.tech", "aarav.wtf"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks the credit line part %q", want)
		}
	}
	for _, name := range []string{"tokens.css", "app.css"} {
		_, body := get(t, "http://"+srv.Addr()+"/static/"+name)
		for _, old := range []string{"#0f1115", "#e9b872", "#7fc79b"} {
			if strings.Contains(body, old) {
				t.Errorf("%s still carries the old colour %q", name, old)
			}
		}
		if strings.Contains(body, "box-shadow") || strings.Contains(body, "drop-shadow") || strings.Contains(body, "text-shadow") {
			t.Errorf("%s uses a shadow; use a 1px hairline", name)
		}
	}
	// Live numbers never jitter: the tabular rule covers every figure.
	if !strings.Contains(tokens, "--mono") {
		t.Error("the tokens have no monospace face for figures")
	}
	// Relative URLs keep the page working behind the relay's folder mode.
	_, app := get(t, "http://"+srv.Addr()+"/static/app.js")
	for _, body := range []string{page, app} {
		if strings.Contains(body, `"/api/`) || strings.Contains(body, `url("/fonts`) {
			t.Error("the app uses an absolute path; use a relative one")
		}
	}
}

func TestBrandFontsAreServedFromTheBinary(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	for _, name := range []string{"inter-latin.woff2", "jetbrains-mono-latin.woff2", "departure-mono.woff2"} {
		resp, body := get(t, "http://"+srv.Addr()+"/fonts/"+name)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "font/woff2" || len(body) < 10000 {
			t.Errorf("%s: status %d, type %q, %d bytes", name, resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
		}
	}
	if resp, _ := get(t, "http://"+srv.Addr()+"/fonts/..%2Fimpl_server.go"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a path outside the font folder answered %d", resp.StatusCode)
	}
}

func TestStaticModulesAreServedFromTheBinary(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})

	resp, body := get(t, "http://"+srv.Addr()+"/static/app.css")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") || body == "" {
		t.Fatalf("app.css: status %d, type %q, body %.40q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	// The same file is cheap the second time: the ETag matches and nothing is
	// sent again.
	req, _ := http.NewRequest("GET", "http://"+srv.Addr()+"/static/app.css", nil)
	req.Header.Set("If-None-Match", resp.Header.Get("ETag"))
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode != http.StatusNotModified {
		t.Errorf("second request: %d, want 304", again.StatusCode)
	}
}

// A module path may not climb out of the folder the modules live in.
func TestStaticRefusesPathsOutsideTheFolder(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})

	resp, _ := get(t, "http://"+srv.Addr()+"/static/..%2F..%2Fetc%2Fpasswd")

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("a traversal path answered %d, want 404", resp.StatusCode)
	}
}

// The page itself is never cached: it names the modules and changes with every
// release.
func TestIndexPageIsNotCached(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})

	resp, _ := get(t, "http://"+srv.Addr()+"/")

	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
}

// The design tokens and the primitives are part of the app, not a memory of
// them: every colour and class a view uses is defined in these two files.
func TestTheDesignTokensAndPrimitivesAreEmbedded(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})

	tokens, body := get(t, "http://"+srv.Addr()+"/static/tokens.css")
	if tokens.StatusCode != http.StatusOK || len(body) == 0 {
		t.Fatalf("tokens.css: %d, %d bytes", tokens.StatusCode, len(body))
	}
	for _, want := range []string{"--obsidian: #09090B", "--panel: #111114", "--hairline: #222228", "--text: #ECECEF", "--muted: #9B9BA6", "--dim: #858590", "--amber: #F59E0B", "--emerald: #10B981", "--cyan: #38BDF8", "--crimson: #EF4444"} {
		if !strings.Contains(body, want) {
			t.Errorf("tokens.css is missing %q", want)
		}
	}

	_, app := get(t, "http://"+srv.Addr()+"/static/app.css")
	for _, want := range []string{".panel", ".pill", ".pill--ok", ".pill--warn", ".pill--bad", ".pill--live", ".btn", ".btn--primary", ".btn--danger", ".field", ".rail", ".scroll", ".hairline", ".muted", ".dim", ".num", "prefers-reduced-motion", "pointer: coarse"} {
		if !strings.Contains(app, want) {
			t.Errorf("app.css is missing %q", want)
		}
	}
	if !strings.Contains(app, "font-variant-numeric: tabular-nums") {
		t.Error("app.css does not keep live numbers tabular")
	}
}

// The app streams the status and keeps a typed draft: a stream frame replaces
// the picture and nothing else.
func TestTheAppStreamsAndKeepsTheDraft(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	_, app := get(t, "http://"+srv.Addr()+"/static/app.js")
	_, apiModule := get(t, "http://"+srv.Addr()+"/static/api.js")
	_, st := get(t, "http://"+srv.Addr()+"/static/store.js")

	if !strings.Contains(apiModule, "EventSource") || !strings.Contains(apiModule, "10000") {
		t.Error("api.js does not stream with a backoff capped at 10s")
	}
	if !strings.Contains(app, "store.set({ status })") {
		t.Error("the stream callback writes more than the status")
	}
	_, composer := get(t, "http://"+srv.Addr()+"/static/views/composer.js")
	if !strings.Contains(composer, "draft") {
		t.Error("the composer does not keep its draft in the store")
	}
	if !strings.Contains(composer, "WeakMap") {
		t.Error("the composer does not keep its field between renders")
	}
	if !strings.Contains(st, "draft") {
		t.Error("the store has no draft")
	}
}

// moduleText reads one of the app's embedded modules as text.
func moduleText(t *testing.T, name string) string {
	t.Helper()
	data, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(data)
}

// appSource is every JavaScript module the app is made of, joined: the shell
// and the views. It is what "the app does X" means in a Go test.
func appSource(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(moduleText(t, "app.js"))
	b.WriteString(moduleText(t, "store.js"))
	b.WriteString(moduleText(t, "api.js"))
	views, err := staticFS.ReadDir("static/views")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range views {
		if !strings.HasSuffix(entry.Name(), ".js") {
			continue
		}
		b.WriteString(moduleText(t, "views/"+entry.Name()))
	}
	return b.String()
}
