// Package share lets the person running Atrui invite others to its web
// dashboard. An invite is a long random token. Whoever holds it can open the
// dashboard from another computer or phone: a viewer can only look, a
// collaborator can also type new goals.
//
// Tokens are stored only as fingerprints (hashes), so the file on disk cannot
// be used to get in. The token itself is shown once, when it is made.
//
// This file is the package's whole public surface. Start with Open.
package share

import (
	"errors"
	"time"
)

// Role says what an invite lets someone do.
type Role string

// The roles, from least to most.
const (
	// None is what an unknown or revoked token gets.
	None Role = ""
	// Viewer may look at everything and change nothing.
	Viewer Role = "viewer"
	// Collaborator may look and also submit new goals.
	Collaborator Role = "collaborator"
)

// Invite is what is remembered about one token (never the token itself).
type Invite struct {
	// ID is a short name for the invite, used to revoke it.
	ID      string    `json:"id"`
	Role    Role      `json:"role"`
	Label   string    `json:"label,omitempty"`
	Created time.Time `json:"created"`
	// Expires is when the invite stops working; zero means never.
	Expires time.Time `json:"expires,omitzero"`
}

// Book is the set of invites for one project.
type Book interface {
	// Create makes a new invite and returns it with the token, which is
	// shown only this once. ttl of zero means the invite never expires.
	Create(role Role, label string, ttl time.Duration) (Invite, string, error)
	// Role says what the token may do right now (None if it may do nothing).
	Role(token string) Role
	// Lookup says whose invite a token is: the invite it belongs to, and true,
	// when the token is valid right now. The token itself is never returned.
	Lookup(token string) (Invite, bool)
	// List returns the invites that are still valid, oldest first.
	List() ([]Invite, error)
	// Revoke removes an invite by its ID.
	Revoke(id string) error
}

// ErrNoSuchInvite is returned by Revoke for an unknown ID.
var ErrNoSuchInvite = errors.New("no such invite")

// Open reads (or creates) the invite book kept in the file at path. Every
// change is saved at once, so a restart keeps the invites.
func Open(path string) (Book, error) { return open(path, time.Now) }
