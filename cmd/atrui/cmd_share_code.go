package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/koryei/atrui/internal/relay"
	"github.com/koryei/atrui/internal/share"
)

// shareWithCode is `atrui share --code`: it makes an invite as usual, then asks
// the relay to swap it for a six-digit code. Whoever types the code on the
// relay's home page lands in this dashboard, so nobody has to copy a long link.
func shareWithCode(dir string, book share.Book, role share.Role, label string, ttl time.Duration, stdout io.Writer) error {
	remote, ok := loadRelayConfig(dir)
	if !ok {
		return errors.New("codes need the relay. Run `atrui relay` once (it sets up your room), then try again")
	}
	if remote.Key == "" {
		remote.Key = os.Getenv("ATRUI_RELAY_KEY")
	}

	invite, token, err := book.Create(role, label, ttl)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pairing, err := relay.Pair(ctx, relay.Config{URL: remote.URL, Secret: remote.Secret, Key: remote.Key}, token, 0)
	if err != nil {
		book.Revoke(invite.ID) // no code was made, so do not leave a working invite behind
		return err
	}
	printCode(stdout, invite, pairing, remote.URL)
	return nil
}

func printCode(stdout io.Writer, inv share.Invite, p relay.Pairing, relayURL string) {
	fmt.Fprintf(stdout, "\n✓ Code ready: %s  (%s)\n\n", spaced(p.Code), abilityOf(inv.Role))
	fmt.Fprintf(stdout, "  On any device, open %s and type the code.\n", relayURL)
	fmt.Fprintf(stdout, "  The code works once and lasts %s.\n", p.ExpiresIn.Round(time.Minute))
	if inv.Expires.IsZero() {
		fmt.Fprintln(stdout, "  Whoever uses it keeps access until you revoke it.")
	} else {
		fmt.Fprintf(stdout, "  Whoever uses it keeps access for %s.\n", time.Until(inv.Expires).Round(time.Hour))
	}
	fmt.Fprintf(stdout, "  To stop it early: atrui share --revoke %s\n", inv.ID)
	fmt.Fprintln(stdout, "  It only works while `atrui relay` is running on this computer.")
	fmt.Fprintln(stdout, "  Send the code only to people you trust.")
}

// spaced writes 482913 as "482 913", the way the relay's home page shows it.
func spaced(code string) string {
	if len(code) != 6 {
		return code
	}
	return code[:3] + " " + code[3:]
}
