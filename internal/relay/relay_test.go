package relay_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/relay"
)

// rig is a fake dashboard, a relay and a tunnel joined together, the way they
// are in real use.
type rig struct {
	t        *testing.T
	secret   string
	public   string // the address visitors use, as the relay reported it
	relaySrv *httptest.Server
	dash     *httptest.Server
}

func newRig(t *testing.T, opts relay.Options, dash http.Handler) *rig {
	t.Helper()
	r := &rig{t: t, secret: relay.NewSecret(), dash: httptest.NewServer(dash)}
	t.Cleanup(r.dash.Close)
	srv := relay.NewServer(opts)
	r.relaySrv = httptest.NewServer(srv)
	t.Cleanup(r.relaySrv.Close)
	return r
}

// connect starts the tunnel and waits until the relay has said where it is.
func (r *rig) connect(key string) {
	r.t.Helper()
	ready := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	r.t.Cleanup(cancel)
	go relay.Connect(ctx, relay.Config{
		URL: r.relaySrv.URL, Secret: r.secret, Upstream: r.dash.URL, Key: key,
		OnReady: func(addr string) { ready <- addr },
	})
	select {
	case r.public = <-ready:
	case <-time.After(5 * time.Second):
		r.t.Fatal("the tunnel never came up")
	}
}

// visit sends a request to the room the way a browser would.
func (r *rig) visit(method, path, body string, headers map[string]string) (*http.Response, string) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.relaySrv.URL+"/r/"+relay.RoomID(r.secret)+path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

func TestARequestReachesTheDashboardAndTheAnswerComesBack(t *testing.T) {
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		w.Header().Set("X-Seen", req.Method+" "+req.URL.RequestURI()+" "+string(b))
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, "hello")
	}))
	r.connect("")

	resp, body := r.visit("POST", "/api/goals?x=1", `{"text":"hi"}`, nil)
	if resp.StatusCode != http.StatusAccepted || body != "hello" {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-Seen"); got != `POST /api/goals?x=1 {"text":"hi"}` {
		t.Errorf("the dashboard saw %q", got)
	}
	if !strings.HasSuffix(r.public, "/r/"+relay.RoomID(r.secret)+"/") {
		t.Errorf("the address given to the owner was %q", r.public)
	}
}

// A relayed visitor must never look like the owner: the dashboard trusts
// requests from this computer, and the tunnel runs on this computer.
func TestRelayedRequestsAlwaysCarryForwardingHeaders(t *testing.T) {
	var seen http.Header
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		seen = req.Header.Clone()
	}))
	r.connect("")

	// A visitor tries to hide the header, and to pretend to be somewhere else.
	r.visit("GET", "/", "", map[string]string{"X-Forwarded-For": "", "X-Real-Ip": "127.0.0.1", "Forwarded": "for=127.0.0.1"})
	if seen.Get("X-Forwarded-For") == "" {
		t.Fatal("the dashboard would have taken this visitor for the owner")
	}
	if seen.Get("X-Real-Ip") != "" || seen.Get("Forwarded") != "" {
		t.Errorf("a visitor's own forwarding claims reached the dashboard: %v", seen)
	}
}

func TestTheDashboardSeesTheAddressTheVisitorUsed(t *testing.T) {
	var host string
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { host = req.Host }))
	r.connect("")
	r.visit("GET", "/", "", nil)
	if host != strings.TrimPrefix(r.relaySrv.URL, "http://") {
		t.Errorf("the dashboard saw host %q", host)
	}
}

func TestLiveStreamsReachTheVisitorWhileTheyAreStillOpen(t *testing.T) {
	second := make(chan struct{})
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-second:
			fmt.Fprint(w, "data: two\n\n")
		case <-req.Context().Done():
		}
	}))
	r.connect("")

	resp, err := http.Get(r.relaySrv.URL + "/r/" + relay.RoomID(r.secret) + "/api/swarm/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewReader(resp.Body)
	got := make(chan string, 4)
	go func() {
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				return
			}
			got <- strings.TrimSpace(line)
		}
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case line := <-got:
			if line != want {
				t.Fatalf("got %q, want %q", line, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("never saw %q", want)
		}
	}
	expect("data: one") // arrives although the answer is not finished
	close(second)
	expect("")
	expect("data: two")
}

