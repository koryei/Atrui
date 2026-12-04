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

type roleKey struct{}

func roleOf(ctx context.Context) role {
	r, _ := ctx.Value(roleKey{}).(role)
	return r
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
// show an invite token, in the link (?token=), a header or the cookie the link
// sets.
func guard(next http.Handler, access Access) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, fromLink := identify(r, access)
		if who == roleNone {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "This dashboard is private. Ask the person running Atrui to send you an invite link (they run: atrui share).\n")
			return
		}
		if fromLink != "" {
			// Keep the invite in a cookie and take it out of the address bar, so
			// it is not left in history or sent on in a Referer header.
			http.SetCookie(w, &http.Cookie{Name: tokenCookie, Value: fromLink, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600})
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), roleKey{}, who)))
	})
}

// identify returns the caller's role, and the token to remember when it came in
// through the link.
func identify(r *http.Request, access Access) (role, string) {
	if isLocal(r) {
		return roleOwner, ""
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
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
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
	if err := actions.SubmitGoal(r.Context(), text, string(who)); err != nil {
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
		http.Error(w, "that change is not available: "+err.Error(), http.StatusNotFound)
		return
	}
	if len(diff) > maxDiffBytes {
		diff = diff[:maxDiffBytes] + "\n… (the rest of this change is not shown)\n"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, diff)
}
