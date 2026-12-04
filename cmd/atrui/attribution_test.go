package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/bus"
	"github.com/koryei/atrui/internal/share"
)

func TestAGoalNamesItsAuthorExceptForTheBareRolesOlderVersionsSaved(t *testing.T) {
	cases := map[string]string{"Maya": "Maya", " Sam ": "Sam", "": "", "owner": "", "Collaborator": "", "viewer": ""}
	for by, want := range cases {
		if got := authorOf(by); got != want {
			t.Errorf("authorOf(%q) = %q, want %q", by, got, want)
		}
	}
}

func TestTheFeedSaysWhoAskedForAGoalOnlyWhenItWasSomeoneElse(t *testing.T) {
	none := func(string) string { return "" }
	mine, _ := describeEvent(bus.Event{Type: bus.EventGoalPlanning, Message: "Add dark mode"}, none)
	theirs, _ := describeEvent(bus.Event{Type: bus.EventGoalPlanning, Message: "Add dark mode", Data: map[string]any{"by": "Maya"}}, none)
	if !strings.HasPrefix(mine.Text, "Planning:") {
		t.Errorf("the owner's own goal reads %q", mine.Text)
	}
	if theirs.Text != "Maya asked for “Add dark mode”" {
		t.Errorf("a teammate's goal reads %q", theirs.Text)
	}
}

func TestAnInviteLabelIsTheNameShownForThatPerson(t *testing.T) {
	book, err := share.Open(filepath.Join(t.TempDir(), "invites.json"))
	if err != nil {
		t.Fatal(err)
	}
	inv, token, _ := book.Create(share.Collaborator, "Maya", time.Hour)
	_, anon, _ := book.Create(share.Viewer, "", time.Hour)
	access := inviteAccess{book}

	if id, name := access.Identify(token); id != inv.ID || name != "Maya" {
		t.Errorf("Identify = %q, %q", id, name)
	}
	if id, name := access.Identify(anon); id == "" || name != "" {
		t.Errorf("an unlabelled invite has an id and no name: %q, %q", id, name)
	}
	if id, _ := access.Identify("guess"); id != "" {
		t.Error("an unknown token was identified")
	}
}