func TestLeavingCancelsTheWorkOnTheDashboard(t *testing.T) {
	cancelled := make(chan struct{})
	started := make(chan struct{})
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.(http.Flusher).Flush()
		close(started)
		<-req.Context().Done()
		close(cancelled)
	}))
	r.connect("")

	ctx, leave := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", r.relaySrv.URL+"/r/"+relay.RoomID(r.secret)+"/slow", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-started
	leave()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the dashboard kept working for a visitor who left")
	}
}

func TestRedirectsAndCookiesStayInsideTheRoomsFolder(t *testing.T) {
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "atrui_token", Value: "x", Path: "/"})
		http.Redirect(w, req, "/", http.StatusSeeOther)
	}))
	r.connect("")

	resp, _ := r.visit("GET", "/?token=abc", "", nil)
	room := "/r/" + relay.RoomID(r.secret)
	if loc := resp.Header.Get("Location"); loc != room+"/" {
		t.Errorf("redirect points to %q", loc)
	}
	if c := resp.Header.Get("Set-Cookie"); !strings.Contains(c, "Path="+room+"/") {
		t.Errorf("cookie is %q: it would be shared with other rooms", c)
	}
}

func TestSubdomainModeKeepsTheCookieAtTheRoot(t *testing.T) {
	r := newRig(t, relay.Options{PublicURL: "https://relay.example", Subdomains: true}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "atrui_token", Value: "x", Path: "/"})
		io.WriteString(w, "path="+req.URL.Path)
	}))
	r.connect("")
	room := relay.RoomID(r.secret)
	if r.public != "https://"+room+".relay.example/" {
		t.Fatalf("address is %q", r.public)
	}

	req, _ := http.NewRequest("GET", r.relaySrv.URL+"/api/x", nil)
	req.Host = room + ".relay.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "path=/api/x" || resp.Header.Get("Set-Cookie") != "atrui_token=x; Path=/" {
		t.Errorf("got %q and cookie %q", body, resp.Header.Get("Set-Cookie"))
	}
}

func TestAnUnconnectedRoomSaysSo(t *testing.T) {
	r := newRig(t, relay.Options{}, http.NotFoundHandler())
	resp, body := r.visit("GET", "/", "", nil)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "atrui relay") {
		t.Errorf("got %d %q", resp.StatusCode, body)
	}
}

