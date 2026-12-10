package web

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// role is what the person making a request may do.
type role string

const (
	roleNone         role = ""
	roleViewer       role = "viewer"
	roleCollaborator role = "collaborator"
	roleOwner        role = "owner"
)

func (r role) canSubmit() bool { return r == roleOwner || r == roleCollaborator }

// isOwner is the narrower check: the person at this computer. Collaborators may
// add goals, but the owner's money and the owner's branch are the owner's.
func (r role) isOwner() bool { return r == roleOwner }

type roleKey struct{}

func roleOf(ctx context.Context) role {
	r, _ := ctx.Value(roleKey{}).(role)
	return r
}

// identity is who is asking: a steady id (the same on every visit) and the
// name to show.
type identity struct{ ID, Name string }

type identityKey struct{}

func identityOf(ctx context.Context) identity {
	who, _ := ctx.Value(identityKey{}).(identity)
	return who
}

// byLine is how a goal or an approval names who did it: their name when the
// dashboard knows it, otherwise their role.
func byLine(ctx context.Context) string {
	if name := identityOf(ctx).Name; name != "" {
		return name
	}
	return string(roleOf(ctx))
}

const (
	tokenCookie = "atrui_token"
	// maxGoalBytes keeps a typed goal to a sensible size.
	maxGoalBytes = 4000
	maxDiffBytes = 400 << 10
)

// guard works out who is asking and refuses anyone who is not allowed in.
//
// A request from this same computer is the owner. A request that came through a
// proxy (it carries forwarding headers) is never trusted as local, because a
// proxy on this machine would make every visitor look local. Anyone else must
// show either a session signed by the passcode gate or an invite token, in the
// link (?token=), a header or the cookie the link sets.
//
// When a passcode gate is on, the app shell and the sign-in routes stay
// reachable without either, so a visitor can actually type the code.
func guard(next http.Handler, opts Options) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The dashboard shows the owner's work and acts on clicks, so no other
		// page may put it in a frame and trick the owner into clicking a
		// button they cannot see. Nothing here needs framing; denying it costs
		// nothing.
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")

		who, fromLink := identify(r, opts.Access, opts.Passcode)
		if who == roleNone && !mayReachTheDoor(r, opts.Passcode) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "This dashboard is private. Ask the person running Atrui to send you an invite link (they run: atrui share).\n")
			return
		}
		if fromLink != "" {
			// Keep the invite in a cookie and take it out of the address bar, so
			// it is not left in history or sent on in a Referer header.
			http.SetCookie(w, &http.Cookie{
				Name: tokenCookie, Value: fromLink, Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600,
				// An invite that came through the relay is a credential on an
				// HTTPS page, so it stays off plain connections too.
				Secure: secureRequest(r),
			})
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
		ctx := context.WithValue(r.Context(), roleKey{}, who)
		ctx = context.WithValue(ctx, identityKey{}, whoIs(r, who, opts.Access, opts.OwnerName))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// mayReachTheDoor says which requests a stranger may make while a passcode
// gate is on: the app itself, its assets, and the sign-in and sign-out routes.
// Everything else still needs a session or an invite.
func mayReachTheDoor(r *http.Request, passcode *Passcode) bool {
	if passcode == nil || passcode.Off() {
		return false
	}
	path := r.URL.Path
	switch r.Method {
	case http.MethodGet:
		return path == "/" || path == "/api/me" ||
			strings.HasPrefix(path, "/static/") || strings.HasPrefix(path, "/fonts/")
	case http.MethodPost:
		return path == "/api/login" || path == "/api/logout"
	}
	return false
}

// whoIs names the person behind a request. The owner is the one on this
// computer; anyone else is known by their invite, if the access check can tell
// invites apart, and otherwise by their role.
func whoIs(r *http.Request, who role, access Access, ownerName string) identity {
	if who == roleNone {
		// A stranger at the door: the app shell and the sign-in routes are
		// reachable, but there is nobody to name yet.
		return identity{}
	}
	if who == roleOwner {
		return identity{ID: "owner", Name: ifEmpty(cleanName(ownerName), "Owner")}
	}
	if named, ok := access.(Identifier); ok {
		token, _ := tokenOf(r)
		if id, name := named.Identify(token); id != "" {
			return identity{ID: "invite-" + id, Name: ifEmpty(cleanName(name), "Guest "+shortID(id))}
		}
	}
	return identity{ID: "role-" + string(who), Name: strings.ToUpper(string(who)[:1]) + string(who)[1:]}
}

func ifEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func shortID(id string) string {
	if len(id) > 4 {
		return id[:4]
	}
	return id
}

// identify returns the caller's role, and the token to remember when it came in
// through the link.
func identify(r *http.Request, access Access, passcode *Passcode) (role, string) {
	if isLocal(r) {
		return roleOwner, ""
	}
	if passcode != nil && !passcode.Off() {
		if c, err := r.Cookie(sessionCookie); err == nil && passcode.Session(c.Value, time.Now()) {
			return roleOwner, ""
		}
	}
	if access == nil {
		return roleNone, ""
	}
	token, fromLink := tokenOf(r)
	switch access.Role(token) {
	case "collaborator":
		return roleCollaborator, ifTrue(fromLink, token)
	case "viewer":
		return roleViewer, ifTrue(fromLink, token)
	}
	return roleNone, ""
}

func ifTrue(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}

func tokenOf(r *http.Request) (token string, fromLink bool) {
	if t := r.URL.Query().Get("token"); t != "" {
		return t, true
	}
	if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(bearer), false
	}
	if c, err := r.Cookie(tokenCookie); err == nil {
		return c.Value, false
	}
	return "", false
}

