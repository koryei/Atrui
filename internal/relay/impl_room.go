package relay

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// room is one connected computer and the web requests currently open on it.
type room struct {
	id   string
	conn *websocket.Conn

	writeMu sync.Mutex // a WebSocket takes one writer at a time

	mu      sync.Mutex
	next    uint64
	streams map[uint64]*stream
	closed  bool
}

// stream is one web request in flight. Frames from the computer arrive on in;
// gone closes when the stream is over from the room's side.
type stream struct {
	id   uint64
	in   chan frame
	gone chan struct{}
	once sync.Once
}

func (st *stream) finish() { st.once.Do(func() { close(st.gone) }) }

func newRoom(id string, conn *websocket.Conn) *room {
	return &room{id: id, conn: conn, streams: map[uint64]*stream{}}
}

var errTooBusy = errors.New("too many open requests")

func (rm *room) open() (*stream, error) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.closed || len(rm.streams) >= maxStreamsPerRoom {
		return nil, errTooBusy
	}
	rm.next++
	st := &stream{id: rm.next, in: make(chan frame, 16), gone: make(chan struct{})}
	rm.streams[st.id] = st
	return st, nil
}

func (rm *room) release(st *stream) {
	rm.mu.Lock()
	delete(rm.streams, st.id)
	rm.mu.Unlock()
}

func (rm *room) write(ctx context.Context, msg []byte) error {
	rm.writeMu.Lock()
	defer rm.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return rm.conn.Write(ctx, websocket.MessageText, msg)
}

// cancel tells the computer to stop working on a stream.
func (rm *room) cancel(ctx context.Context, id uint64, why string) {
	msg, _ := json.Marshal(frame{ID: id, Type: frameCancel, Text: why})
	rm.write(ctx, msg)
}

// readLoop delivers each frame from the computer to the stream it belongs to
// until the connection ends.
func (rm *room) readLoop(ctx context.Context) {
	for {
		_, data, err := rm.conn.Read(ctx)
		if err != nil {
			return
		}
		var f frame
		if json.Unmarshal(data, &f) != nil {
			continue
		}
		rm.mu.Lock()
		st := rm.streams[f.ID]
		rm.mu.Unlock()
		if st == nil {
			continue // the visitor already left
		}
		select {
		case st.in <- f:
		case <-st.gone:
		case <-time.After(stallTimeout):
			// This visitor stopped reading. Drop only their stream.
			rm.cancel(ctx, st.id, "the visitor stopped reading")
			st.finish()
		}
	}
}

// close ends the connection and every request waiting on it.
func (rm *room) close(code websocket.StatusCode, reason string) {
	rm.mu.Lock()
	if rm.closed {
		rm.mu.Unlock()
		return
	}
	rm.closed = true
	streams := make([]*stream, 0, len(rm.streams))
	for _, st := range rm.streams {
		streams = append(streams, st)
	}
	rm.mu.Unlock()
	for _, st := range streams {
		st.finish()
	}
	rm.conn.Close(code, reason)
}
