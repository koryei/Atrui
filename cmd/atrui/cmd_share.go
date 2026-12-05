package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/share"
	"github.com/koryei/atrui/internal/web"
)

const (
	invitesFile     = "invites.json"
	dashboardAddrFS = "dashboard-addr"
	defaultInvite   = 7 * 24 * time.Hour
)

// inviteAccess lets the dashboard ask the invite book what a token may do.
type inviteAccess struct{ book share.Book }

func (a inviteAccess) Role(token string) string { return string(a.book.Role(token)) }

// Identify tells the dashboard whose invite a token is, so it can show who is
// online and who asked for a goal. An invite without a label has no name.
func (a inviteAccess) Identify(token string) (id, name string) {
	inv, ok := a.book.Lookup(token)
	if !ok {
		return "", ""
	}
	return inv.ID, inv.Label
}

// runShare is `atrui share`: make (or list, or revoke) the invite links that
// let a teammate or friend open the dashboard.
func runShare(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("share", stderr)
	collaborator := flags.Bool("collaborator", false, "let them add goals too (the default is look-only)")
	label := flags.String("label", "", "a name to remember this invite by, for example \"Sam\"")
	forDuration := flags.Duration("for", defaultInvite, "how long the link works, for example 24h or 168h (0 = until you revoke it)")
	list := flags.Bool("list", false, "show the invites that are still valid")
	revoke := flags.String("revoke", "", "stop an invite from working (give its id from --list)")
	host := flags.String("host", "", "the address others should use to reach this computer (default: found automatically)")
	code := flags.Bool("code", false, "make a six-digit code to type on the relay's home page, instead of a long link (needs `atrui relay`)")
	if err := parseFlags(flags, args); err != nil {
		return err
	}

	book, err := share.Open(filepath.Join(*dir, stateDirName, invitesFile))
	if err != nil {
		return err
	}
	switch {
	case *revoke != "":
		return revokeInvite(book, *revoke, stdout)
	case *list:
		return listInvites(book, stdout)
	}

	role := share.Viewer
	if *collaborator {
		role = share.Collaborator
	}
	if *code {
		return shareWithCode(*dir, book, role, *label, *forDuration, stdout)
	}
	invite, token, err := book.Create(role, *label, *forDuration)
	if err != nil {
		return err
	}
	address, listening := dashboardAddress(*dir, *host)
	printInvite(stdout, invite, "http://"+address+"/?token="+token, listening)
	if remote, ok := loadRelayConfig(*dir); ok && remote.Address != "" {
		printRemoteLink(stdout, remote.Address+"?token="+token)
	}
	return nil
}

func revokeInvite(book share.Book, id string, stdout io.Writer) error {
	if err := book.Revoke(id); err != nil {
		if errors.Is(err, share.ErrNoSuchInvite) {
			return fmt.Errorf("there is no invite called %q. Run `atrui share --list` to see them", id)
		}
		return err
	}
	fmt.Fprintf(stdout, "✓ That invite no longer works.\n")
	return nil
}

func listInvites(book share.Book, stdout io.Writer) error {
	invites, err := book.List()
	if err != nil {
		return err
	}
	if len(invites) == 0 {
		fmt.Fprintln(stdout, "No invites yet. Make one with: atrui share")
		return nil
	}
	fmt.Fprintf(stdout, "%-10s %-13s %-14s %s\n", "ID", "CAN", "FOR", "EXPIRES")
	for _, inv := range invites {
		expires := "never"
		if !inv.Expires.IsZero() {
			expires = "in " + time.Until(inv.Expires).Round(time.Minute).String()
		}
		fmt.Fprintf(stdout, "%-10s %-13s %-14s %s\n", inv.ID, abilityOf(inv.Role), inv.Label, expires)
	}
	return nil
}

func abilityOf(r share.Role) string {
	if r == share.Collaborator {
		return "look + add goals"
	}
	return "look only"
}

func printInvite(stdout io.Writer, inv share.Invite, link string, listening bool) {
	fmt.Fprintf(stdout, "\n✓ Invite ready: %s.\n\n  %s\n\n", abilityOf(inv.Role), link)
	if inv.Expires.IsZero() {
		fmt.Fprintln(stdout, "  The link works until you revoke it.")
	} else {
		fmt.Fprintf(stdout, "  The link works for %s.\n", time.Until(inv.Expires).Round(time.Hour))
	}
	fmt.Fprintf(stdout, "  To stop it early: atrui share --revoke %s\n", inv.ID)
	fmt.Fprintln(stdout, "  Send it only to people you trust: anyone who has it can open your dashboard.")
	if !listening {
		fmt.Fprintln(stdout, "\n  Note: Atrui is not running right now, or it is only listening on this computer.")
		fmt.Fprintln(stdout, "  Start it with `atrui` (or `atrui start --addr :"+web.DefaultPort+"`) so the link can be opened from elsewhere.")
	}
}

// printRemoteLink shows the same invite as an address that works away from
// home, through the relay.
func printRemoteLink(stdout io.Writer, link string) {
	fmt.Fprintf(stdout, "\n  From anywhere (works while `atrui relay` is running):\n\n  %s\n", link)
}

// dashboardAddress works out the host:port others should use. The running
// daemon records where it listens; without it the usual port is assumed.
func dashboardAddress(dir, host string) (address string, listeningEverywhere bool) {
	port, listeningEverywhere := web.DefaultPort, false
	if data, err := os.ReadFile(filepath.Join(dir, stateDirName, dashboardAddrFS)); err == nil {
		if h, p, err := net.SplitHostPort(strings.TrimSpace(string(data))); err == nil {
			port = p
			listeningEverywhere = h == "" || h == "::" || h == "0.0.0.0" || h == "[::]"
		}
	}
	if host == "" {
		host = lanAddress()
	}
	return net.JoinHostPort(host, port), listeningEverywhere
}

// lanAddress is this computer's address on the local network, or "localhost"
// when it has none.
func lanAddress() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "localhost"
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.IsPrivate() && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return "localhost"
}

// recordDashboardAddr remembers where the dashboard listens so `atrui share`
// can build a link without asking. It returns a function that forgets it again.
func recordDashboardAddr(dir, addr string) func() {
	path := filepath.Join(dir, stateDirName, dashboardAddrFS)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		os.WriteFile(path, []byte(addr+"\n"), 0o644)
	}
	return func() { os.Remove(path) }
}

// dashboardOptions builds the dashboard's invite check and its actions for a
// project folder.
func dashboardOptions(dir string, actions web.Actions) (web.Options, error) {
	book, err := share.Open(filepath.Join(dir, stateDirName, invitesFile))
	if err != nil {
		return web.Options{}, err
	}
	return web.Options{Access: inviteAccess{book}, Actions: actions, OwnerName: gitUserName(dir)}, nil
}

// gitUserName is the name git has for the person at this computer, so goals
// and the list of who is online can call them by it. It is empty when git
// does not know it.
func gitUserName(dir string) string {
	out, err := execRunner(context.Background(), dir, "git", "config", "user.name")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
