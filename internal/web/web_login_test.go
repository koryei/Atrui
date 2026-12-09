package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// sixDigits is what a passcode always looks like: exactly six digits.
var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

func TestPasscodeGeneratesSixDigitsOnFirstOpen(t *testing.T) {
	dir := t.TempDir()

	p, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if code := p.Code(); !sixDigits.MatchString(code) {
		t.Fatalf("Code() = %q, want six digits", code)
	}

	// Opening it again reads the same code rather than making a new one: a
	// person who notes it down keeps it until they rotate it.
	again, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Code() != p.Code() {
		t.Errorf("reopened code %q, want %q", again.Code(), p.Code())
	}
}

func TestPasscodeCheckAcceptsOnlyTheStoredCode(t *testing.T) {
	p, err := NewPasscode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	code := p.Code()

	if !p.Check(code) {
		t.Errorf("Check(%q) = false, want true", code)
	}
	if p.Check("000000") && code != "000000" {
		t.Error("Check accepted a code that is not the stored one")
	}
	// A code pasted from a message still works, with spaces or a "code:" label.
	if !p.Check("  code: " + code + " ") {
		t.Errorf("Check with a pasted label = false, want true")
	}
}

func TestPasscodeRotateReplacesTheCodeAndTheOldOneStopsWorking(t *testing.T) {
	p, err := NewPasscode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := p.Code()

	fresh, err := p.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	if !sixDigits.MatchString(fresh) {
		t.Fatalf("Rotate() = %q, want six digits", fresh)
	}
	if fresh == old {
		t.Errorf("Rotate() returned the old code %q", old)
	}
	if p.Check(old) {
		t.Error("the old code still works after a rotate")
	}
	if !p.Check(fresh) {
		t.Error("the new code does not work")
	}
}

func TestPasscodeOffDisablesTheGate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "passcode"), []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	p, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Off() {
		t.Fatal("Off() = false, want true for a passcode file containing off")
	}
	if p.Code() != "" {
		t.Errorf("Code() = %q while off, want empty", p.Code())
	}
	if p.Check("123456") {
		t.Error("Check accepted a code while the gate is off")
	}
}

func TestPasscodeRejectsNonSixDigitCodesAndKeepsTheFilePrivate(t *testing.T) {
	dir := t.TempDir()
	p, err := NewPasscode(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"12345", "1234567", "abcdef", "", "code:"} {
		if p.Check(bad) {
			t.Errorf("Check(%q) = true, want false", bad)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "passcode"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("passcode file mode = %o, want 600", mode)
	}
}

// startLoginServer runs a dashboard guarded by a passcode, with an optional
// invite book, and returns its address and the passcode.
func startLoginServer(t *testing.T, extra Options) (string, *Passcode) {
	t.Helper()
	p, err := NewPasscode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extra.Passcode = p
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, extra)
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr(), p
}

// sessionOf returns the session cookie set by a response, if any.
func sessionOf(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	return nil
}

func TestLoginSetsAnHttpOnlyStrictCookieAndGrantsOwner(t *testing.T) {
	base, p := startLoginServer(t, Options{})

	resp, _ := do(t, "POST", base+"/api/login", "", `{"code":"`+p.Code()+`"}`, true, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login: status %d, want 200", resp.StatusCode)
	}
	session := sessionOf(resp)
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode || session.Path != "/" {
		t.Fatalf("session cookie = %+v, want HttpOnly, SameSite=Strict, Path=/", session)
	}

	me, body := do(t, "GET", base+"/api/me", "", "", true, map[string]string{"Cookie": sessionCookie + "=" + session.Value})
	if me.StatusCode != http.StatusOK || !strings.Contains(body, `"owner"`) {
		t.Errorf("after login: %d %q, want the owner role", me.StatusCode, body)
	}
}

func TestLoginWithTheWrongCodeSetsNoCookie(t *testing.T) {
	base, p := startLoginServer(t, Options{})

	wrong := "000000"
	if p.Code() == wrong {
		wrong = "111111"
	}
	resp, _ := do(t, "POST", base+"/api/login", "", `{"code":"`+wrong+`"}`, true, nil)

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", resp.StatusCode)
	}
	if c := sessionOf(resp); c != nil {
		t.Errorf("a wrong code set a session cookie: %+v", c)
	}
}

func TestSessionSurvivesANewPasscodeValueButNotExpiry(t *testing.T) {
	p, err := NewPasscode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	token, expiry, err := p.NewSession(now)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Session(token, now) {
		t.Fatal("a fresh session is not valid")
	}
	if _, err := p.Rotate(); err != nil {
		t.Fatal(err)
	}
	if !p.Session(token, now) {
		t.Error("rotating the code signed the person out; sessions are signed with the key, not the code")
	}
	if p.Session(token, expiry.Add(time.Second)) {
		t.Error("an expired session was accepted")
	}
	if p.Session(token+"x", now) {
		t.Error("a tampered session was accepted")
	}
}

