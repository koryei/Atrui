package web

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// The whole dashboard is one static page baked into the binary.
//
//go:embed index.html
var indexHTML []byte

// localBindHost is the address the dashboard listens on when nothing else was
// asked for: this computer only.
const localBindHost = "127.0.0.1"

type server struct {
	http      *http.Server
	listener  net.Listener
	closed    chan struct{}
	closeOnce sync.Once
}

// StartServer begins serving the dashboard on addr and returns as soon as it
// is listening. An empty addr means "choose for me": DefaultAddr, then the
// ports after it, then any free port. An address that was asked for by name is
// never changed, so a typo or a busy port is reported instead of guessed around. The server stops when ctx ends or when
// Shutdown is called, whichever comes first.
func StartServer(ctx context.Context, addr string, provider StatusProvider) (Server, error) {
	return StartServerWith(ctx, addr, provider, Options{})
}

// StartServerWith is StartServer with invites and actions switched on.
func StartServerWith(ctx context.Context, addr string, provider StatusProvider, opts Options) (Server, error) {
	if provider == nil {
		return nil, errors.New("a status provider is required")
	}
	var listener net.Listener
	var err error
	if addr == "" {
		listener, err = listenNearDefault()
	} else {
		listener, err = net.Listen("tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("start dashboard: %w", err)
	}

	// Live streams never end by themselves, so they are told to stop when the
	// server shuts down.
	stopStreams := make(chan struct{})
	s := &server{
		http:     &http.Server{Handler: newMuxWith(provider, opts, stopStreams), ReadHeaderTimeout: 5 * time.Second},
		listener: listener,
		closed:   make(chan struct{}),
	}
	var stopOnce sync.Once
	s.http.RegisterOnShutdown(func() { stopOnce.Do(func() { close(stopStreams) }) })
	go func() {
		if err := s.http.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("dashboard stopped unexpectedly: %v", err)
		}
	}()
	go s.stopWhenDone(ctx)
	return s, nil
}

// listenNearDefault listens on DefaultPort, or the next free port after it. If
// every one of those is taken it lets the computer choose, so starting Atrui
// never fails just because other programs are using ports.
//
// Every attempt is on the loopback address. This dashboard can start goals and
// ship code, so it is a local tool until the owner names another address.
func listenNearDefault() (net.Listener, error) {
	first, _ := strconv.Atoi(DefaultPort)
	var lastErr error
	for port := first; port <= first+FallbackPorts; port++ {
		listener, err := net.Listen("tcp", net.JoinHostPort(localBindHost, strconv.Itoa(port)))
		if err == nil {
			return listener, nil
		}
		lastErr = err
	}
	if listener, err := net.Listen("tcp", net.JoinHostPort(localBindHost, "0")); err == nil {
		return listener, nil
	}
	return nil, lastErr
}

func (s *server) Addr() string { return s.listener.Addr().String() }

func (s *server) Shutdown(ctx context.Context) error {
	s.closeOnce.Do(func() { close(s.closed) })
	return s.http.Shutdown(ctx)
}

// stopWhenDone shuts the server down when the start context ends.
func (s *server) stopWhenDone(ctx context.Context) {
	select {
	case <-ctx.Done():
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.Shutdown(stopCtx)
	case <-s.closed:
	}
}

// newMux wires the routes. Any method that a route does not list is answered
// with 405 by the router itself.
func newMux(provider StatusProvider, opts Options) http.Handler {
	return newMuxWith(provider, opts, nil)
}

