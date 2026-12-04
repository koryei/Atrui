package share

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// entry is an invite as stored: with the fingerprint of its token.
type entry struct {
	Invite
	Fingerprint string `json:"fingerprint"`
}

type book struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	entries []entry
}

func open(path string, now func() time.Time) (*book, error) {
	b := &book{path: path, now: now}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return b, nil
	case err != nil:
		return nil, fmt.Errorf("read the invites: %w", err)
	}
	if err := json.Unmarshal(data, &b.entries); err != nil {
		return nil, fmt.Errorf("the invite file %s is damaged: %w. Delete it to remove every invite", path, err)
	}
	return b, nil
}

func fingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomString(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (b *book) Create(role Role, label string, ttl time.Duration) (Invite, string, error) {
	if role != Viewer && role != Collaborator {
		return Invite{}, "", fmt.Errorf("an invite is either %q or %q", Viewer, Collaborator)
	}
	token, err := randomString(24) // 192 bits: cannot be guessed
	if err != nil {
		return Invite{}, "", err
	}
	id, err := randomString(4)
	if err != nil {
		return Invite{}, "", err
	}
	inv := Invite{ID: id, Role: role, Label: label, Created: b.now()}
	if ttl > 0 {
		inv.Expires = inv.Created.Add(ttl)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = append(b.entries, entry{Invite: inv, Fingerprint: fingerprint(token)})
	if err := b.saveLocked(); err != nil {
		b.entries = b.entries[:len(b.entries)-1]
		return Invite{}, "", err
	}
	return inv, token, nil
}

func (b *book) Role(token string) Role {
	if token == "" {
		return None
	}
	want := fingerprint(token)
	b.mu.Lock()
	defer b.mu.Unlock()
	role := None
	for _, e := range b.entries {
		// Every entry is compared, so the time taken does not reveal how
		// close a guess came.
		if subtle.ConstantTimeCompare([]byte(e.Fingerprint), []byte(want)) == 1 && b.validLocked(e) {
			role = e.Role
		}
	}
	return role
}

func (b *book) validLocked(e entry) bool {
	return e.Expires.IsZero() || b.now().Before(e.Expires)
}

func (b *book) List() ([]Invite, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Invite
	for _, e := range b.entries {
		if b.validLocked(e) {
			out = append(out, e.Invite)
		}
	}
	return out, nil
}

func (b *book) Revoke(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, e := range b.entries {
		if e.ID == id {
			kept := append(append([]entry{}, b.entries[:i]...), b.entries[i+1:]...)
			previous := b.entries
			b.entries = kept
			if err := b.saveLocked(); err != nil {
				b.entries = previous
				return err
			}
			return nil
		}
	}
	return ErrNoSuchInvite
}

// saveLocked writes the book next to itself and renames, so a crash never
// leaves half a file. The file is private to its owner.
func (b *book) saveLocked() error {
	data, err := json.MarshalIndent(b.entries, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.path), ".invites-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), b.path)
}