func TestGuardTreatsAValidSessionAsOwnerEvenWhenProxied(t *testing.T) {
	base, p := startLoginServer(t, Options{})
	token, _, err := p.NewSession(time.Now())
	if err != nil {
		t.Fatal(err)
	}

	with, _ := do(t, "GET", base+"/api/status", "", "", true, map[string]string{"Cookie": sessionCookie + "=" + token})
	without, _ := do(t, "GET", base+"/api/status", "", "", true, nil)
	// The shell must load without a session, or the login screen could never
	// appear.
	shell, _ := do(t, "GET", base+"/", "", "", true, nil)

	if with.StatusCode != http.StatusOK {
		t.Errorf("with a session: %d, want 200", with.StatusCode)
	}
	if without.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session: %d, want 401", without.StatusCode)
	}
	if shell.StatusCode != http.StatusOK {
		t.Errorf("the login screen itself: %d, want 200", shell.StatusCode)
	}
}

func TestGuardStillRefusesAnInviteViewerForOwnerOnlyActions(t *testing.T) {
	base, _ := startLoginServer(t, Options{Access: tokens{"view-token": "viewer"}, Actions: &recorder{}})

	me, body := do(t, "GET", base+"/api/me", "view-token", "", true, nil)
	add, _ := do(t, "POST", base+"/api/goals", "view-token", `{"text":"x"}`, true, nil)

	if me.StatusCode != http.StatusOK || !strings.Contains(body, `"viewer"`) {
		t.Errorf("a viewer's /api/me: %d %q", me.StatusCode, body)
	}
	if add.StatusCode != http.StatusForbidden {
		t.Errorf("a viewer adding a goal: %d, want 403", add.StatusCode)
	}
}

func TestFiveWrongCodesLockTheAddress(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })

	for i := 0; i < 5; i++ {
		if ok, _ := a.Allow("203.0.113.9"); !ok {
			t.Fatalf("locked after %d failures, want 5", i)
		}
		a.Fail("203.0.113.9")
	}
	ok, wait := a.Allow("203.0.113.9")
	if ok {
		t.Fatal("five wrong codes did not lock the address")
	}
	if wait < 55*time.Second || wait > 61*time.Second {
		t.Errorf("wait = %v, want about a minute", wait)
	}
}

func TestACorrectCodeDuringALockIsRefused(t *testing.T) {
	base, p := startLoginServer(t, Options{})
	wrong := "000000"
	if p.Code() == wrong {
		wrong = "111111"
	}
	for i := 0; i < 5; i++ {
		do(t, "POST", base+"/api/login", "", `{"code":"`+wrong+`"}`, true, nil)
	}

	// The right code is refused too: checking it first would let a guesser
	// learn from the timing which digits are right.
	resp, body := do(t, "POST", base+"/api/login", "", `{"code":"`+p.Code()+`"}`, true, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("a correct code during a lock: %d %q, want 429", resp.StatusCode, body)
	}
	if c := sessionOf(resp); c != nil {
		t.Error("a locked attempt set a session cookie")
	}
}

func TestTheLockClearsAndSaysHowLongIsLeft(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		a.Fail("203.0.113.9")
	}

	if _, wait := a.Allow("203.0.113.9"); wait <= 0 {
		t.Fatalf("wait = %v, want a positive time left", wait)
	}
	// A sixth failure doubles the lock.
	a.Fail("203.0.113.9")
	if _, wait := a.Allow("203.0.113.9"); wait < 110*time.Second {
		t.Errorf("after a sixth failure wait = %v, want about two minutes", wait)
	}
	now = now.Add(2*time.Minute + time.Second)
	if ok, wait := a.Allow("203.0.113.9"); !ok || wait != 0 {
		t.Errorf("after the lock expired: ok=%v wait=%v, want allowed", ok, wait)
	}
}

func TestOneAddressLockingDoesNotLockAnother(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		a.Fail("203.0.113.9")
	}

	if ok, _ := a.Allow("198.51.100.4"); !ok {
		t.Error("a different address was locked out too")
	}
}

func TestABurstCannotGetMoreGuessesThanTheLimit(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	allowed := 0
	for i := 0; i < 20; i++ {
		if ok, _ := a.Allow("203.0.113.9"); ok {
			allowed++
		}
	}
	if allowed != attemptsFree {
		t.Errorf("%d tries allowed at once, want %d: a burst must not get more guesses than the limit", allowed, attemptsFree)
	}
}

func TestAReleasedTryIsGivenBack(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	for i := 0; i < attemptsFree*3; i++ {
		if ok, _ := a.Allow("203.0.113.9"); !ok {
			t.Fatalf("try %d was refused after released tries", i)
		}
		a.Release("203.0.113.9")
	}
}

