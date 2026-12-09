package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/koryei/atrui/internal/relay"
)

// runRelay is `atrui relay`: it connects this computer's dashboard to a relay,
// so a phone or any browser can open it from anywhere. The connection goes
// outward from this computer, so no port is opened and no router is changed.
func runRelay(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("relay", stderr)
	url := flags.String("url", "", "the relay to use (default "+defaultRelayURL+", or the one used last time)")
	key := flags.String("key", os.Getenv("ATRUI_RELAY_KEY"), "the relay's registration key, if it asks for one")
	upstream := flags.String("upstream", "", "where the dashboard listens (default: found automatically)")
	if err := parseFlags(flags, args); err != nil {
		return err
	}

	target := *upstream
	if target == "" {
		var err error
		if target, err = localDashboardURL(*dir); err != nil {
			return err
		}
	}
	cfg, err := relaySettings(*dir, *url, *key)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(stdout, "Connecting this computer's dashboard to %s ...\n", cfg.URL)
	return relay.Connect(ctx, relay.Config{
		URL: cfg.URL, Secret: cfg.Secret, Key: cfg.Key, Upstream: target,
		OnReady: func(address string) {
			cfg.Address = address
			if err := saveRelayConfig(*dir, cfg); err != nil {
				fmt.Fprintf(stderr, "atrui relay: could not remember the address: %v\n", err)
			}
			printRelayReady(stdout, address)
		},
		OnState: func(s relay.State) { printRelayState(stderr, s) },
	})
}

func printRelayReady(w io.Writer, address string) {
	fmt.Fprintf(w, "\n✓ Connected. Your dashboard can now be opened from anywhere at:\n\n  %s\n\n", address)
	fmt.Fprintln(w, "  Nobody gets in without an invite: make one with `atrui share` (it will print")
	fmt.Fprintln(w, "  the link for this address too). Keep this running; press Ctrl-C to disconnect.")
	fmt.Fprintln(w, "  Note: the relay can see the traffic that passes through it, so use one you trust.")
}

func printRelayState(w io.Writer, s relay.State) {
	if s.Connected || s.Err == nil {
		return
	}
	fmt.Fprintf(w, "Lost the relay (%v). Trying again in %s.\n", s.Err, s.RetryIn.Round(time.Second))
}

// localDashboardURL is where the running dashboard listens on this computer.
func localDashboardURL(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, stateDirName, dashboardAddrFS))
	if err != nil {
		return "", errors.New("Atrui is not running here. Start it first (run `atrui`), then run this again")
	}
	_, port, err := net.SplitHostPort(strings.TrimSpace(string(data)))
	if err != nil {
		return "", fmt.Errorf("could not read the dashboard address %q", strings.TrimSpace(string(data)))
	}
	return "http://127.0.0.1:" + port, nil
}

// runServeRelay is `atrui serve-relay`: the public side, for whoever hosts a
// relay (for example on Heroku, which says which port to use in $PORT).
func runServeRelay(args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("serve-relay", stderr)
	addr := flags.String("addr", defaultRelayAddr(), "where to listen (default :$PORT, or :8080)")
	public := flags.String("public-url", os.Getenv("ATRUI_RELAY_PUBLIC_URL"), "the address people reach this relay at, for example https://app.atrui.tech")
	subdomains := flags.Bool("subdomains", os.Getenv("ATRUI_RELAY_SUBDOMAINS") == "1", "give each computer its own address <room>.<host> (needs wildcard DNS and a wildcard certificate; keeps dashboards apart in the browser)")
	registerKey := flags.String("register-key", os.Getenv("ATRUI_RELAY_KEY"), "require this key from computers that open a room")
	maxRooms := flags.Int("max-rooms", 0, "most computers connected at once (default 1000)")
	trustProxy := flags.Bool("trust-proxy", os.Getenv("ATRUI_RELAY_TRUST_PROXY") == "1",
		"believe X-Forwarded-For, for a relay behind a proxy you control (Cloudflare, nginx)")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *subdomains && *public == "" {
		return errors.New("--subdomains needs --public-url, so the relay knows its own name")
	}

	logger := func(format string, args ...any) {
		fmt.Fprintf(stdout, time.Now().Format("15:04:05 ")+format+"\n", args...)
	}
	handler := relay.NewServer(relay.Options{PublicURL: *public, Subdomains: *subdomains,
		RegisterKey: *registerKey, MaxRooms: *maxRooms, TrustProxy: *trustProxy, Logf: logger})
	srv := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()

	fmt.Fprintf(stdout, "Atrui relay listening on %s\n", *addr)
	if *registerKey == "" {
		fmt.Fprintln(stdout, "Note: anyone can open a room on this relay. Set --register-key to limit it.")
	}
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func defaultRelayAddr() string {
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return ":8080"
}
