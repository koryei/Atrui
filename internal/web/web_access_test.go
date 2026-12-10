package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type tokens map[string]string

func (t tokens) Role(token string) string { return t[token] }

type recorder struct {
	goals []string
	by    []string
	diffs map[string]string
}

func (r *recorder) SubmitGoal(_ context.Context, text, by string) error {
	if strings.Contains(text, "refuse") {
		return errors.New("no provider is connected yet")
	}
	r.goals, r.by = append(r.goals, text), append(r.by, by)
	return nil
}

func (r *recorder) Diff(_ context.Context, sha string) (string, error) {
	if d, ok := r.diffs[sha]; ok {
		return d, nil
	}
	return "", errors.New("unknown commit")
}

func startAccessServer(t *testing.T) (string, *recorder) {
	t.Helper()
	actions := &recorder{diffs: map[string]string{"abc1234": "diff --git a/x b/x\n+hello\n"}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, Options{
		Access:  tokens{"view-token": "viewer", "collab-token": "collaborator"},
		Actions: actions,
	})
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr(), actions
}

// do sends a request. remote makes it look like it came through a proxy, which
// is how a request from another computer is told apart in these tests.
func do(t *testing.T, method, url, token, body string, remote bool, extra map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if remote {
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := new(strings.Builder)
	b := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(b)
		buf.Write(b[:n])
		if err != nil {
			break
		}
	}
	return resp, buf.String()
}

func TestSomeoneElseWithoutAnInviteIsTurnedAwayPlainly(t *testing.T) {
	base, _ := startAccessServer(t)

	for _, token := range []string{"", "wrong"} {
		resp, body := do(t, "GET", base+"/api/status", token, "", true, nil)
		if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "atrui share") {
			t.Errorf("token %q: status %d, body %q, want 401 that says how to get an invite", token, resp.StatusCode, body)
		}
	}
}

func TestTheOwnerAtTheMachineNeedsNoInvite(t *testing.T) {
	base, actions := startAccessServer(t)

	resp, _ := do(t, "POST", base+"/api/goals", "", `{"text":"build a login page"}`, false, nil)

	if resp.StatusCode != http.StatusAccepted || len(actions.goals) != 1 || actions.by[0] != "Owner" {
		t.Errorf("status %d, goals %v by %v", resp.StatusCode, actions.goals, actions.by)
	}
}

func TestAViewerCanLookButNotAddGoals(t *testing.T) {
	base, actions := startAccessServer(t)

	look, _ := do(t, "GET", base+"/api/status", "view-token", "", true, nil)
	add, body := do(t, "POST", base+"/api/goals", "view-token", `{"text":"x"}`, true, nil)

	if look.StatusCode != http.StatusOK {
		t.Errorf("viewer looking: %d", look.StatusCode)
	}
	if add.StatusCode != http.StatusForbidden || len(actions.goals) != 0 || !strings.Contains(body, "look") {
		t.Errorf("viewer adding: %d %q goals %v, want refused", add.StatusCode, body, actions.goals)
	}
}

func TestACollaboratorCanAddGoalsAndIsRecordedAsSuch(t *testing.T) {
	base, actions := startAccessServer(t)

	resp, _ := do(t, "POST", base+"/api/goals", "collab-token", `{"text":"add dark mode"}`, true, nil)

	if resp.StatusCode != http.StatusAccepted || len(actions.goals) != 1 || actions.by[0] != "Collaborator" {
		t.Errorf("status %d, goals %v by %v", resp.StatusCode, actions.goals, actions.by)
	}
}