func TestTheCountStartsAgainAfterAnHourOfQuiet(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		a.Allow("203.0.113.9")
		a.Fail("203.0.113.9")
	}
	now = now.Add(time.Hour + time.Second)
	// A whole hour with no tries is what forgiveness looks like: the address
	// gets its free tries back. Without this, a forgotten passcode would leave
	// someone locked out for good.
	for i := 0; i < 4; i++ {
		if ok, _ := a.Allow("203.0.113.9"); !ok {
			t.Fatalf("try %d after the quiet hour was refused", i)
		}
		a.Fail("203.0.113.9")
	}
	if ok, _ := a.Allow("203.0.113.9"); !ok {
		t.Error("the count did not start again after the quiet hour")
	}
}

// A lock that merely ran out must not hand back five fresh guesses. If it did,
// a guesser would get five codes a minute forever and the doubling would never
// happen; the wait now doubles with every further wrong code.
func TestEachFurtherWrongCodeDoublesTheWait(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	const addr = "203.0.113.9"

	for i := 0; i < attemptsFree; i++ {
		if ok, _ := a.Allow(addr); !ok {
			t.Fatalf("try %d was refused before any lock", i)
		}
		a.Fail(addr)
	}

	for _, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		ok, wait := a.Allow(addr)
		if ok {
			t.Fatalf("the address was allowed through a %v lock", want)
		}
		if wait <= want-time.Minute || wait > want {
			t.Fatalf("wait = %v, want about %v", wait, want)
		}
		now = now.Add(want + time.Second)
		if ok, _ := a.Allow(addr); !ok {
			t.Fatalf("no try was allowed after the %v lock ran out", want)
		}
		a.Fail(addr)
	}
}

// Through the relay every visitor reaches the dashboard on the relay's own
// loopback connection. Counting by that address would let five wrong codes from
// one household lock out every other visitor of the same relay, so the visitor
// the relay names is what counts.
func TestRelayVisitorsAreCountedApart(t *testing.T) {
	viaRelay := func(visitor string) string {
		r := &http.Request{RemoteAddr: "127.0.0.1:5555", Header: http.Header{}}
		r.Header.Set("X-Forwarded-For", visitor)
		return clientKey(r)
	}
	one, other := viaRelay("203.0.113.9"), viaRelay("198.51.100.4")
	if one == other {
		t.Fatalf("two relay visitors share one record: %q", one)
	}
	if one != "203.0.113.9" {
		t.Errorf("the relay visitor was counted as %q", one)
	}

	now := time.Unix(1_700_000_000, 0)
	a := newAttempts(func() time.Time { return now })
	for i := 0; i < attemptsFree; i++ {
		a.Fail(one)
	}
	if ok, _ := a.Allow(one); ok {
		t.Error("one relay visitor's failures did not lock that visitor")
	}
	if ok, _ := a.Allow(other); !ok {
		t.Error("one relay visitor's failures locked out another")
	}
}

// A request that did not come from the relay on this computer is not believed
// about where it came from: it writes its own forwarding header.
func TestAForeignRequestCannotChooseItsOwnKey(t *testing.T) {
	r := &http.Request{RemoteAddr: "198.51.100.7:5555", Header: http.Header{}}
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := clientKey(r); got != "198.51.100.7" {
		t.Fatalf("key = %q, want the connection's own address", got)
	}
}

// A session handed out over HTTPS must never travel back over plain HTTP, so
// the cookie is marked Secure when the relay says the browser used TLS.
func TestASessionFromTheRelayIsSecure(t *testing.T) {
	base, p := startLoginServer(t, Options{})
	next := `{"code":"` + p.Code() + `"}`

	plain, _ := do(t, "POST", base+"/api/login", "", next, false, nil)
	if c := sessionOf(plain); c == nil || c.Secure {
		t.Errorf("a session over plain HTTP: %+v, want no Secure flag", c)
	}

	secure, _ := do(t, "POST", base+"/api/login", "", next, true, map[string]string{"X-Forwarded-Proto": "https"})
	if c := sessionOf(secure); c == nil || !c.Secure {
		t.Errorf("a session over HTTPS: %+v, want Secure", c)
	}
}

func TestOneIPv6HostIsOneAddress(t *testing.T) {
	key := func(addr string) string {
		return clientKey(&http.Request{RemoteAddr: addr})
	}
	one := key("[2001:db8:1:2::1]:1234")
	two := key("[2001:db8:1:2:aaaa::9]:1234")
	other := key("[2001:db8:1:3::1]:1234")
	if one != two {
		t.Errorf("two addresses of one host are counted apart: %q and %q", one, two)
	}
	if one == other {
		t.Errorf("different /64s share one record: %q", one)
	}
	if got := key("203.0.113.9:1234"); got != "203.0.113.9" {
		t.Errorf("an IPv4 address became %q", got)
	}
}
