package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/share"
)

// A link made from the screen must open the dashboard as the role it names.
func TestTheScreenMakesInviteLinksThatWork(t *testing.T) {
	dir := t.TempDir()
	f := &fleet{dir: dir}

	link, err := f.Submit(context.Background(), "share collaborator")
	if err != nil {
		t.Fatal(err)
	}
	_, token, found := strings.Cut(link, "?token=")
	if !found || !strings.HasPrefix(link, "http://") {
		t.Fatalf("not a dashboard link: %q", link)
	}
	book, err := share.Open(filepath.Join(dir, stateDirName, invitesFile))
	if err != nil {
		t.Fatal(err)
	}
	if got := book.Role(token); got != share.Collaborator {
		t.Errorf("the link gives %q, want collaborator", got)
	}
}

func TestAnInviteIsLookOnlyUnlessTheCollaboratorRoleIsAsked(t *testing.T) {
	dir := t.TempDir()
	f := &fleet{dir: dir}
	link, err := f.Submit(context.Background(), "share viewer")
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(link, "?token=")
	book, _ := share.Open(filepath.Join(dir, stateDirName, invitesFile))
	if got := book.Role(token); got != share.Viewer {
		t.Errorf("the link gives %q, want viewer", got)
	}
	if _, err := f.Submit(context.Background(), "share admin"); err == nil {
		t.Error("an unknown role was accepted")
	}
}

func TestAGoalNamingAnUnknownProjectIsRefusedInPlainWords(t *testing.T) {
	f := &fleet{runs: []*projectRun{{name: "shop"}}}
	_, err := f.Submit(context.Background(), "goal @ghost add a cart")
	if err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("err = %v, want one that names the project", err)
	}
}

func TestOnlyARealProjectNameIsTakenAsTheProject(t *testing.T) {
	f := &fleet{runs: []*projectRun{{name: "shop"}, {name: "blog"}}}
	cases := []struct{ in, project, text string }{
		{"@shop add a cart", "shop", "add a cart"},
		{"add a cart", "", "add a cart"},
		{"  @blog   write more ", "blog", "write more"},
		{"email me@home about it", "", "email me@home about it"},
		// A file is not a project: it stays in the text for the reader to attach.
		{"@SPEC.md build the cart", "", "@SPEC.md build the cart"},
	}
	for _, c := range cases {
		if project, text := f.splitProject(c.in); project != c.project || text != c.text {
			t.Errorf("splitProject(%q) = %q, %q; want %q, %q", c.in, project, text, c.project, c.text)
		}
	}
}