// isLocal says whether the request came from this computer over a loopback
// address. The Host must name this computer too: a page from another site can
// rebind its own DNS name to 127.0.0.1, and then the connection is loopback
// while Host (and Origin) still carry the attacker's name - which would make
// that page the owner.
func isLocal(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "Forwarded", "X-Real-Ip"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	return loopbackHost(r.Host)
}

// loopbackHost says whether a Host header names this computer: localhost or a
// loopback address, with or without the port.
func loopbackHost(hostport string) bool {
	name := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		name = host
	}
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(name, "[]"))
	return ip != nil && ip.IsLoopback()
}

// sameOriginJSON stops another website from making a visitor's browser post to
// the dashboard: the body must be JSON (which a plain form cannot send) and, if
// the browser says where it came from, that must be this same address.
func sameOriginJSON(r *http.Request) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	// Encoded first: a value that cannot be encoded (a NaN, say) would
	// otherwise be sent as a 200 with an empty body, which the page then fails
	// to parse forever.
	body, err := json.Marshal(v)
	if err != nil {
		log.Printf("dashboard: could not encode a %T answer: %v", v, err)
		http.Error(w, `{"error":"the answer could not be written"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(body)
}

func submitGoal(w http.ResponseWriter, r *http.Request, actions Actions) {
	who := roleOf(r.Context())
	switch {
	case actions == nil:
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "this dashboard cannot take goals"})
		return
	case !who.canSubmit():
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your invite lets you look, not add goals"})
		return
	}
	if !sameOriginJSON(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this request did not come from the dashboard"})
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*maxGoalBytes)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send {\"text\": \"what you want built\"}"})
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || len(text) > maxGoalBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "write what you want built, in up to 4000 characters"})
		return
	}
	if err := actions.SubmitGoal(r.Context(), text, byLine(r.Context())); err != nil {
		log.Printf("dashboard goal refused: %v", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

var commitID = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

func serveDiff(w http.ResponseWriter, r *http.Request, actions Actions) {
	sha := r.URL.Query().Get("sha")
	switch {
	case actions == nil:
		http.Error(w, "changes cannot be shown here", http.StatusNotImplemented)
		return
	case !commitID.MatchString(sha):
		http.Error(w, "sha must be a commit id", http.StatusBadRequest)
		return
	}
	diff, err := actions.Diff(r.Context(), sha)
	if err != nil {
		// A look-only visitor may read this, so the daemon's own text (which
		// can name paths or commands) stays in the log.
		log.Printf("dashboard diff failed: %v", err)
		http.Error(w, "that change could not be read", http.StatusNotFound)
		return
	}
	if len(diff) > maxDiffBytes {
		diff = diff[:maxDiffBytes] + "\n… (the rest of this change is not shown)\n"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, diff)
}
