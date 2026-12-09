package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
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
	// key signs session cookies. It is read from disk on first use.
	key []byte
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

// A session is what a signed-in browser carries: a random token, the moment it
// expires, and a signature over both. It is stateless on purpose, so a daemon
// restart does not sign everybody out. The signature key is separate from the
// passcode, so rotating the code does not invalidate sessions already in use.

const (
	// sessionCookie is the cookie a signed-in browser sends back.
	sessionCookie = "atrui_session"
	// sessionKeyFile holds the signature key, next to the passcode.
	sessionKeyFile = "session.key"
	// sessionDuration is how long a sign-in lasts.
	sessionDuration = 30 * 24 * time.Hour
)

// NewSession makes a signed session for now and returns its cookie value and
// expiry. The value is self-contained: whoever holds it needs no server state
// to be checked.
func (p *Passcode) NewSession(now time.Time) (token string, expiry time.Time, err error) {
	key, err := p.sessionKey()
	if err != nil {
		return "", time.Time{}, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("cannot make a session: %w", err)
	}
	expiry = now.Add(sessionDuration)
	return signSession(key, base64.RawURLEncoding.EncodeToString(raw), expiry), expiry, nil
}

// Session reports whether a cookie value is a session this dashboard signed,
// and whether it is still valid at now. The expiry is read from the signed
// payload, never from the cookie's own attributes, which a browser could edit.
func (p *Passcode) Session(token string, now time.Time) bool {
	key, err := p.sessionKey()
	if err != nil {
		return false
	}
	return checkSession(key, token, now)
}

// signSession binds a token to its expiry. The payload is readable (the expiry
// has to be), but only the holder of the key can make a new valid one.
func signSession(key []byte, token string, expiry time.Time) string {
	stamp := strconv.FormatInt(expiry.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(token + "|" + stamp))
	return token + "." + stamp + "." + hex.EncodeToString(mac.Sum(nil))
}

// checkSession verifies a signed session and its expiry.
func checkSession(key []byte, value string, now time.Time) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] == "" {
		return false
	}
	unix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || !time.Unix(unix, 0).After(now) {
		return false
	}
	want := signSession(key, parts[0], time.Unix(unix, 0))
	return hmac.Equal([]byte(want), []byte(value))
}

// sessionKey loads the signature key, making one on first use. It is cached
// after the first read.
func (p *Passcode) sessionKey() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.key != nil {
		return p.key, nil
	}
	dir := filepath.Dir(p.path)
	path := filepath.Join(dir, sessionKeyFile)
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		key, decErr := hex.DecodeString(strings.TrimSpace(string(raw)))
		if decErr != nil || len(key) < 16 {
			return nil, fmt.Errorf("%s does not hold a session key; delete it to sign everyone in again", path)
		}
		p.key = key
		return key, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("cannot make a session key: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot write %s: %w", path, err)
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return nil, err
	}
	if _, err := file.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		file.Close()
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	p.key = key
	return key, nil
}

// serveLogin checks a typed code and, when it is right, sets the session
// cookie. It is the only mutating route a visitor without a session may reach.
func serveLogin(w http.ResponseWriter, r *http.Request, p *Passcode, tries *attempts) {
	if p == nil || p.Off() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this dashboard has no passcode gate"})
		return
	}
	if !sameOriginJSON(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this request did not come from the dashboard"})
		return
	}
	ip := clientKey(r)
	if ok, wait := tries.Allow(ip); !ok {
		seconds := int(wait.Seconds() + 0.999)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":               fmt.Sprintf("too many wrong codes; try again in %d seconds", seconds),
			"retry_after_seconds": seconds,
		})
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		tries.Release(ip)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send {\"code\": \"123456\"}"})
		return
	}
	if !p.Check(body.Code) {
		tries.Fail(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that code is not right"})
		return
	}
	tries.Clear(ip)
	token, expiry, err := p.NewSession(time.Now())
	if err != nil {
		log.Printf("dashboard login failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the sign-in could not be saved"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Expires: expiry, MaxAge: int(sessionDuration.Seconds()),
		// A session that arrives through the relay travels over HTTPS, so the
		// browser must never send it anywhere unencrypted either.
		Secure: secureRequest(r),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "role": string(roleOwner)})
}

// serveLogout forgets the session and invite cookies. The session itself stays
// valid until it expires (it is stateless), so the cookie is what is cleared;
// the invite cookie is a credential too, and leaving it behind would keep the
// same role signed in on a shared machine.
func serveLogout(w http.ResponseWriter, r *http.Request) {
	for _, name := range []string{sessionCookie, tokenCookie} {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", HttpOnly: true,
			SameSite: http.SameSiteStrictMode, MaxAge: -1,
			// The clearing cookie must carry the same attributes as the one it
			// replaces, or a browser that stored a Secure cookie keeps it.
			Secure: secureRequest(r),
		})
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Six digits is a million combinations, so the gate is only as strong as the
// limit on guesses. Five wrong codes from one address lock it for a minute,
// and every further wrong code doubles that, up to an hour.
const (
	attemptsFree    = 5
	attemptsLock    = 60 * time.Second
	attemptsMaxLock = time.Hour
	// Quiet addresses are forgotten past these, so unauthenticated traffic
	// cannot grow the table without bound.
	attemptsKeep   = 1024
	attemptsForget = time.Hour
)

