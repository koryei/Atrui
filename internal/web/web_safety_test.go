package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeSafety records which controls were used and by whom.
type fakeSafety struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeSafety) note(what, id, by string) {
	f.mu.Lock()
	f.calls = append(f.calls, what+" "+id+" by "+by)
	f.mu.Unlock()
}

func (f *fakeSafety) RollbackGoal(_ context.Context, id, by string) (string, error) {
	switch id {
	case "nope":
		return "", ErrNotFound
	case "tangled":
		return "", errors.New("a later change builds on this goal, so it cannot be undone cleanly")
	}
	f.note("rollback", id, by)
	return "Undid 3 changes.", nil
}

func (f *fakeSafety) ShipGoal(_ context.Context, id, by string) (string, error) {
	f.note("ship", id, by)
	return "Sent to main: https://example.test/pull/7", nil
}

func startSafetyServer(t *testing.T, safety Safety) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, Options{
		Access: tokens{"view-token": "viewer", "collab-token": "collaborator"}, Safety: safety,
	})
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr()
}

func TestTheOwnerCanUndoAndShipAGoal(t *testing.T) {
	safety := &fakeSafety{}
	base := startSafetyServer(t, safety)

	resp, body := do(t, "POST", base+"/api/goals/g1/rollback", "", "{}", false, nil) // the owner, on this computer
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Undid 3 changes.") {
		t.Fatalf("rollback: %d %s", resp.StatusCode, body)
	}
	resp, body = do(t, "POST", base+"/api/goals/g1/ship", "", "{}", false, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "pull/7") {
		t.Fatalf("ship: %d %s", resp.StatusCode, body)
	}
	want := []string{"rollback g1 by Owner", "ship g1 by Owner"}
	if strings.Join(safety.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %v, want %v", safety.calls, want)
	}
}

// A collaborator may add goals, but rolling back throws away the owner's
// commits and shipping pushes to the owner's branch. An invite that leaked
// must not hand those over.
func TestACollaboratorCannotUndoOrShip(t *testing.T) {
	safety := &fakeSafety{}
	base := startSafetyServer(t, safety)
	for _, action := range []string{"rollback", "ship"} {
		resp, body := do(t, "POST", base+"/api/goals/g1/"+action, "collab-token", "{}", true, nil)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "only the owner") {
			t.Errorf("a collaborator using %s got %d %s", action, resp.StatusCode, body)
		}
	}
	if len(safety.calls) != 0 {
		t.Errorf("owner-only controls ran for a collaborator: %v", safety.calls)
	}
}

func TestLookOnlyVisitorsCannotUseTheControls(t *testing.T) {
	safety := &fakeSafety{}
	base := startSafetyServer(t, safety)
	for _, action := range []string{"rollback", "ship"} {
		if resp, _ := do(t, "POST", base+"/api/goals/g1/"+action, "view-token", "{}", true, nil); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a viewer using %s got %d", action, resp.StatusCode)
		}
		if resp, _ := do(t, "POST", base+"/api/goals/g1/"+action, "", "{}", true, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a stranger using %s got %d", action, resp.StatusCode)
		}
	}
	if len(safety.calls) != 0 {
		t.Errorf("controls ran for people who may only look: %v", safety.calls)
	}
}

func TestControlsRefuseRequestsFromOtherWebsites(t *testing.T) {
	safety := &fakeSafety{}
	base := startSafetyServer(t, safety)
	// A form post from another site is not JSON.
	req, _ := http.NewRequest("POST", base+"/api/goals/g1/rollback", strings.NewReader("x=1"))
	req.Header.Set("Authorization", "Bearer collab-token")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site form got %d", resp.StatusCode)
	}
	// JSON, but from a page on another address.
	resp, _ = do(t, "POST", base+"/api/goals/g1/rollback", "collab-token", "{}", true, map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a foreign origin got %d", resp.StatusCode)
	}
	if len(safety.calls) != 0 {
		t.Errorf("controls ran: %v", safety.calls)
	}
}

func TestControlsReportUnknownGoalsAndRefusalsInPlainWords(t *testing.T) {
	base := startSafetyServer(t, &fakeSafety{})
	if resp, _ := do(t, "POST", base+"/api/goals/nope/rollback", "", "{}", false, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown goal: %d", resp.StatusCode)
	}
	resp, body := do(t, "POST", base+"/api/goals/tangled/rollback", "", "{}", false, nil)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "builds on this goal") {
		t.Errorf("refusal: %d %s", resp.StatusCode, body)
	}
}

func TestControlsAreOffWithoutASafetyProvider(t *testing.T) {
	base := startSafetyServer(t, nil)
	if resp, _ := do(t, "POST", base+"/api/goals/g1/ship", "collab-token", "{}", true, nil); resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("got %d", resp.StatusCode)
	}
}

func TestThePageOffersTheControlsWithASecondTapAndSafeLinks(t *testing.T) {
	goals := moduleText(t, "views/goals.js")
	for _, want := range []string{
		"Ship to main", "Roll back", "Tap again to undo every change",
		"ARM_MS", "armed", "ctx.actions", "goal.preview_url", "goal.ship_url",
		`rel: "noopener noreferrer"`, `url.protocol !== "http:"`, `url.protocol !== "https:"`,
		"Replay build",
	} {
		if !strings.Contains(goals, want) {
			t.Errorf("the goals view is missing %q", want)
		}
	}
}
