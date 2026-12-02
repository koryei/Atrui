// Package pool is the seat registry: it knows every AI subscription seat,
// hands them out to agents, tracks how busy each one has been in the last five
// hours, and parks a seat on a cooldown timer when the provider answers with
// "429 too many requests". When a role runs out of seats, a reserve seat is
// swapped in automatically.
//
// This file is the package's whole public surface. Everything else lives in
// private impl_*.go files. Start with Load.
package pool

import (
	"errors"
	"time"
)

// Role says what kind of work a seat is meant for.
type Role string

// The roles a seat can have. Reserve seats are spares that any role may borrow.
const (
	RoleOrchestrator Role = "orchestrator"
	RoleDev          Role = "dev"
	RoleDesign       Role = "design"
	RoleQA           Role = "qa"
	RoleReserve      Role = "reserve"
)

// Provider names the AI command-line tool a seat is logged in to.
type Provider string

// The supported providers.
const (
	ProviderCodex  Provider = "codex"
	ProviderClaude Provider = "claude"
)

// State is what a seat is doing right now.
type State string

// The states a seat can be in. A seat that is cooling down wins over busy.
const (
	StateReady    State = "ready"
	StateBusy     State = "busy"
	StateCooldown State = "cooldown"
)

// UsageWindow is how far back "recent usage" looks.
const UsageWindow = 5 * time.Hour

// Seat is a read-only snapshot of one seat at the moment it was requested.
type Seat struct {
	ID       string   `json:"id"`
	Role     Role     `json:"role"`
	Provider Provider `json:"provider"`
	// Home is the seat's private folder holding its login. It is handed to the
	// agent CLI (CODEX_HOME / CLAUDE_CONFIG_DIR) so seats never share a login.
	Home  string `json:"home"`
	State State  `json:"state"`
	// CooldownUntil and CooldownReason are only set while State is cooldown.
	CooldownUntil  time.Time `json:"cooldown_until,omitzero"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`
	// UsageInWindow counts how many times the seat was handed out within
	// UsageWindow.
	UsageInWindow int       `json:"usage_in_window"`
	LastUsedAt    time.Time `json:"last_used_at,omitzero"`
}

// Pool is the seat registry. All methods are safe for concurrent use.
type Pool interface {
	// AcquireSeat reserves the least-used free seat for role and marks it
	// busy. If every seat of that role is busy or cooling down, a reserve
	// seat is used instead. It returns ErrNoSeatAvailable if none is free.
	AcquireSeat(role Role) (Seat, error)

	// MarkCooldown parks a seat until the given time, usually after the
	// provider answered 429. The seat is not handed out again until then.
	MarkCooldown(seatID string, until time.Time, reason string) error

	// ReleaseSeat tells the pool the agent is finished with the seat. It is
	// safe to call more than once.
	ReleaseSeat(seatID string) error

	// HotSwap is the failover step for a seat that just hit its rate limit.
	// In one go it parks failedSeatID until `until`, frees it, and returns a
	// replacement for role (a reserve seat if the role has none left). If no
	// replacement exists it returns ErrNoSeatAvailable, but the failing seat
	// stays parked, so the caller can simply put the ticket back on the queue.
	HotSwap(failedSeatID string, role Role, until time.Time, reason string) (Seat, error)

	// ListSeats returns a snapshot of every seat in roster order.
	ListSeats() []Seat

	// Close releases the database behind a persistent pool. It does nothing
	// for an in-memory pool.
	Close() error
}

// OpenOptions configures Open.
type OpenOptions struct {
	// DBPath is the SQLite file that remembers seat state between runs.
	DBPath string
	// ResetBusy clears "busy" flags left over from a previous run that died.
	// Only the daemon that actually hands out seats should set it; read-only
	// commands such as `atrui seats` must not, or they would wipe the flags of
	// a daemon that is running right now.
	ResetBusy bool
}

// Errors returned by a Pool. Test for them with errors.Is.
var (
	ErrNoSeatAvailable = errors.New("no seat available")
	ErrUnknownSeat     = errors.New("unknown seat")
	ErrInvalidCooldown = errors.New("cooldown must end in the future")
)
