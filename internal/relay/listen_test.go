package relay_test

import (
	"net"
	"sync"
)

func listen(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }

// trackingListener remembers every connection it accepted, so a test can cut
// them all at once, as a crashing server would. (Connections taken over by a
// WebSocket are otherwise not closed when a test server shuts down.)
type trackingListener struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func (l *trackingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.mu.Lock()
		l.conns = append(l.conns, c)
		l.mu.Unlock()
	}
	return c, err
}

func (l *trackingListener) dropEverything() {
	l.Listener.Close()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.conns {
		c.Close()
	}
}