// attemptRecord is what is remembered about one address.
type attemptRecord struct {
	failures int
	// pending counts tries that were allowed and have not answered yet, so a
	// burst sent at once cannot get more guesses than the limit allows.
	pending     int
	lockedUntil time.Time
	seen        time.Time
}

// attempts limits passcode guesses per address. The clock is supplied so the
// lock can be tested without waiting a minute.
type attempts struct {
	mu   sync.Mutex
	now  func() time.Time
	byIP map[string]*attemptRecord
}

func newAttempts(now func() time.Time) *attempts {
	return &attempts{now: now, byIP: map[string]*attemptRecord{}}
}

// Allow says whether this address may try a code now, and if not, how long is
// left. It is consulted before the code is checked, so a correct code during a
// lock is still refused. A try it allows is counted until Fail, Release or
// Clear answers for it.
func (a *attempts) Allow(key string) (bool, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.prune(now)
	rec := a.byIP[key]
	if rec == nil {
		rec = &attemptRecord{}
		a.byIP[key] = rec
	}
	// An address that has been quiet for a whole hour starts again. This is the
	// only way a failure count is forgiven without a right code: a lock that
	// merely ran out must not restart the count, or the doubling would never
	// happen and one address could try five codes a minute forever.
	if !rec.seen.IsZero() && now.Sub(rec.seen) > attemptsForget {
		rec.failures, rec.lockedUntil = 0, time.Time{}
	}
	rec.seen = now
	if left := rec.lockedUntil.Sub(now); left > 0 {
		return false, left.Round(time.Second)
	}
	// The lock has run out, so one more try is allowed. The failure count
	// stays, so a wrong code here doubles the wait instead of starting over.
	justUnlocked := !rec.lockedUntil.IsZero()
	if justUnlocked {
		rec.lockedUntil = time.Time{}
	}
	if !justUnlocked && rec.failures+rec.pending >= attemptsFree {
		// Every free try is spent or still in flight.
		return false, time.Second
	}
	rec.pending++
	return true, 0
}

// Fail records a wrong code, locking the address once there have been too
// many.
func (a *attempts) Fail(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec := a.byIP[key]
	if rec == nil {
		rec = &attemptRecord{}
		a.byIP[key] = rec
	}
	rec.seen = a.now()
	if rec.pending > 0 {
		rec.pending--
	}
	rec.failures++
	if rec.failures < attemptsFree {
		return
	}
	lock := attemptsLock
	for i := attemptsFree; i < rec.failures && lock < attemptsMaxLock; i++ {
		lock *= 2
	}
	if lock > attemptsMaxLock {
		lock = attemptsMaxLock
	}
	rec.lockedUntil = a.now().Add(lock)
}

// Release gives back a try that was allowed but never checked a code (a
// malformed request, say).
func (a *attempts) Release(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if rec := a.byIP[key]; rec != nil && rec.pending > 0 {
		rec.pending--
	}
}

// Clear forgets an address's failures, which is what a right code does.
func (a *attempts) Clear(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.byIP, key)
}

// prune forgets quiet addresses once the table has grown past its soft cap.
func (a *attempts) prune(now time.Time) {
	if len(a.byIP) <= attemptsKeep {
		return
	}
	for key, rec := range a.byIP {
		if rec.pending == 0 && !rec.lockedUntil.After(now) && now.Sub(rec.seen) > attemptsForget {
			delete(a.byIP, key)
		}
	}
}

// clientIP is the address a request came from, taken from the connection
// itself. Forwarding headers are ignored here on purpose: they are written by
// the caller, so trusting them would let a guesser pick a fresh identity for
// every try. The one exception is the relay on this computer, handled in
// clientKey.
// relayVisitor returns the visitor the relay wrote into X-Forwarded-For, when
// the request came from the relay running on this computer. A request from
// anywhere else is not believed: it writes its own headers, and its own address
// is what counts for it. Only a local process can connect over loopback, and a
// local process is already the owner, so reading the header here gives away
// nothing that was not already possible.
func relayVisitor(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	ip := net.ParseIP(peer)
	if ip == nil || !ip.IsLoopback() {
		return ""
	}
	// A forwarding chain reads "visitor, proxy1, proxy2": the left-hand entry
	// is the visitor the relay itself saw.
	first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
	first = strings.TrimSpace(first)
	if net.ParseIP(first) == nil {
		return ""
	}
	return first
}

// secureRequest says whether the browser reached the dashboard over HTTPS.
// A direct connection is plain HTTP on this computer. Through the relay the
// browser's side is TLS while the tunnel talks plain HTTP to the dashboard, so
// the relay says so in X-Forwarded-Proto.
func secureRequest(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientKey is what a guess is counted against. One IPv6 host can pick a fresh
// address out of its /64 for every try, so the whole /64 shares one record; an
// IPv4 address is its own.
//
// Through the relay every visitor reaches the dashboard on the relay's own
// loopback connection, so counting by the socket would let one guesser lock out
// everyone else using that relay. The relay strips whatever the browser sent
// and writes down the visitor it saw, so for a loopback connection that header
// names the visitor, and is what gets counted.
func clientKey(r *http.Request) string {
	host := clientIP(r)
	if visitor := relayVisitor(r); visitor != "" {
		host = visitor
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}
