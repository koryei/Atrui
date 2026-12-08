package bus

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// The wire format is as plain as possible: the client sends one JSON object on
// one line, the server answers with one JSON object on one line, and the
// connection closes. No framing library, nothing to get out of step.

const (
	// socketEnv lets a person or a test point every command at another socket.
	socketEnv = "ATRUI_SOCK"

	maxRequestBytes = 1 << 20 // a request line may not be bigger than this
	ioDeadline      = 5 * time.Second
)

// DefaultSocketPath is where the daemon listens: $ATRUI_SOCK when set,
// otherwise ~/.atrui/run.sock.
func DefaultSocketPath() (string, error) {
	if p := os.Getenv(socketEnv); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder for the socket: %w", err)
	}
	return filepath.Join(home, ".atrui", "run.sock"), nil
}

// DefaultLogPath is where the event log lives: $ATRUI_BUS_DB when set,
// otherwise ~/.atrui/bus.db.
func DefaultLogPath() (string, error) {
	if p := os.Getenv("ATRUI_BUS_DB"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder for the event log: %w", err)
	}
	return filepath.Join(home, ".atrui", "bus.db"), nil
}

type socketServer struct {
	path     string
	listener net.Listener

	mu       sync.RWMutex
	handlers map[string]Handler
	closeOne sync.Once
}

// Listen starts listening on the socket file at path. If a stale file from a
// daemon that died is there it is replaced; if a live daemon answers on it,
// Listen refuses, because two daemons would split the work.
func Listen(path string) (Server, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the socket folder: %w", err)
	}
	if err := clearStaleSocket(path); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, fmt.Errorf("make the socket private: %w", err)
	}
	s := &socketServer{path: path, listener: l, handlers: map[string]Handler{}}
	s.Handle(OpProbe, func(context.Context, Request) (string, error) { return "ok", nil })
	return s, nil
}

// clearStaleSocket removes a leftover socket file, unless something is alive on it.
func clearStaleSocket(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err == nil {
		conn.Close()
		return fmt.Errorf("another Atrui is already running on %s", path)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove the old socket %s: %w", path, err)
	}
	return nil
}

func (s *socketServer) Handle(op string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[op] = h
}

func (s *socketServer) Path() string { return s.path }

func (s *socketServer) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.serveConn(ctx, conn)
		}()
	}
}

func (s *socketServer) Close() error {
	var err error
	s.closeOne.Do(func() {
		err = s.listener.Close()
		os.Remove(s.path)
	})
	return err
}

// serveConn reads one request, answers it and hangs up.
func (s *socketServer) serveConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(ioDeadline))

	line, err := bufio.NewReaderSize(io.LimitReader(conn, maxRequestBytes), 64<<10).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeReply(conn, Reply{Error: "that was not a valid request: " + err.Error()})
		return
	}

	s.mu.RLock()
	h, ok := s.handlers[req.Op]
	s.mu.RUnlock()
	if !ok {
		writeReply(conn, Reply{Error: fmt.Sprintf("%v: %q", ErrUnknownOp, req.Op)})
		return
	}

	// A handler such as "ping --ask" may legitimately take a while, so the
	// short deadline only covers reading the request.
	conn.SetDeadline(time.Time{})
	start := time.Now()
	out, err := safeHandle(ctx, h, req)
	reply := Reply{OK: err == nil, Output: out, TookMicros: time.Since(start).Microseconds()}
	if err != nil {
		reply.Error = err.Error()
	}
	conn.SetWriteDeadline(time.Now().Add(ioDeadline))
	writeReply(conn, reply)
}

// safeHandle runs one handler, turning a panic into an error: one malformed
// request must not take the whole daemon down with every project and worker in
// it (net/http gives its handlers the same protection).
func safeHandle(ctx context.Context, h Handler, req Request) (out string, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("the %q command failed: %v", req.Op, p)
		}
	}()
	return h(ctx, req)
}

func writeReply(conn net.Conn, r Reply) {
	raw, _ := json.Marshal(r)
	conn.Write(append(raw, '\n'))
}

// Call sends one request to the daemon on the socket at path and waits for the
// reply, until ctx ends. It returns ErrNoDaemon when nothing is listening.
func Call(ctx context.Context, path string, req Request) (Reply, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return Reply{}, ErrNoDaemon
		}
		return Reply{}, fmt.Errorf("reach the daemon: %w", err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	// Closing the connection is what makes a cancelled ctx stop a blocked read.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	raw, err := json.Marshal(req)
	if err != nil {
		return Reply{}, err
	}
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return Reply{}, fmt.Errorf("send the request: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		return Reply{}, fmt.Errorf("read the reply: %w", err)
	}
	var reply Reply
	if err := json.Unmarshal(line, &reply); err != nil {
		return Reply{}, fmt.Errorf("the daemon's reply was not understood: %w", err)
	}
	return reply, nil
}
