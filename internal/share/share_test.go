package share

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newBook(t *testing.T, clock *time.Time) (*book, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state", "invites.json")
	b, err := open(path, func() time.Time { return *clock })
	if err != nil {
		t.Fatal(err)
	}
	return b, path
}

func TestATokenOpensTheDoorWithItsRoleAndNothingElseDoes(t *testing.T) {
	now := time.Now()
	b, _ := newBook(t, &now)
	_, viewerToken, _ := b.Create(Viewer, "friend", 0)
	_, collabToken, _ := b.Create(Collaborator, "teammate", 0)

	cases := map[string]Role{viewerToken: Viewer, collabToken: Collaborator, "": None, "guess": None, viewerToken + "x": None}
	for token, want := range cases {
		if got := b.Role(token); got != want {
			t.Errorf("Role(%q) = %q, want %q", token, got, want)
		}
	}
}

func TestTheFileNeverHoldsATokenOnlyItsFingerprint(t *testing.T) {
	now := time.Now()
	b, path := newBook(t, &now)
	_, token, _ := b.Create(Collaborator, "", 0)

	data, _ := os.ReadFile(path)

	if strings.Contains(string(data), token) {
		t.Error("the invite file contains the token itself")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestAnInviteExpiresAndCanBeRevoked(t *testing.T) {
	now := time.Now()
	b, _ := newBook(t, &now)
	inv, token, _ := b.Create(Viewer, "", time.Hour)
	if b.Role(token) != Viewer {
		t.Fatal("a fresh invite did not work")
	}

	now = now.Add(2 * time.Hour)
	if b.Role(token) != None {
		t.Error("an expired invite still works")
	}
	if list, _ := b.List(); len(list) != 0 {
		t.Errorf("list = %v, want expired invites hidden", list)
	}

	_, second, _ := b.Create(Viewer, "", 0)
	list, _ := b.List()
	if err := b.Revoke(list[0].ID); err != nil || b.Role(second) != None {
		t.Errorf("revoke: err = %v, role after = %q", err, b.Role(second))
	}
	if err := b.Revoke(inv.ID + "nope"); err != ErrNoSuchInvite {
		t.Errorf("revoking an unknown id: %v, want ErrNoSuchInvite", err)
	}
}

func TestInvitesSurviveARestart(t *testing.T) {
	now := time.Now()
	b, path := newBook(t, &now)
	_, token, _ := b.Create(Collaborator, "", 0)

	again, err := open(path, func() time.Time { return now })

	if err != nil || again.Role(token) != Collaborator {
		t.Errorf("after reopening: err = %v, role = %q", err, again.Role(token))
	}
}

func TestOnlyViewerAndCollaboratorInvitesCanBeMade(t *testing.T) {
	now := time.Now()
	b, _ := newBook(t, &now)
	if _, _, err := b.Create(Role("owner"), "", 0); err == nil {
		t.Error("an owner invite was made")
	}
}

// An invite made by `atrui share` while the dashboard is already running must
// work without restarting the dashboard.
func TestAnInviteMadeByAnotherProgramIsSeenAtOnce(t *testing.T) {
	now := time.Now()
	running, path := newBook(t, &now)
	other, err := open(path, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}

	_, token, err := other.Create(Collaborator, "phone", 0)

	if err != nil || running.Role(token) != Collaborator {
		t.Errorf("err = %v, running dashboard's view of the token = %q, want collaborator", err, running.Role(token))
	}
	list, _ := other.List()
	if err := running.Revoke(list[0].ID); err != nil || other.Role(token) != None {
		t.Errorf("revoking from the dashboard side: err = %v, other side still says %q", err, other.Role(token))
	}
}

func TestLookupSaysWhoseInviteATokenIsWithoutRevealingTheToken(t *testing.T) {
	now := time.Now()
	b, _ := newBook(t, &now)
	inv, token, _ := b.Create(Collaborator, "Maya", time.Hour)

	got, ok := b.Lookup(token)
	if !ok || got.ID != inv.ID || got.Label != "Maya" || got.Role != Collaborator {
		t.Fatalf("Lookup = %+v, %v", got, ok)
	}
	if _, ok := b.Lookup("guess"); ok {
		t.Error("an unknown token was recognised")
	}
	if _, ok := b.Lookup(""); ok {
		t.Error("an empty token was recognised")
	}
	now = now.Add(2 * time.Hour)
	if _, ok := b.Lookup(token); ok {
		t.Error("an expired invite was still recognised")
	}
}
