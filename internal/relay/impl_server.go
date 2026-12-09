package relay

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	defaultMaxRooms   = 1000
	maxStreamsPerRoom = 64
	// headTimeout is how long a visitor waits for the dashboard to begin
	// answering before the relay gives up on it.
	headTimeout = 30 * time.Second
	// stallTimeout is how long the relay waits on a visitor that has stopped
	// reading before it drops that one stream (so it cannot hold up the rest).
	stallTimeout = 10 * time.Second
	// hstsValue tells a browser to keep using HTTPS for this host for a year.
	// A relay exists to carry private dashboards, so a plain-HTTP visit is
	// always a downgrade attempt worth refusing.
	hstsValue = "max-age=31536000; includeSubDomains"
)

type server struct {
	opts   Options
	public *url.URL // parsed PublicURL, may be nil

	mu    sync.Mutex
	rooms map[string]*room
	mux   *http.ServeMux

	codes *pairBook // six-digit codes that are open right now
}

// NewServer builds the public half of the relay.
func NewServer(opts Options) Server {
	if opts.MaxRooms <= 0 {
		opts.MaxRooms = defaultMaxRooms
	}
	s := &server{opts: opts, rooms: map[string]*room{}, codes: newPairBook(time.Now)}
	if u, err := url.Parse(opts.PublicURL); err == nil && u.Host != "" {
		s.public = u
	}
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("/connect", s.handleConnect)
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	s.mux.HandleFunc("/robots.txt", s.handleRobots)
	s.mux.HandleFunc("GET /assets/{file}", s.serveStatic(""))
	s.mux.HandleFunc("GET /fonts/{file}", s.serveStatic(""))
	s.mux.HandleFunc("GET /site.webmanifest", s.serveStatic("site.webmanifest"))
	s.mux.HandleFunc("GET /favicon.ico", s.serveStatic("assets/favicon-32.png"))
	s.mux.HandleFunc("POST "+pairPath, s.handlePair)
	s.mux.HandleFunc("POST "+redeemPath, s.handleRedeem)
	s.mux.HandleFunc("/r/{room}/{rest...}", s.handleFolder)
	s.mux.HandleFunc("/r/{room}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path+"/"+querySuffix(r), http.StatusPermanentRedirect)
	})
	s.mux.HandleFunc("/", s.handleRoot)
	return s
}

func querySuffix(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}

func (s *server) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

func (s *server) Rooms() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rooms)
}

// ServeHTTP sends a request to the right room when the address names one (in
// subdomain mode), and otherwise to the relay's own pages.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Whatever a relay shows is somebody's private dashboard or a notice: none
	// of it belongs in a search engine.
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if r.TLS != nil || (s.public != nil && s.public.Scheme == "https") {
		w.Header().Set("Strict-Transport-Security", hstsValue)
	}
	if id, ok := s.roomFromHost(r.Host); ok {
		s.forward(w, r, id, "", r.URL.EscapedPath())
		return
	}
	s.mux.ServeHTTP(w, r)
}

// roomFromHost reads "<room>.<relay host>" in subdomain mode.
func (s *server) roomFromHost(host string) (string, bool) {
	if !s.opts.Subdomains || s.public == nil {
		return "", false
	}
	host = strings.ToLower(hostOnly(host))
	label, ok := strings.CutSuffix(host, "."+strings.ToLower(s.public.Hostname()))
	if !ok || !roomPattern.MatchString(label) {
		return "", false
	}
	return label, true
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func (s *server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	s.serveHome(w, r)
}

// handleFolder serves "/r/<room>/...": the path after the room is what the
// dashboard sees.
func (s *server) handleFolder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("room")
	prefix := "/r/" + id
	s.forward(w, r, id, prefix, strings.TrimPrefix(r.URL.EscapedPath(), prefix))
}

// origin is the address visitors use to reach this relay, without a path.
func (s *server) origin(r *http.Request) string {
	base := s.public
	if base == nil {
		scheme := "https"
		if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
			scheme = "http"
		}
		base = &url.URL{Scheme: scheme, Host: r.Host}
	}
	return base.Scheme + "://" + base.Host
}

// publicAddress is where visitors reach a room, told to the computer on hello.
func (s *server) publicAddress(r *http.Request, id string) string {
	origin := s.origin(r)
	if !s.opts.Subdomains {
		return origin + "/r/" + id + "/"
	}
	base, _ := url.Parse(origin)
	return base.Scheme + "://" + id + "." + base.Host + "/"
}

