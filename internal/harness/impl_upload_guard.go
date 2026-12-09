package harness

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// AgentRun decides where a file's bytes go: it answers "send them to this
// address", and that address is usually on its storage host rather than its API
// host. An address chosen by somebody else is where a server-side request
// forgery begins — point it at a router's admin page, at a cloud metadata
// service, or at another program that listens only on this computer, and the
// upload becomes a request the person never made.
//
// So a cross-host upload address must resolve to a public address. The check
// runs inside the dialer, after the name is resolved and before the connection
// is opened, which is the only place it cannot be worked around: a hostname
// that resolves to 127.0.0.1 or 10.0.0.5 is refused even though the name looks
// harmless, and DNS cannot be swapped in between the check and the connection.

// nonPublicPrefixes are the ranges an upload must never reach. The list is
// spelled out rather than relying only on net.IP's own predicates because
// several of these (the cloud metadata range, the carrier-grade NAT range, the
// documentation ranges) are global unicast addresses that net.IP calls public.
var nonPublicPrefixes = buildNonPublicPrefixes()

func buildNonPublicPrefixes() []*net.IPNet {
	list := []string{
		"0.0.0.0/8",       // "this network"
		"10.0.0.0/8",      // private
		"100.64.0.0/10",   // carrier-grade NAT, where some metadata services live
		"127.0.0.0/8",     // this computer
		"169.254.0.0/16",  // link-local, including 169.254.169.254
		"172.16.0.0/12",   // private
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation
		"192.168.0.0/16",  // private
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"224.0.0.0/4",     // multicast
		"240.0.0.0/4",     // reserved, including broadcast
		"::/128",          // unspecified
		"::1/128",         // this computer
		"100::/64",        // discard-only
		"2001:db8::/32",   // documentation
		"fc00::/7",        // unique local
		"fe80::/10",       // link-local
		"ff00::/8",        // multicast
	}
	nets := make([]*net.IPNet, 0, len(list))
	for _, cidr := range list {
		_, block, err := net.ParseCIDR(cidr)
		if err != nil {
			panic("harness: bad non-public prefix " + cidr)
		}
		nets = append(nets, block)
	}
	return nets
}

// publicAddress says whether an upload may be sent to this address.
func publicAddress(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, block := range nonPublicPrefixes {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

// uploadConnectWait is how long the upload dialer waits for one address. Uploads
// are one large write to a nearby storage host, not a long conversation.
const uploadConnectWait = 15 * time.Second

// uploadDialer connects to upload addresses, and to nothing that is not public.
func uploadDialer() *net.Dialer {
	return &net.Dialer{
		Timeout: uploadConnectWait,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("the upload address %q is not an address", host)
			}
			if !publicAddress(ip) {
				return fmt.Errorf("refusing to send a file to %s: it is not a public address", host)
			}
			return nil
		},
	}
}

// uploadClient is the client for one upload. When the address is on AgentRun's
// own host nothing changes. When it is somewhere else, it gets a dialer that
// will not reach a private address — unless AgentRun itself was configured on a
// loopback address, which only a test or a local mock does, and where there is
// then nothing to reach that the person running it did not start themselves.
func (c *arClient) uploadClient(target *url.URL) *http.Client {
	base, err := url.Parse(c.base)
	if err != nil || target.Host == base.Host || loopbackName(base.Hostname()) {
		return c.http
	}
	clone := *c.http
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return uploadDialer().DialContext(ctx, network, addr)
	}
	clone.Transport = transport
	return &clone
}

// loopbackName says whether a configured endpoint names this computer.
func loopbackName(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