func TestOnlyTheRightSecretOpensARoom(t *testing.T) {
	srv := httptest.NewServer(relay.NewServer(relay.Options{RegisterKey: "let-me-in"}))
	defer srv.Close()

	try := func(secret, key string) int {
		req, _ := http.NewRequest("GET", srv.URL+"/connect", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		if key != "" {
			req.Header.Set("X-Atrui-Relay-Key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := try("short", "let-me-in"); got != http.StatusUnauthorized {
		t.Errorf("a short secret got %d", got)
	}
	if got := try(relay.NewSecret(), "wrong"); got != http.StatusForbidden {
		t.Errorf("a wrong registration key got %d", got)
	}
	if got := try(relay.NewSecret(), ""); got != http.StatusForbidden {
		t.Errorf("a missing registration key got %d", got)
	}
}

func TestTheRoomNameIsStableAndPrivate(t *testing.T) {
	s := relay.NewSecret()
	if relay.RoomID(s) != relay.RoomID(s) || relay.RoomID(s) == relay.RoomID(relay.NewSecret()) {
		t.Error("room names must be steady for one secret and different between secrets")
	}
	if strings.Contains(relay.RoomID(s), s[:8]) {
		t.Error("the room name must not reveal the secret")
	}
}

func TestTheTunnelComesBackAfterTheRelayRestarts(t *testing.T) {
	secret := relay.NewSecret()
	dash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	defer dash.Close()

	handler := relay.NewServer(relay.Options{})
	first := httptest.NewUnstartedServer(handler)
	conns := &trackingListener{Listener: first.Listener}
	first.Listener = conns
	first.Start()
	addr := conns.Addr().String()

	ups := make(chan struct{}, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go relay.Connect(ctx, relay.Config{URL: first.URL, Secret: secret, Upstream: dash.URL,
		OnReady: func(string) { ups <- struct{}{} }})
	<-ups

	conns.dropEverything() // a relay that crashes takes its open connections with it
	first.Close()
	second := httptest.NewUnstartedServer(relay.NewServer(relay.Options{}))
	var err error
	for i := 0; i < 50; i++ { // the port may take a moment to be free
		if second.Listener, err = listen(addr); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Skipf("could not reuse the relay's port: %v", err)
	}
	second.Start()
	defer second.Close()

	select {
	case <-ups:
	case <-time.After(10 * time.Second):
		t.Fatal("the tunnel did not reconnect")
	}
}

func TestTheRelaysFrontPageExplainsItselfAndStaysOutOfSearchEngines(t *testing.T) {
	srv := httptest.NewServer(relay.NewServer(relay.Options{}))
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("front page: status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, want := range []string{"Open an Atrui dashboard", "atrui share --code", "https://atrui.tech"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("front page lacks %q", want)
		}
	}
	if got := resp.Header.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
		t.Errorf("X-Robots-Tag = %q, want noindex", got)
	}
}

func TestTheRelayAsksSearchEnginesToStayAwayFromEverything(t *testing.T) {
	srv := httptest.NewServer(relay.NewServer(relay.Options{}))
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/robots.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "Disallow: /") {
		t.Errorf("robots.txt = %q, want it to disallow everything", body)
	}
}

func TestTheRelayServesTheAtruiLogoIconsFontsAndManifest(t *testing.T) {
	rig := newRig(t, relay.Options{PublicURL: "https://app.example"}, http.NotFoundHandler())
	for path, wantType := range map[string]string{
		"/assets/logo.svg":                  "image/svg+xml",
		"/assets/favicon.svg":               "image/svg+xml",
		"/assets/favicon-32.png":            "image/png",
		"/assets/apple-touch-icon.png":      "image/png",
		"/assets/og-image.png":              "image/png",
		"/fonts/inter-latin.woff2":          "font/woff2",
		"/fonts/jetbrains-mono-latin.woff2": "font/woff2",
		"/site.webmanifest":                 "application/manifest+json",
		"/favicon.ico":                      "image/png",
	} {
		resp, err := http.Get(rig.relaySrv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || len(data) == 0 || resp.Header.Get("Content-Type") != wantType {
			t.Errorf("%s: %d, %q, %d bytes; want 200, %q", path, resp.StatusCode, resp.Header.Get("Content-Type"), len(data), wantType)
		}
	}
	if resp, _ := http.Get(rig.relaySrv.URL + "/assets/nope.png"); resp.StatusCode != 404 {
		t.Errorf("a file that is not there answered %d, want 404", resp.StatusCode)
	}

	// The page names the relay's own address on its share card.
	resp, _ := http.Get(rig.relaySrv.URL + "/")
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), `content="https://app.example/assets/og-image.png"`) || strings.Contains(string(page), "{{origin}}") {
		t.Error("the share card does not point at the relay's own address")
	}
}

// A dashboard that dies mid-stream (a crashed process, a dropped connection)
// must still end the visitor's answer: before, the tunnel just stopped and the
// visitor's response stayed open forever, holding a stream slot.
func TestACutStreamStillEndsForTheVisitor(t *testing.T) {
	r := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		// Cut the connection the way a crash would: no proper ending.
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		conn.Close()
	}))
	r.connect("")

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(r.relaySrv.URL + "/r/" + relay.RoomID(r.secret) + "/api/swarm/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("the answer never ended: %v", err)
	}
	if !strings.Contains(string(body), "data: one") {
		t.Errorf("body = %q, want the part that arrived", body)
	}
}
