package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	pingEvery     = 20 * time.Second // keeps hosts that close idle connections (Heroku: 55 s) from doing so
	minRetry      = time.Second
	maxRetry      = time.Minute
	healthyAfter  = 30 * time.Second // a connection this long counts as working and resets the back-off
	upstreamLimit = 10 * time.Minute // no single answer may stream longer than this without a reconnect
)

// Connect opens the tunnel and keeps it open: if the connection drops it tries
// again, waiting a little longer each time, until ctx ends.
func Connect(ctx context.Context, cfg Config) error {
	wsURL, err := websocketURL(cfg.URL)
	if err != nil {
		return err
	}
	upstream, err := url.Parse(cfg.Upstream)
	if err != nil || upstream.Host == "" {
		return fmt.Errorf("relay: %q is not a dashboard address", cfg.Upstream)
	}
	if len(cfg.Secret) < 32 {
		return errors.New("relay: the room secret is missing or too short")
	}
	relayURL, err := url.Parse(cfg.URL)
	if err != nil {
		return fmt.Errorf("relay: %q is not a relay address", cfg.URL)
	}
	t := &tunnel{cfg: cfg, wsURL: wsURL, upstream: upstream, tls: relayURL.Scheme == "https",
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}

	wait := minRetry
	for ctx.Err() == nil {
		started := time.Now()
		err := t.session(ctx)
		if ctx.Err() != nil {
			break
		}
		if time.Since(started) > healthyAfter {
			wait = minRetry
		}
		t.state(State{Err: err, RetryIn: wait})
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, maxRetry)
	}
	t.state(State{})
	return nil
}

// websocketURL turns the relay's web address into its connect address.
func websocketURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("relay: %q is not a web address (try https://app.atrui.tech)", raw)
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("relay: the address must start with https:// or http://, not %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/connect"
	u.RawQuery = ""
	return u.String(), nil
}

type tunnel struct {
	cfg      Config
	wsURL    string
	upstream *url.URL
	http     *http.Client
	// tls is true when the relay is reached over https, which means every
	// visitor is on a TLS connection even though this tunnel talks plain HTTP
	// to the dashboard on the same computer.
	tls bool
}

func (t *tunnel) logf(format string, args ...any) {
	if t.cfg.Logf != nil {
		t.cfg.Logf(format, args...)
	}
}

func (t *tunnel) state(s State) {
	if t.cfg.OnState != nil {
		t.cfg.OnState(s)
	}
}

// session is one connection to the relay, from dialling to hang-up.
func (t *tunnel) session(ctx context.Context) error {
	header := http.Header{"Authorization": {"Bearer " + t.cfg.Secret}}
	if t.cfg.Key != "" {
		header.Set("X-Atrui-Relay-Key", t.cfg.Key)
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, 20*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, t.wsURL, &websocket.DialOptions{HTTPHeader: header})
	cancelDial()
	if err != nil {
		if resp != nil {
			return fmt.Errorf("the relay refused the connection (%s)", resp.Status)
		}
		return fmt.Errorf("could not reach the relay: %w", err)
	}
	conn.SetReadLimit(maxFrameBytes)
	defer conn.CloseNow()

	s := &session{t: t, conn: conn, jobs: map[uint64]context.CancelFunc{}}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go s.keepAlive(ctx, stop)
	err = s.readLoop(ctx)
	stop()
	s.cancelAll()
	return err
}

type session struct {
	t    *tunnel
	conn *websocket.Conn

	writeMu sync.Mutex
	mu      sync.Mutex
	jobs    map[uint64]context.CancelFunc
}

func (s *session) keepAlive(ctx context.Context, stop context.CancelFunc) {
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := s.conn.Ping(pingCtx)
			cancel()
			if err != nil {
				stop() // the line is dead: end the session so it reconnects
				return
			}
		}
	}
}

func (s *session) readLoop(ctx context.Context) error {
	for {
		_, data, err := s.conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("the relay connection ended: %w", err)
		}
		var f frame
		if json.Unmarshal(data, &f) != nil {
			continue
		}
		switch f.Type {
		case frameHello:
			s.t.state(State{Connected: true})
			if s.t.cfg.OnReady != nil {
				s.t.cfg.OnReady(f.Text)
			}
		case frameReq:
			s.start(ctx, f)
		case frameCancel:
			s.stop(f.ID)
		}
	}
}

func (s *session) start(ctx context.Context, f frame) {
	jobCtx, cancel := context.WithTimeout(ctx, upstreamLimit)
	s.mu.Lock()
	s.jobs[f.ID] = cancel
	s.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.jobs, f.ID)
			s.mu.Unlock()
		}()
		s.serve(jobCtx, f)
	}()
}