// newMuxWith is newMux with a signal that ends live streams.
func newMuxWith(provider StatusProvider, opts Options, stopStreams <-chan struct{}) http.Handler {
	mux := http.NewServeMux()
	// tries limits passcode guesses for the whole server, by address.
	tries := newAttempts(time.Now)
	mux.HandleFunc("GET /{$}", serveIndex)
	mux.HandleFunc("GET /fonts/{file}", serveFont)
	mux.HandleFunc("GET /static/{path...}", serveStatic)
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		serveStatus(w, r, provider)
	})
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		role := roleOf(r.Context())
		gated := opts.Passcode != nil && !opts.Passcode.Off()
		writeJSON(w, http.StatusOK, map[string]any{
			"role": string(role), "can_submit": role.canSubmit() && opts.Actions != nil,
			// login_required tells the app to show the code screen instead of
			// the invite message: there is a door, and the visitor is outside it.
			"login_required": gated && role == roleNone,
			"login_off":      !gated,
		})
	})
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) { serveLogin(w, r, opts.Passcode, tries) })
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		// Signing out changes state, so it needs the same check as the other
		// mutating routes: a JSON request the dashboard itself made. Otherwise
		// any page could sign the owner out by posting here.
		if !sameOriginJSON(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "this request did not come from the dashboard"})
			return
		}
		serveLogout(w, r)
	})
	mux.HandleFunc("POST /api/goals", func(w http.ResponseWriter, r *http.Request) { submitGoal(w, r, opts.Actions) })
	mux.HandleFunc("GET /api/swarm/stream", func(w http.ResponseWriter, r *http.Request) {
		serveSwarm(w, r, opts.Swarm, stopStreams)
	})
	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) {
		serveStream(w, r, provider, opts.Stream, stopStreams)
	})
	people := newPresence(time.Now)
	mux.HandleFunc("GET /api/presence", func(w http.ResponseWriter, r *http.Request) { servePresence(w, r, people) })
	mux.HandleFunc("POST /api/presence", func(w http.ResponseWriter, r *http.Request) { servePresence(w, r, people) })
	mux.HandleFunc("GET /api/diff", func(w http.ResponseWriter, r *http.Request) { serveDiff(w, r, opts.Actions) })
	mux.HandleFunc("GET /api/files", func(w http.ResponseWriter, r *http.Request) { serveFiles(w, r, opts.Actions) })
	mux.HandleFunc("POST /api/goals/{id}/answer", func(w http.ResponseWriter, r *http.Request) { answerGoal(w, r, opts.Controller) })
	mux.HandleFunc("POST /api/goals/{id}/steer", func(w http.ResponseWriter, r *http.Request) { steerGoal(w, r, opts.Controller) })
	mux.HandleFunc("POST /api/say", func(w http.ResponseWriter, r *http.Request) { sayToOrchestrator(w, r, opts.Controller) })
	mux.HandleFunc("POST /api/goals/{id}/recover", func(w http.ResponseWriter, r *http.Request) { recoverGoal(w, r, opts.Controller) })
	mux.HandleFunc("POST /api/budget", func(w http.ResponseWriter, r *http.Request) { setBudget(w, r, opts.Controller) })
	mux.HandleFunc("POST /api/goals/{id}/rollback", func(w http.ResponseWriter, r *http.Request) { serveSafety(w, r, opts.Safety, false) })
	mux.HandleFunc("POST /api/goals/{id}/ship", func(w http.ResponseWriter, r *http.Request) { serveSafety(w, r, opts.Safety, true) })
	seen := newDispatchMemory(time.Now)
	mux.HandleFunc("POST /api/v1/remy/dispatch", func(w http.ResponseWriter, r *http.Request) { serveRemyDispatch(w, r, opts.Actions, seen) })
	mux.HandleFunc("GET /api/v1/remy/digest", func(w http.ResponseWriter, r *http.Request) { serveRemyDigest(w, r, provider) })
	mux.HandleFunc("GET /api/goals/{id}/replay", func(w http.ResponseWriter, r *http.Request) { serveReplay(w, r, opts.Replay) })
	return guard(mux, opts)
}

func serveIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(indexHTML)
}

func serveStatus(w http.ResponseWriter, r *http.Request, provider StatusProvider) {
	status, err := provider.Status(r.Context())
	if err != nil {
		log.Printf("dashboard status failed: %v", err)
		http.Error(w, "status unavailable", http.StatusInternalServerError)
		return
	}
	if status.GeneratedAt.IsZero() {
		status.GeneratedAt = time.Now()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(status)
}
