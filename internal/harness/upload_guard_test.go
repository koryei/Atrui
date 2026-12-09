package harness

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The addresses an upload must never reach. Each of these is somewhere a
// server-side request forgery would want to go: this computer, a private
// network, a cloud metadata service, or a documenting/benchmarking range that
// belongs to nobody.
func TestAnUploadOnlyGoesToPublicAddresses(t *testing.T) {
	refused := []string{
		"127.0.0.1",       // this computer
		"::1",             // this computer, again
		"10.0.0.5",        // a private network
		"172.16.4.1",      // a private network
		"192.168.1.1",     // a home router's admin page
		"169.254.169.254", // the cloud metadata service
		"100.64.0.1",      // carrier-grade NAT
		"0.0.0.0",         // "this network"
		"fd00::1",         // unique local
		"fe80::1",         // link-local
		"224.0.0.1",       // multicast
	}
	for _, address := range refused {
		if publicAddress(net.ParseIP(address)) {
			t.Errorf("%s was treated as a public address", address)
		}
	}

	allowed := []string{"93.184.215.14", "1.1.1.1", "2606:4700::1111"}
	for _, address := range allowed {
		if !publicAddress(net.ParseIP(address)) {
			t.Errorf("%s was refused, but it is a public address", address)
		}
	}
	if publicAddress(nil) {
		t.Error("a nil address was treated as public")
	}
}

// The refusal happens in the dialer, after a name has been resolved: a name
// that resolves to this computer is refused even though the name looks
// harmless.
func TestTheUploadDialerRefusesAPrivateAddress(t *testing.T) {
	_, err := uploadDialer().DialContext(context.Background(), "tcp", "127.0.0.1:9")
	if err == nil {
		t.Fatal("the upload dialer connected to this computer")
	}
	if !strings.Contains(err.Error(), "not a public address") {
		t.Errorf("error = %v, want a refusal naming the address", err)
	}
}

// A cross-host upload address gets the guarded dialer; an address on AgentRun's
// own host keeps the plain client, because that is where the key already goes.
func TestOnlyACrossHostUploadGetsTheGuardedDialer(t *testing.T) {
	c := &arClient{http: &http.Client{}, base: "https://api.agentrun.ai/v2", key: "k"}

	same, err := url.Parse("https://api.agentrun.ai/v2/files/abc")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.uploadClient(same); got != c.http {
		t.Error("an upload on AgentRun's own host was given the guarded dialer")
	}

	other, err := url.Parse("https://storage.example/abc")
	if err != nil {
		t.Fatal(err)
	}
	guarded := c.uploadClient(other)
	if guarded == c.http {
		t.Fatal("an upload to another host kept the plain client")
	}
	if guarded.Transport == nil || guarded.Transport.(*http.Transport).DialContext == nil {
		t.Error("the guarded client has no dialer to check")
	}
}

// A harness pointed at a loopback AgentRun is a test or a local mock. Its
// storage host is on the same computer by design, so the guard would only get
// in the way of something the person running it already started.
func TestALoopbackEndpointMayUploadToItsOwnStorageHost(t *testing.T) {
	c := &arClient{http: &http.Client{}, base: "http://127.0.0.1:8080/v2", key: "k"}
	target, err := url.Parse("http://127.0.0.1:8099/upload/abc")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.uploadClient(target); got != c.http {
		t.Error("a local harness was given the guarded dialer")
	}
}

// An upload method chosen by the answer could turn the upload into a request of
// the answer's choosing, so only the two a file upload uses are allowed.
func TestAnUploadMethodMustBePutOrPost(t *testing.T) {
	c := &arClient{http: &http.Client{}, base: "https://api.agentrun.ai/v2", key: "k"}
	for _, method := range []string{"DELETE", "PATCH", "GET"} {
		var up fileUpload
		up.Upload.Method = method
		up.Upload.URL = "https://storage.example/abc"
		err := c.sendBytesOnce(context.Background(), up, []byte("bytes"))
		if err == nil || !strings.Contains(err.Error(), "not PUT or POST") {
			t.Errorf("method %s: error = %v, want a refusal", method, err)
		}
	}
}

// The provider's answer is final: following a redirect is the cheapest way to
// send the account key to an address nobody intended.
func TestTheGatewayNeverFollowsARedirect(t *testing.T) {
	a := newGatewayAdapter()
	err := a.client.CheckRedirect(&http.Request{}, nil)
	if !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("CheckRedirect = %v, want the redirect left unfollowed", err)
	}
}
