package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// names is an Access that also knows the person behind each token.
type names map[string][3]string // token -> role, invite id, name

func (n names) Role(token string) string { return n[token][0] }
func (n names) Identify(token string) (string, string) {
	return n[token][1], n[token][2]
}

func startPeopleServer(t *testing.T) (string, *recorder) {
	t.Helper()
	actions := &recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, Options{
		Access: names{
			"maya-token": {"collaborator", "abcd1234", "Maya"},
			"sam-token":  {"viewer", "ef567890", ""},
		},
		Actions:   actions,
		OwnerName: "Koryei",
	})
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr(), actions
}

func people(t *testing.T, base, token, body string, remote bool) PresenceView {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	resp, text := do(t, method, base+"/api/presence", token, body, remote, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("presence: status %d: %s", resp.StatusCode, text)
	}
	var v PresenceView
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEveryoneWhoIsHereSeesEveryoneElseWithTheirNamesAndFocus(t *testing.T) {
	base, _ := startPeopleServer(t)
	people(t, base, "", `{"focus":"g1"}`, false) // the owner, at the machine
	people(t, base, "maya-token", `{"focus":"g2"}`, true)
	view := people(t, base, "sam-token", `{}`, true)

	if len(view.People) != 3 {
		t.Fatalf("people = %+v", view.People)
	}
	owner, sam, maya := view.People[0], view.People[1], view.People[2] // the owner first, then by name
	if owner.Name != "Koryei" || owner.Role != "owner" || owner.Focus != "g1" || owner.You {
		t.Errorf("owner = %+v", owner)
	}
	if maya.Name != "Maya" || maya.Role != "collaborator" || maya.Focus != "g2" {
		t.Errorf("maya = %+v", maya)
	}
	if sam.Name != "Guest ef56" || !sam.You || sam.Role != "viewer" {
		t.Errorf("an unnamed invite is shown as a guest: %+v", sam)
	}
}

func TestAViewerMayAppearOnlineButAStrangerMayNot(t *testing.T) {
	base, _ := startPeopleServer(t)
	if resp, _ := do(t, "POST", base+"/api/presence", "", `{"focus":"g1"}`, true, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a stranger got status %d, want 401", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", base+"/api/presence", "", "", true, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a stranger looking got status %d, want 401", resp.StatusCode)
	}
}

func TestPresenceIgnoresAMadeUpFocusAndAForeignOrigin(t *testing.T) {
	base, _ := startPeopleServer(t)
	view := people(t, base, "maya-token", `{"focus":"<script>alert(1)</script>"}`, true)
	if view.People[0].Focus != "" {
		t.Errorf("a focus that is not a goal id was kept: %q", view.People[0].Focus)
	}
	resp, _ := do(t, "POST", base+"/api/presence", "maya-token", `{"focus":"g1"}`, true, map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a post from another website got status %d, want 403", resp.StatusCode)
	}
}

func TestPeopleFadeAfterAShortSilence(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	book := newPresence(func() time.Time { return now })
	book.beat("a", "Ann", "collaborator", "g1")
	now = now.Add(presenceTTL - time.Second)
	book.beat("b", "Bo", "viewer", "")
	if got := len(book.online("").People); got != 2 {
		t.Fatalf("both are here, got %d", got)
	}
	now = now.Add(2 * time.Second)
	if view := book.online("b"); len(view.People) != 1 || view.People[0].Name != "Bo" || !view.People[0].You {
		t.Errorf("Ann left after her silence: %+v", view.People)
	}
}

func TestTheTableOfPeopleCannotBeFilledWithMadeUpVisitors(t *testing.T) {
	book := newPresence(time.Now)
	for i := 0; i < maxPeople+20; i++ {
		book.beat(strings.Repeat("x", i+1), "n", "viewer", "")
	}
	if got := len(book.online("").People); got != maxPeople {
		t.Errorf("%d people, want at most %d", got, maxPeople)
	}
}

func TestAGoalIsAttributedToTheNameOfWhoAddedIt(t *testing.T) {
	base, actions := startPeopleServer(t)
	do(t, "POST", base+"/api/goals", "maya-token", `{"text":"add dark mode"}`, true, nil)
	do(t, "POST", base+"/api/goals", "", `{"text":"fix the footer"}`, false, nil)
	if len(actions.by) != 2 || actions.by[0] != "Maya" || actions.by[1] != "Koryei" {
		t.Errorf("by = %v, want [Maya Koryei]", actions.by)
	}
}

func TestThePageShowsWhoIsOnlineAndSendsOnlyAGoalId(t *testing.T) {
	t.Skip("the page is being rebuilt as the app; this check is ported when its view lands")
	srv := startTestServer(t, fakeProvider{})
	_, body := get(t, "http://"+srv.Addr()+"/")
	for _, want := range []string{`id="people"`, `"api/presence"`, "JSON.stringify({ focus:", "state.people"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page is missing %q", want)
		}
	}
}
