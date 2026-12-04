// Package relay lets a person open their own Atrui dashboard from a phone or
// any browser away from home, without opening a port on their computer.
//
// It has two halves that talk over one WebSocket:
//
//   - the relay server (NewServer, run by "atrui serve-relay") is a public
//     meeting point. It accepts a visitor's web request and hands it to the
//     computer that owns the room.
//   - the tunnel (Connect, run by "atrui relay") sits on the person's own
//     computer. It calls out to the relay, so nothing has to be reachable from
//     the internet, and replays each request against the local dashboard.
//
// What this does and does not protect. The relay is a pipe: it never decides
// who may look at a dashboard. The dashboard itself does that, with the same
// invite links as on a local network, and it treats every relayed request as
// coming from a stranger (never as the owner). The relay can, however, see the
// traffic that passes through it. It is not end-to-end encrypted, so only use
// a relay you run or trust.
package relay

import (
	"net/http"
	"time"
)

// Options configures a relay server.
type Options struct {
	// PublicURL is the address visitors use to reach this relay, for example
	// "https://app.atrui.tech". It is used to tell each computer its own
	// address. When empty it is worked out from each connection.
	PublicURL string
	// Subdomains gives every room its own address, "<room>.<host of
	// PublicURL>", instead of a folder ("/r/<room>/"). This is the safer way
	// to run a relay that many people share, because the browser then keeps
	// their dashboards apart. It needs a wildcard DNS name and certificate.
	Subdomains bool
	// RegisterKey, when set, must be sent by a computer that wants to open a
	// room. It keeps a public relay from being used by strangers.
	RegisterKey string
	// MaxRooms bounds how many computers may be connected at once.
	// Zero means a sensible default.
	MaxRooms int
	// Logf receives a line for notable events. Nil discards them.
	Logf func(format string, args ...any)
}

// Config tells the tunnel how to reach the relay and the local dashboard.
type Config struct {
	// URL is the relay's address, for example "https://app.atrui.tech".
	URL string
	// Secret is this computer's private key to its room. It is created once
	// with NewSecret and kept in a file only the owner can read.
	Secret string
	// Upstream is where the local dashboard listens, for example
	// "http://127.0.0.1:3000".
	Upstream string
	// Key is the relay's registration key, when the relay asks for one.
	Key string
	// OnReady is called each time the tunnel is up, with the address people
	// should use. It may be nil.
	OnReady func(publicURL string)
	// OnState is called when the tunnel goes up or down. It may be nil.
	OnState func(State)
	// Logf receives a line for notable events. Nil discards them.
	Logf func(format string, args ...any)
}

// State is whether the tunnel is currently connected.
type State struct {
	Connected bool
	// Err explains why the last attempt ended, when it did not succeed.
	Err error
	// RetryIn is how long the tunnel waits before trying again.
	RetryIn time.Duration
}

// Server is the public half: an http.Handler to serve on the relay's address.
type Server interface {
	http.Handler
	// Rooms is how many computers are connected right now.
	Rooms() int
}

// The two entry points live in the implementation files:
//
//	NewServer(Options) Server
//	Connect(ctx, Config) error   // keeps reconnecting until ctx ends
//	NewSecret() string
//	RoomID(secret string) string
