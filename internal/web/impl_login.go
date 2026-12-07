package web

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// A dashboard reached from another computer needs a door. The passcode is that
// door: six digits, kept in a private file next to the session key, and only
// ever compared in constant time so the answer does not leak through timing.
//
// Six digits is one million combinations, which is only safe because guesses
// are throttled (see attempts): without a limit a script would walk the space
// in minutes.

// passcodeFile is the name of the file, inside the dashboard's state folder,
// that holds the code. The literal "off" in it disables the gate.
const passcodeFile = "passcode"

// passcodeDigits is the length of a code, and the space it is drawn from.
const passcodeDigits = 6

// Passcode is the six-digit code that guards the dashboard, and the state of
// the gate. It is safe to use from several requests at once.
type Passcode struct {
	path string

	mu   sync.Mutex
	code string
	off  bool
}

// NewPasscode opens (or creates) the passcode stored in dir. On first open a
// code is generated and written with mode 0600. A file containing "off"
// disables the gate for someone who only ever uses the machine locally.
func NewPasscode(dir string) (*Passcode, error) {
	if dir == "" {
		return nil, errors.New("a passcode needs a folder to live in")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot make %s: %w", dir, err)
	}
	p := &Passcode{path: filepath.Join(dir, passcodeFile)}
	if err := p.load(); err != nil {
		return nil, err
	}
	return p, nil
}

// load reads the file, making a fresh code when there is none (or when what is
// there is not a code anybody could type).
func (p *Passcode) load() error {
	raw, err := os.ReadFile(p.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		code, genErr := generatePasscode()
		if genErr != nil {
			return genErr
		}
		if err := p.save(code); err != nil {
			return err
		}
		p.code = code
		return nil
	case err != nil:
		return fmt.Errorf("cannot read %s: %w", p.path, err)
	}
	text := strings.TrimSpace(string(raw))
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.EqualFold(text, "off") {
		p.off, p.code = true, ""
		return nil
	}
	if code, ok := normalizePasscode(text); ok {
		p.code = code
		return nil
	}
	// The file holds something nobody could type (it was edited by hand, or
	// cut short). A gate with no working code would lock everyone out, so it is
	// replaced with a fresh one.
	code, genErr := generatePasscode()
	if genErr != nil {
		return genErr
	}
	if err := p.save(code); err != nil {
		return err
	}
	p.code = code
	return nil
}

// save writes the code (or "off") where only this user can read it.
func (p *Passcode) save(text string) error {
	file, err := os.OpenFile(p.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", p.path, err)
	}
	// The mode passed to OpenFile only applies when the file is new, so it is
	// set again in case an older copy was world-readable.
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.WriteString(text + "\n"); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// generatePasscode makes a uniformly random six-digit code, zeroes included.
func generatePasscode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("cannot make a passcode: %w", err)
	}
	return fmt.Sprintf("%0*d", passcodeDigits, n.Int64()), nil
}

// normalizePasscode reads a typed or pasted code: surrounding spaces and a
// leading "code:" label are dropped, and what is left must be exactly six
// digits. Anything else is not a code.
func normalizePasscode(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if rest, ok := cutPrefixFold(text, "code:"); ok {
		text = strings.TrimSpace(rest)
	}
	if len(text) != passcodeDigits {
		return "", false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return text, true
}

// cutPrefixFold is strings.CutPrefix without the case sensitivity, so "Code:"
// and "CODE:" are read the same as "code:".
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

// Code is the current code, or empty when the gate is off.
func (p *Passcode) Code() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code
}

// Off reports whether the gate is disabled.
func (p *Passcode) Off() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.off
}

// Rotate makes a new code, saves it, and returns it. Sessions already signed
// in stay signed in: they are signed with the session key, not with the code.
func (p *Passcode) Rotate() (string, error) {
	code, err := generatePasscode()
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.save(code); err != nil {
		return "", err
	}
	p.code, p.off = code, false
	return code, nil
}

// SetOff turns the gate off (or on again with a fresh code). It is what
// `atrui passcode off|on` calls.
func (p *Passcode) SetOff(off bool) (string, error) {
	if off {
		p.mu.Lock()
		defer p.mu.Unlock()
		if err := p.save("off"); err != nil {
			return "", err
		}
		p.code, p.off = "", true
		return "", nil
	}
	return p.Rotate()
}

// Check reports whether code is the stored one. A wrong answer takes the same
// time as a right one: the comparison is constant time, and every malformed
// code is refused before it can reach it.
func (p *Passcode) Check(code string) bool {
	want, ok := normalizePasscode(code)
	if !ok {
		return false
	}
	p.mu.Lock()
	stored, off := p.code, p.off
	p.mu.Unlock()
	if off || stored == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(stored)) == 1
}