// handleConnect is where a computer opens its room: a WebSocket that stays up.
func (s *server) handleConnect(w http.ResponseWriter, r *http.Request) {
	secret, ok := s.secretFrom(w, r)
	if !ok {
		return
	}
	id := RoomID(secret)

	s.mu.Lock()
	_, replacing := s.rooms[id]
	full := !replacing && len(s.rooms) >= s.opts.MaxRooms
	s.mu.Unlock()
	if full {
		http.Error(w, "this relay is full", http.StatusServiceUnavailable)
		return
	}

	conn, err := websocket.Accept(w, r, nil) // same-origin check does not apply: no browser calls this
	if err != nil {
		return
	}
	conn.SetReadLimit(maxFrameBytes)
	rm := newRoom(id, conn)

	s.mu.Lock()
	old := s.rooms[id]
	s.rooms[id] = rm
	s.mu.Unlock()
	if old != nil {
		old.close(websocket.StatusPolicyViolation, "this room was opened from somewhere else")
	}
	s.logf("relay: room %s connected", id[:8])

	hello, _ := json.Marshal(frame{Type: frameHello, Text: s.publicAddress(r, id)})
	if err := rm.write(r.Context(), hello); err == nil {
		rm.readLoop(r.Context())
	}

	rm.close(websocket.StatusNormalClosure, "bye")
	s.mu.Lock()
	if s.rooms[id] == rm {
		delete(s.rooms, id)
	}
	s.mu.Unlock()
	s.logf("relay: room %s left", id[:8])
}

// forward sends one visitor's request to a room and streams the answer back.
func (s *server) forward(w http.ResponseWriter, r *http.Request, id, prefix, path string) {
	s.mu.Lock()
	rm := s.rooms[id]
	s.mu.Unlock()
	if rm == nil {
		http.Error(w, "That Atrui is not connected right now. Ask its owner to run `atrui relay`.", http.StatusBadGateway)
		return
	}
	if path == "" {
		path = "/"
	}
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		http.Error(w, "that request is too large", http.StatusRequestEntityTooLarge)
		return
	}
	header := r.Header.Clone()
	stripHopByHop(header)

	st, err := rm.open()
	if err != nil {
		http.Error(w, "that Atrui is busy, try again in a moment", http.StatusServiceUnavailable)
		return
	}
	defer rm.release(st)

	req, _ := json.Marshal(frame{ID: st.id, Type: frameReq, Method: r.Method, Path: path, Host: r.Host,
		Remote: hostOnly(r.RemoteAddr), Prefix: prefix, Header: header, Body: body})
	if err := rm.write(r.Context(), req); err != nil {
		http.Error(w, "that Atrui is not reachable right now", http.StatusBadGateway)
		return
	}
	s.relayAnswer(w, r, rm, st)
}

// relayAnswer copies the dashboard's answer to the visitor as it arrives, so a
// live stream (the swarm view) reaches the browser without waiting for its end.
func (s *server) relayAnswer(w http.ResponseWriter, r *http.Request, rm *room, st *stream) {
	ctx := r.Context()
	flusher, _ := w.(http.Flusher)
	started := false
	head := time.NewTimer(headTimeout)
	defer head.Stop()

	for {
		select {
		case <-ctx.Done():
			rm.cancel(context.Background(), st.id, "the visitor left")
			return
		case <-st.gone:
			if !started {
				http.Error(w, "that Atrui went away", http.StatusBadGateway)
			}
			return
		case <-head.C:
			if !started {
				rm.cancel(context.Background(), st.id, "no answer in time")
				http.Error(w, "that Atrui took too long to answer", http.StatusGatewayTimeout)
				return
			}
		case f := <-st.in:
			switch f.Type {
			case frameHead:
				if started {
					continue
				}
				started = true
				head.Stop()
				stripHopByHop(f.Header)
				for k, vs := range f.Header {
					for _, v := range vs {
						w.Header().Add(k, v)
					}
				}
				w.WriteHeader(clampStatus(f.Status))
				if flusher != nil {
					flusher.Flush()
				}
			case frameData:
				if !started {
					continue
				}
				if _, err := w.Write(f.Body); err != nil {
					rm.cancel(context.Background(), st.id, "the visitor left")
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			case frameEnd:
				return
			case frameCancel:
				if !started {
					http.Error(w, "that Atrui could not answer: "+f.Text, http.StatusBadGateway)
				}
				return
			}
		}
	}
}

func clampStatus(code int) int {
	if code < 100 || code > 599 {
		return http.StatusBadGateway
	}
	return code
}
