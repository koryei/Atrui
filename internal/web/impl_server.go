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
	"sync"
	"time"
)

// The whole dashboard is one static page baked into the binary.
//
//go:embed index.html
var indexHTML []byte

type server struct {
	http      *http.Server
	listener  net.Listener
	closed    chan struct{}
	closeOnce sync.Once
}

// StartServer begins serving the dashboard on addr (":3000" if empty) and
// returns as soon as it is listening. The server stops when ctx ends or when
// Shutdown is called, whichever comes first.
func StartServer(ctx context.Context, addr string, provider StatusProvider) (Server, error) {
	if provider == nil {
		return nil, errors.New("a status provider is required")
	}
	if addr == "" {
		addr = DefaultAddr
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("start dashboard: %w", err)
	}

	s := &server{
		http:     &http.Server{Handler: newMux(provider), ReadHeaderTimeout: 5 * time.Second},
		listener: listener,
		closed:   make(chan struct{}),
	}
	go func() {
		if err := s.http.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("dashboard stopped unexpectedly: %v", err)
		}
	}()
	go s.stopWhenDone(ctx)
	return s, nil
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

// newMux wires the two read-only routes. Any method other than GET (or HEAD)
// is answered with 405 by the router itself.
func newMux(provider StatusProvider) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", serveIndex)
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		serveStatus(w, r, provider)
	})
	return mux
}

func serveIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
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