func (s *session) stop(id uint64) {
	s.mu.Lock()
	cancel := s.jobs[id]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *session) cancelAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cancel := range s.jobs {
		cancel()
	}
}

func (s *session) send(ctx context.Context, f frame) error {
	msg, err := json.Marshal(f)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageText, msg)
}

// serve replays one visitor's request against the local dashboard and sends
// the answer back piece by piece.
func (s *session) serve(ctx context.Context, f frame) {
	out, err := s.t.upstreamRequest(ctx, f)
	if err != nil {
		s.send(context.Background(), frame{ID: f.ID, Type: frameCancel, Text: "the bad request was refused"})
		return
	}
	resp, err := s.t.http.Do(out)
	if err != nil {
		if ctx.Err() == nil {
			s.t.logf("relay: the dashboard did not answer: %v", err)
			s.send(context.Background(), frame{ID: f.ID, Type: frameCancel, Text: "the dashboard on that computer did not answer"})
		}
		return
	}
	defer resp.Body.Close()

	header := resp.Header.Clone()
	stripHopByHop(header)
	rewriteForPrefix(header, f.Prefix)
	secureForVisitor(header, s.t.tls)
	if s.send(ctx, frame{ID: f.ID, Type: frameHead, Status: resp.StatusCode, Header: header}) != nil {
		return
	}
	buf := make([]byte, chunkSize)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := bytes.Clone(buf[:n])
			if s.send(ctx, frame{ID: f.ID, Type: frameData, Body: chunk}) != nil {
				return
			}
		}
		if readErr != nil {
			// Every way out of the loop must send a terminating frame, with a
			// context that is not cancelled: a stream that just stops leaves
			// the visitor's answer open forever and holds a stream slot. The
			// upstream limit (10 min) ends every SSE stream this way.
			if errors.Is(readErr, io.EOF) {
				s.send(context.Background(), frame{ID: f.ID, Type: frameEnd})
			} else {
				s.send(context.Background(), frame{ID: f.ID, Type: frameCancel, Text: "the dashboard's answer was cut off"})
			}
			return
		}
	}
}

// upstreamRequest builds the request the local dashboard will see. It always
// says it came through a proxy (X-Forwarded-For), which is what makes the
// dashboard treat the visitor as a stranger who must show an invite, even
// though this tunnel itself runs on the owner's computer.
func (t *tunnel) upstreamRequest(ctx context.Context, f frame) (*http.Request, error) {
	if !strings.HasPrefix(f.Path, "/") || strings.HasPrefix(f.Path, "//") {
		return nil, errors.New("bad path")
	}
	target := *t.upstream
	target.Path, target.RawQuery = "", ""
	req, err := http.NewRequestWithContext(ctx, f.Method, target.String()+f.Path, bytes.NewReader(f.Body))
	if err != nil {
		return nil, err
	}
	for k, vs := range f.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	stripHopByHop(req.Header)
	for _, name := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-Ip"} {
		req.Header.Del(name)
	}
	req.Header.Set("X-Forwarded-For", ifEmpty(f.Remote, "relay"))
	// The dashboard decides whether a cookie is Secure from this header. The
	// browser's side of the relay is TLS, so say so even though the hop to the
	// dashboard is plain HTTP on this computer.
	if t.tls {
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	req.Host = f.Host // the dashboard checks the browser's Origin against this
	return req, nil
}

func ifEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// secureForVisitor makes the answers sent through a TLS relay safe to hand to a
// browser: security headers that only make sense over HTTPS, and cookies that
// are never sent back over plain HTTP.
func secureForVisitor(h http.Header, tls bool) {
	if !tls {
		return
	}
	h.Set("Strict-Transport-Security", hstsValue)
	cookies := h.Values("Set-Cookie")
	if len(cookies) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, c := range cookies {
		if !strings.Contains(strings.ToLower(c), "; secure") {
			c += "; Secure"
		}
		h.Add("Set-Cookie", c)
	}
}

// rewriteForPrefix keeps a dashboard that thinks it lives at "/" working when
// the relay serves it from a folder: redirects and the invite cookie are
// pointed into that folder, so two dashboards on one relay do not share a
// cookie. With no prefix (subdomain mode) nothing changes.
func rewriteForPrefix(h http.Header, prefix string) {
	if prefix == "" {
		return
	}
	if loc := h.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
		h.Set("Location", prefix+loc)
	}
	cookies := h.Values("Set-Cookie")
	if len(cookies) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, c := range cookies {
		h.Add("Set-Cookie", strings.Replace(c, "Path=/", "Path="+prefix+"/", 1))
	}
}
