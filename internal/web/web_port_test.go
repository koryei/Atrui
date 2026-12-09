package web

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
)

func startOn(t *testing.T, addr string) (Server, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return StartServer(ctx, addr, fakeProvider{})
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return n
}

// The dashboard no longer fails to start because another program has its
// favourite port: with no address given, it takes the next free one.
func TestWithoutAnAddressTheDashboardFindsAFreePort(t *testing.T) {
	first, err := startOn(t, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := startOn(t, "")
	if err != nil {
		t.Fatalf("a second dashboard could not start while the first runs: %v", err)
	}
	a, b := portOf(t, first.Addr()), portOf(t, second.Addr())
	if a == b {
		t.Fatalf("both dashboards listen on port %d", a)
	}
	if want, _ := strconv.Atoi(DefaultPort); a < want {
		t.Errorf("first dashboard on port %d, below the default %d", a, want)
	}
	// Through loopback, as a person on this computer would reach it: the
	// listener's own address can be the wildcard, which is not a Host the
	// dashboard trusts as local.
	if body := mustGet(t, "http://127.0.0.1:"+strconv.Itoa(b)+"/api/status"); !strings.Contains(body, "{") {
		t.Errorf("the fallback dashboard does not answer: %q", body)
	}
}

// Every nearby port taken: the computer picks one, and Atrui still starts.
func TestWhenEveryNearbyPortIsTakenAnyFreePortIsUsed(t *testing.T) {
	first, _ := strconv.Atoi(DefaultPort)
	var held []net.Listener
	heldPort := map[int]bool{}
	t.Cleanup(func() {
		for _, l := range held {
			l.Close()
		}
	})
	for p := first; p <= first+FallbackPorts; p++ {
		// Held on the loopback address, which is where the dashboard looks for
		// a free port: taking the wildcard would not stop it there.
		if l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			held = append(held, l)
			heldPort[p] = true
		}
	}
	srv, err := startOn(t, "")
	if err != nil {
		t.Fatal(err)
	}
	got := portOf(t, srv.Addr())
	if got >= first && got <= first+FallbackPorts {
		if !heldPort[got] {
			// Another test in a parallel package has this port on a specific
			// address, so this test could not take it; nothing can be said.
			t.Skipf("port %d is held by another process, so it could not be taken here", got)
		}
		t.Errorf("listening on %d, which should have been taken", got)
	}
}

// An address asked for by name is never swapped for another: a busy port is
// reported so the person can choose, not guessed around.
func TestAnAddressGivenByNameIsNotChanged(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if _, err := startOn(t, taken.Addr().String()); err == nil {
		t.Fatal("a busy port that was asked for by name was silently replaced")
	}
}

func TestTheDefaultPortIsNotThe3000ManyToolsUse(t *testing.T) {
	if DefaultPort == "3000" || DefaultAddr != "127.0.0.1:"+DefaultPort {
		t.Errorf("DefaultPort %q, DefaultAddr %q", DefaultPort, DefaultAddr)
	}
	if n, _ := strconv.Atoi(DefaultPort); n >= 32768 || n < 1024 {
		t.Errorf("port %d is inside the range other programs are handed at random, or reserved", n)
	}
}

// The dashboard can start goals and ship code, so by default it must answer
// this computer only. A listener reachable from the whole network would let
// anyone on it try to sign in, and would make an unset passcode a wide-open
// dashboard.
func TestTheDashboardListensOnThisComputerOnlyByDefault(t *testing.T) {
	srv, err := startOn(t, "")
	if err != nil {
		t.Fatal(err)
	}
	host, _, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("the default dashboard listens on %q, want 127.0.0.1 only", host)
	}
}

func mustGet(t *testing.T, url string) string {
	t.Helper()
	_, body := get(t, url)
	return body
}
