package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/web"
)

func runShareCmd(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"share", "--dir", dir}, args...), &out, &errOut)
	return out.String() + errOut.String(), code
}

var inviteLink = regexp.MustCompile(`http://\S+/\?token=([A-Za-z0-9_-]+)`)

func TestShareMakesALookOnlyLinkByDefault(t *testing.T) {
	dir := t.TempDir()

	out, code := runShareCmd(t, dir, "--host", "box.local", "--label", "Sam")

	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	match := inviteLink.FindStringSubmatch(out)
	if match == nil || !strings.Contains(out, "http://box.local:"+web.DefaultPort+"/?token=") {
		t.Fatalf("no link in:\n%s", out)
	}
	for _, want := range []string{"look only", "atrui share --revoke", "Send it only to people you trust"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output never said %q:\n%s", want, out)
		}
	}
	// The token must not be stored anywhere on disk.
	data, _ := os.ReadFile(filepath.Join(dir, stateDirName, invitesFile))
	if strings.Contains(string(data), match[1]) {
		t.Error("the token itself was written to disk")
	}
}

func TestShareCanMakeACollaboratorLinkListItAndRevokeIt(t *testing.T) {
	dir := t.TempDir()
	out, _ := runShareCmd(t, dir, "--collaborator", "--label", "Sam", "--host", "h")
	if !strings.Contains(out, "look + add goals") {
		t.Fatalf("not a collaborator link:\n%s", out)
	}

	list, _ := runShareCmd(t, dir, "--list")
	idMatch := regexp.MustCompile(`(?m)^(\S+)\s+look \+ add goals\s+Sam`).FindStringSubmatch(list)
	if idMatch == nil {
		t.Fatalf("the invite is not in the list:\n%s", list)
	}

	if revoked, code := runShareCmd(t, dir, "--revoke", idMatch[1]); code != 0 || !strings.Contains(revoked, "no longer works") {
		t.Errorf("revoke: exit %d, %q", code, revoked)
	}
	if empty, _ := runShareCmd(t, dir, "--list"); !strings.Contains(empty, "No invites yet") {
		t.Errorf("after revoking: %q", empty)
	}
	if msg, code := runShareCmd(t, dir, "--revoke", "nope"); code == 0 || !strings.Contains(msg, "atrui share --list") {
		t.Errorf("revoking an unknown id: exit %d, %q, want a hint", code, msg)
	}
}

func TestTheLinkUsesThePortTheRunningDashboardRecorded(t *testing.T) {
	dir := t.TempDir()
	forget := recordDashboardAddr(dir, "[::]:4917")

	address, everywhere := dashboardAddress(dir, "box.local")
	forget()

	if address != "box.local:4917" || !everywhere {
		t.Errorf("address = %q, everywhere = %v", address, everywhere)
	}
	if _, err := os.Stat(filepath.Join(dir, stateDirName, dashboardAddrFS)); err == nil {
		t.Error("the recorded address was not removed when the dashboard stopped")
	}
}

func TestShareWarnsWhenNothingIsListeningForOtherComputers(t *testing.T) {
	out, _ := runShareCmd(t, t.TempDir(), "--host", "h")

	if !strings.Contains(out, "not running right now") {
		t.Errorf("no warning that the link cannot be opened yet:\n%s", out)
	}
}
