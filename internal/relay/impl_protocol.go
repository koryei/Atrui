package relay

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
)

// The relay and the tunnel talk in small JSON messages ("frames") over one
// WebSocket. One web request is one numbered stream of frames:
//
//	relay  -> tunnel   req     the visitor's request (method, path, headers, body)
//	tunnel -> relay    head    the dashboard's status line and headers
//	tunnel -> relay    data    a piece of the answer (many for a live stream)
//	tunnel -> relay    end     the answer is complete
//	either way         cancel  stop this stream (the visitor left, or it failed)
//	relay  -> tunnel   hello   sent once: the address this room is reachable at
//
// Binary parts travel as base64 inside the JSON, which keeps the protocol easy
// to read and debug at a small cost in size.
const (
	frameHello  = "hello"
	frameReq    = "req"
	frameHead   = "head"
	frameData   = "data"
	frameEnd    = "end"
	frameCancel = "cancel"
)

type frame struct {
	ID   uint64 `json:"id,omitempty"`
	Type string `json:"t"`

	// req
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"` // path and query, as the visitor sent them
	Host   string `json:"host,omitempty"` // the address the visitor typed
	Remote string `json:"remote,omitempty"`
	Prefix string `json:"prefix,omitempty"` // "/r/<room>" in folder mode, "" otherwise

	// head
	Status int `json:"status,omitempty"`

	// req and head
	Header http.Header `json:"header,omitempty"`

	// req (the request body) and data (a piece of the answer)
	Body []byte `json:"body,omitempty"`

	// hello and cancel (a short reason)
	Text string `json:"text,omitempty"`
}

const (
	// maxRequestBody is the most a visitor may send in one request. Goals,
	// presence and clicks are tiny; this only stops abuse.
	maxRequestBody = 1 << 20
	// chunkSize is how much of an answer travels in one data frame.
	chunkSize = 16 << 10
	// maxFrameBytes bounds a single WebSocket message in either direction.
	maxFrameBytes = 4 << 20
)

// NewSecret makes a new private key for a room: 32 random bytes in hex.
func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("relay: no randomness: " + err.Error()) // the system cannot run safely without it
	}
	return hex.EncodeToString(b)
}

// RoomID is the public name of a room, worked out from its secret. Because it
// comes from the secret, the relay needs no list of rooms and nobody can take a
// room that is already in use without knowing its secret.
func RoomID(secret string) string {
	sum := sha256.Sum256([]byte("atrui-relay-room:" + secret))
	return hex.EncodeToString(sum[:12])
}

var roomPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

// hopByHop headers describe one network hop, not the message, so they are never
// passed along.
var hopByHop = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func stripHopByHop(h http.Header) {
	// RFC 7230 also makes every header named in Connection hop-by-hop, such as
	// a proxy's own X-Accel-Buffering; they must not cross the tunnel.
	for _, value := range h.Values("Connection") {
		for _, name := range strings.Split(value, ",") {
			if name = strings.TrimSpace(name); name != "" {
				h.Del(name)
			}
		}
	}
	for _, name := range hopByHop {
		h.Del(name)
	}
}