func TestAnInviteLinkSetsACookieAndHidesTheTokenFromTheAddressBar(t *testing.T) {
	base, _ := startAccessServer(t)

	resp, _ := do(t, "GET", base+"/?token=view-token", "", "", true, nil)

	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Errorf("status %d location %q, want a redirect to the clean address", resp.StatusCode, resp.Header.Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == tokenCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Value != "view-token" {
		t.Errorf("cookie = %+v, want an HttpOnly strict cookie holding the token", cookie)
	}
	// And the cookie alone is enough afterwards.
	again, _ := do(t, "GET", base+"/api/status", "", "", true, map[string]string{"Cookie": tokenCookie + "=view-token"})
	if again.StatusCode != http.StatusOK {
		t.Errorf("with the cookie: %d", again.StatusCode)
	}
}

// Another website must not be able to make a visitor's browser add goals.
func TestAGoalCannotBePostedFromAnotherSite(t *testing.T) {
	base, actions := startAccessServer(t)

	foreign, _ := do(t, "POST", base+"/api/goals", "", `{"text":"x"}`, false, map[string]string{"Origin": "https://evil.example"})
	form, _ := do(t, "POST", base+"/api/goals", "", `text=x`, false, map[string]string{"Content-Type": "application/x-www-form-urlencoded"})

	if foreign.StatusCode != http.StatusForbidden || form.StatusCode != http.StatusForbidden || len(actions.goals) != 0 {
		t.Errorf("foreign %d, form %d, goals %v, want both refused", foreign.StatusCode, form.StatusCode, actions.goals)
	}
}

func TestGoalsAreCheckedBeforeTheyAreAccepted(t *testing.T) {
	base, _ := startAccessServer(t)

	cases := map[string]int{
		`{"text":"   "}`:                http.StatusBadRequest,
		`not json`:                      http.StatusBadRequest,
		`{"text":"please refuse this"}`: http.StatusUnprocessableEntity,
		`{"text":"` + strings.Repeat("a", 4001) + `"}`: http.StatusBadRequest,
	}
	for body, want := range cases {
		if resp, _ := do(t, "POST", base+"/api/goals", "", body, false, nil); resp.StatusCode != want {
			t.Errorf("%.30q: status %d, want %d", body, resp.StatusCode, want)
		}
	}
}

func TestADiffIsServedOnlyForARealCommitId(t *testing.T) {
	base, _ := startAccessServer(t)

	ok, body := do(t, "GET", base+"/api/diff?sha=abc1234", "view-token", "", true, nil)
	bad, _ := do(t, "GET", base+"/api/diff?sha=--output=/etc/passwd", "view-token", "", true, nil)
	missing, _ := do(t, "GET", base+"/api/diff?sha=deadbeef", "", "", false, nil)

	if ok.StatusCode != http.StatusOK || !strings.Contains(body, "+hello") {
		t.Errorf("good id: %d %q", ok.StatusCode, body)
	}
	if bad.StatusCode != http.StatusBadRequest {
		t.Errorf("an option-looking id: %d, want 400", bad.StatusCode)
	}
	if missing.StatusCode != http.StatusNotFound {
		t.Errorf("unknown commit: %d, want 404", missing.StatusCode)
	}
}

func TestAProxyInFrontCannotMakeEveryoneTheOwner(t *testing.T) {
	base, _ := startAccessServer(t)

	resp, _ := do(t, "GET", base+"/api/status", "", "", true, map[string]string{"X-Real-Ip": "198.51.100.4"})

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401: a request carrying forwarding headers is never local", resp.StatusCode)
	}
}

func TestARebindingHostIsNotTheOwner(t *testing.T) {
	base, _ := startAccessServer(t)

	// A page on another site can rebind its own name to 127.0.0.1, so the
	// connection is loopback while the browser still says which name it used.
	req, _ := http.NewRequest("GET", base+"/api/status", nil)
	req.Host = "evil.example:28784"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a loopback request under another name: %d, want 401", resp.StatusCode)
	}

	// Under a loopback name the same request is the owner.
	local, _ := http.NewRequest("GET", base+"/api/status", nil)
	resp, err = http.DefaultClient.Do(local)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a loopback request under its own name: %d, want 200", resp.StatusCode)
	}
}

// The dashboard puts a goal, a ship and a budget behind one click. A page that
// could frame it would show the owner those buttons over a convincing story
// and let the click land here, so framing is refused everywhere.
func TestTheDashboardCannotBeFramed(t *testing.T) {
	base, _ := startAccessServer(t)
	resp, _ := get(t, base+"/api/status")
	for header, want := range map[string]string{
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

// Signing out is a state change, so another site must not be able to make a
// visitor's browser do it. Only a JSON request from the dashboard itself is
// obeyed; a plain form post is refused.
func TestSigningOutNeedsADashboardRequest(t *testing.T) {
	base, _ := startAccessServer(t)

	refused, _ := do(t, "POST", base+"/api/logout", "view-token", "", false, nil)
	if refused.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site sign-out: %d, want 403", refused.StatusCode)
	}

	allowed, _ := do(t, "POST", base+"/api/logout", "view-token", "{}", false, nil)
	if allowed.StatusCode != http.StatusOK {
		t.Errorf("a dashboard sign-out: %d, want 200", allowed.StatusCode)
	}
}
