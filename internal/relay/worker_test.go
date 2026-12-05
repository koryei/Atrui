package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCloudflareWorkerRelay runs the real tunnel against the relay that is
// written as a Cloudflare Worker (relay-worker/). It needs that Worker to be
// running, so it only runs when ATRUI_TEST_WORKER_URL names it, for example:
//
//	cd relay-worker && npx wrangler dev --port 8787 &
//	ATRUI_TEST_WORKER_URL=http://127.0.0.1:8787 go test ./internal/relay -run Worker
//
// It proves the Worker speaks the same protocol as the Go relay: the same
// requests go in and the same answers come out.
func TestCloudflareWorkerRelay(t *testing.T) {
	base := os.Getenv("ATRUI_TEST_WORKER_URL")
	if base == "" {
		t.Skip("set ATRUI_TEST_WORKER_URL to a running relay-worker to run this")
	}

	// A stand-in for the dashboard on the owner's computer.
	var sawForwardedFor, sawToken string
	dashboard := http.NewServeMux()
	dashboard.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		sawForwardedFor = r.Header.Get("X-Forwarded-For")
		w.Header().Set("Set-Cookie", "invite=abc; Path=/; HttpOnly")
		io.WriteString(w, "hello "+r.URL.Query().Get("name"))
	})
	dashboard.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		sawToken = r.URL.Query().Get("token") // the dashboard takes its invite from ?token=
		io.WriteString(w, "home")
	})
	dashboard.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		w.Write(append([]byte(r.Method+":"), data...))
	})
	dashboard.HandleFunc("/go", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hello", http.StatusFound)
	})
	dashboard.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("0123456789", 20_000))) // 200 KB: many pieces
	})
	dashboard.HandleFunc("/live", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(700 * time.Millisecond)
		io.WriteString(w, "data: two\n\n")
	})
	local := httptest.NewServer(dashboard)
	defer local.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ready := make(chan string, 1)
	secret := NewSecret()
	go Connect(ctx, Config{
		URL:      base,
		Secret:   secret,
		Upstream: local.URL,
		Key:      os.Getenv("ATRUI_TEST_WORKER_KEY"),
		OnReady:  func(u string) { ready <- u },
	})

	var address string
	select {
	case address = <-ready:
	case <-time.After(20 * time.Second):
		t.Fatal("the tunnel never connected to the Worker")
	}
	// The Worker tells the tunnel its public address (https://app.atrui.tech in
	// production); locally the test talks to the Worker's own address instead.
	roomPath := address[strings.Index(address, "/r/"):]
	room := strings.TrimRight(base, "/") + roomPath

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := client.Get(room + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, string(data)
	}

	t.Run("a request reaches the dashboard and the answer comes back", func(t *testing.T) {
		resp, body := get("hello?name=Remy")
		if resp.StatusCode != 200 || body != "hello Remy" {
			t.Fatalf("got %d %q", resp.StatusCode, body)
		}
		if sawForwardedFor == "" {
			t.Fatal("the dashboard must see X-Forwarded-For so it treats the visitor as a stranger")
		}
		if got := resp.Header.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
			t.Fatalf("X-Robots-Tag = %q, want noindex", got)
		}
	})

	t.Run("the invite cookie is kept inside this room's folder", func(t *testing.T) {
		resp, _ := get("hello")
		if cookie := resp.Header.Get("Set-Cookie"); !strings.Contains(cookie, "Path="+strings.TrimSuffix(roomPath, "/")+"/") {
			t.Fatalf("cookie not moved into the room folder: %q", cookie)
		}
	})

	t.Run("redirects stay inside the room", func(t *testing.T) {
		resp, _ := get("go")
		if loc := resp.Header.Get("Location"); resp.StatusCode != 302 || loc != strings.TrimSuffix(roomPath, "/")+"/hello" {
			t.Fatalf("got %d Location %q", resp.StatusCode, loc)
		}
	})

	t.Run("a POST body arrives intact", func(t *testing.T) {
		resp, err := client.Post(room+"echo", "text/plain", strings.NewReader("add a usage dashboard"))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if string(data) != "POST:add a usage dashboard" {
			t.Fatalf("got %q", data)
		}
	})

	t.Run("a large answer arrives whole", func(t *testing.T) {
		_, body := get("big")
		if len(body) != 200_000 {
			t.Fatalf("got %d bytes, want 200000", len(body))
		}
	})

	t.Run("a live stream reaches the visitor before it ends", func(t *testing.T) {
		start := time.Now()
		resp, err := client.Get(room + "live")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		if !strings.Contains(string(buf[:n]), "one") || time.Since(start) > 600*time.Millisecond {
			t.Fatalf("first part %q took %v: the stream was held back", buf[:n], time.Since(start))
		}
		rest, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(rest), "two") {
			t.Fatalf("second part missing: %q", rest)
		}
	})

	// This test avoids typing many wrong codes: the relay slows a visitor down
	// after five, and a test that locked you out of your own relay would be a
	// poor test. The limits themselves are covered in pairing_test.go.
	t.Run("the logo, icons and fonts are served with the right types", func(t *testing.T) {
		for path, want := range map[string]string{
			"/assets/favicon.svg": "image/svg+xml", "/assets/og-image.png": "image/png",
			"/assets/apple-touch-icon.png": "image/png", "/fonts/inter-latin.woff2": "font/woff2",
			"/fonts/jetbrains-mono-latin.woff2": "font/woff2", "/favicon.ico": "image/png",
		} {
			resp, err := client.Get(strings.TrimRight(base, "/") + path)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 || len(data) == 0 || !strings.HasPrefix(resp.Header.Get("Content-Type"), want) {
				t.Errorf("%s: %d %q (%d bytes), want %q", path, resp.StatusCode, resp.Header.Get("Content-Type"), len(data), want)
			}
		}
	})

	t.Run("a six-digit code opens the dashboard once", func(t *testing.T) {
		cfg := Config{URL: base, Secret: secret, Key: os.Getenv("ATRUI_TEST_WORKER_KEY")}
		pairing, err := Pair(ctx, cfg, "invite-token-xyz", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(pairing.Code) != 6 || pairing.ExpiresIn <= 0 || pairing.ExpiresIn > PairingTTL {
			t.Fatalf("got %+v", pairing)
		}
		redeem := func() (int, string) {
			body, _ := json.Marshal(map[string]string{"code": pairing.Code[:3] + " " + pairing.Code[3:]})
			resp, err := client.Post(strings.TrimRight(base, "/")+"/pair/redeem", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(data)
		}
		status, body := redeem()
		if status != 200 {
			t.Fatalf("redeem: %d %s", status, body)
		}
		var reply struct{ URL string }
		json.Unmarshal([]byte(body), &reply)
		if !strings.HasPrefix(reply.URL, roomPath) || !strings.HasSuffix(reply.URL, "?token=invite-token-xyz") {
			t.Fatalf("url %q does not lead into the room (%s) with the invite", reply.URL, roomPath)
		}
		resp, err := client.Get(strings.TrimRight(base, "/") + reply.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if sawToken != "invite-token-xyz" {
			t.Fatalf("the dashboard saw the invite %q", sawToken)
		}
		if status, _ := redeem(); status != http.StatusNotFound {
			t.Fatalf("a used code answered %d, want 404", status)
		}
	})

	t.Run("a room that is not connected says so", func(t *testing.T) {
		resp, err := client.Get(strings.TrimRight(base, "/") + "/r/" + strings.Repeat("a", 24) + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 502 {
			t.Fatalf("status %d, want 502", resp.StatusCode)
		}
	})

	t.Run("the front pages answer", func(t *testing.T) {
		for path, want := range map[string]string{
			"/healthz": "ok", "/robots.txt": "Disallow: /", "/": "Open an Atrui dashboard",
			"/assets/logo.svg": "<svg", "/site.webmanifest": `"name": "Atrui"`,
		} {
			resp, err := client.Get(strings.TrimRight(base, "/") + path)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 || !strings.Contains(string(data), want) {
				t.Fatalf("%s: %d %q", path, resp.StatusCode, data)
			}
		}
	})
}
