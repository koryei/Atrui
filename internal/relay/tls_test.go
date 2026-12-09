package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A relay reached over HTTPS must tell the browser to stay on HTTPS, and must
// hand it cookies it can never send back over plain HTTP. The dashboard cannot
// do this itself: it only sees the relay's plain-HTTP hop on this computer.
func TestATLSRelayAsksForHTTPSAndSecuresCookies(t *testing.T) {
	h := http.Header{}
	h.Add("Set-Cookie", "atrui_token=x; Path=/; HttpOnly")
	h.Add("Set-Cookie", "atrui_session=y; Path=/; Secure")

	secureForVisitor(h, true)

	if got := h.Get("Strict-Transport-Security"); got != hstsValue {
		t.Errorf("Strict-Transport-Security = %q, want %q", got, hstsValue)
	}
	cookies := h.Values("Set-Cookie")
	if len(cookies) != 2 {
		t.Fatalf("cookies = %v, want both kept", cookies)
	}
	if !strings.Contains(cookies[0], "Secure") {
		t.Errorf("a plain cookie stayed plain: %q", cookies[0])
	}
	if strings.Count(cookies[1], "Secure") != 1 {
		t.Errorf("a cookie that was already Secure was changed: %q", cookies[1])
	}
}

// A relay reached directly, without TLS, must not promise HTTPS it cannot
// deliver, and must not add attributes that would break the browser's cookie.
func TestAPlainRelayLeavesTheAnswerAlone(t *testing.T) {
	h := http.Header{}
	h.Add("Set-Cookie", "atrui_token=x; Path=/")

	secureForVisitor(h, false)

	if got := h.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("Strict-Transport-Security = %q, want none over plain HTTP", got)
	}
	if got := h.Get("Set-Cookie"); strings.Contains(got, "Secure") {
		t.Errorf("cookie = %q, want no Secure over plain HTTP", got)
	}
}

// The limit on wrong pairing codes counts a caller by the connection it
// arrived on. Honouring a header it typed itself would let one guesser arrive
// as a new visitor for every try, which is what the limit exists to stop.
func TestAPairingGuessCannotChooseItsOwnVisitor(t *testing.T) {
	r := httptest.NewRequest("POST", redeemPath, nil)
	r.RemoteAddr = "203.0.113.9:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.4")

	direct := NewServer(Options{}).(*server)
	if got := direct.visitorOf(r); got != "203.0.113.9" {
		t.Errorf("a direct relay counted %q, want the connection's address", got)
	}

	// Behind a proxy the owner controls, the last entry is the one the proxy
	// itself added, and that is the person being counted.
	behind := NewServer(Options{TrustProxy: true}).(*server)
	if got := behind.visitorOf(r); got != "198.51.100.4" {
		t.Errorf("a relay behind a proxy counted %q, want the forwarded visitor", got)
	}
}
