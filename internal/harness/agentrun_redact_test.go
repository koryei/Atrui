package harness

import (
	"path/filepath"
	"strings"
	"testing"
)

// Built at run time so no key-shaped text sits in the source file.
func fakeKey(n int) string { return "sk-" + strings.Repeat("a1b2c3d4", n) }

func TestASecretLookingValueIsHiddenAndTheRestOfTheFileIsKept(t *testing.T) {
	text := "const key = \"" + fakeKey(4) + "\"\nexpect(login(key)).toBe(true)\n"

	got, marks := redact([]byte(text))

	if strings.Contains(string(got), fakeKey(4)) {
		t.Fatalf("the value was sent: %s", got)
	}
	if !strings.Contains(string(got), "[REDACTED-1]") || !strings.Contains(string(got), "expect(login(key)).toBe(true)") {
		t.Errorf("got %q", got)
	}
	if string(restore(got, marks)) != text {
		t.Error("restoring must give back exactly the original")
	}
}

func TestEachValueKeepsItsOwnMarker(t *testing.T) {
	text := "a=" + fakeKey(3) + "\nb=" + fakeKey(5) + "\n"

	got, marks := redact([]byte(text))

	if !strings.Contains(string(got), "[REDACTED-1]") || !strings.Contains(string(got), "[REDACTED-2]") || len(marks) != 2 {
		t.Fatalf("got %q, marks %v", got, marks)
	}
	// An agent that swaps the two lines still gets each value back where it put the marker.
	swapped := "b=[REDACTED-2]\na=[REDACTED-1]\n"
	if string(restore([]byte(swapped), marks)) != "b="+fakeKey(5)+"\na="+fakeKey(3)+"\n" {
		t.Errorf("restore = %q", restore([]byte(swapped), marks))
	}
}

func TestAWholePrivateKeyBlockIsHiddenNotJustItsFirstLine(t *testing.T) {
	dashes := strings.Repeat("-", 5) // not typed out, so scanners do not mistake this file for a key
	block := dashes + "BEGIN RSA PRIVATE KEY" + dashes + "\nMIIEpAIBAAKCAQEA1234567890\nabcdefghijklmnop\n" + dashes + "END RSA PRIVATE KEY" + dashes

	got, _ := redact([]byte("before\n" + block + "\nafter\n"))

	if strings.Contains(string(got), "MIIEpAIBAAKCAQEA") || strings.Contains(string(got), "abcdefghijklmnop") {
		t.Errorf("the body of the key was sent: %s", got)
	}
	if !strings.Contains(string(got), "before") || !strings.Contains(string(got), "after") {
		t.Errorf("the text around it was lost: %s", got)
	}
}

func TestAMarkerTheAgentInventedIsLeftAlone(t *testing.T) {
	_, marks := redact([]byte("k=" + fakeKey(3)))

	got := restore([]byte("x=[REDACTED-9]"), marks)

	if string(got) != "x=[REDACTED-9]" {
		t.Errorf("got %q", got)
	}
}

func TestAFileWithNothingSecretIsNotTouched(t *testing.T) {
	got, marks := redact([]byte("plain text\n"))
	if string(got) != "plain text\n" || marks != nil {
		t.Errorf("got %q, marks %v", got, marks)
	}
}

// The real values never travel, and an edited file comes home with them in place.
func TestAnEditedFileComesBackWithItsRealValuesRestored(t *testing.T) {
	original := "const key = \"" + fakeKey(4) + "\"\nold line\n"
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"auth.test.ts": original})

	up, err := gatherUploads(dir, []string{"auth.test.ts"})
	if err != nil {
		t.Fatal(err)
	}
	sent := string(up.scoped[0].data)
	if strings.Contains(sent, fakeKey(4)) {
		t.Fatalf("the real value was sent: %s", sent)
	}

	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{"auth.test.ts": strings.Replace(sent, "old line", "new line", 1)}
	report, err := fetchChangesRestoring(t.Context(), fetchClient(t, f), "run_1", dir, []string{"auth.test.ts"}, nil, 0, 0, nil, up.marks)

	if err != nil || len(report.written) != 1 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	want := "const key = \"" + fakeKey(4) + "\"\nnew line\n"
	if got := readFile(t, filepath.Join(dir, "auth.test.ts")); got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
}

// Each of these shapes is a credential somebody could spend or impersonate
// with. The list is written out one by one so that a shape added later is a
// test away from being covered.
func TestEveryShapedSecretIsHidden(t *testing.T) {
	dashes := strings.Repeat("-", 5)
	cases := map[string]string{
		"a fine-grained GitHub token": "github_pat_" + strings.Repeat("A1b2C3", 5),
		"a Google API key":            "AIza" + strings.Repeat("a1B2c3D4e5", 4),
		"a Stripe live key":           "sk_live_" + strings.Repeat("a1B2c3", 4),
		"a webhook signing secret":    "whsec_" + strings.Repeat("a1B2c3", 4),
		"a Discord webhook":           "https://discord.com/api/webhooks/123456789/" + strings.Repeat("aB1", 12),
		"a Slack webhook":             "https://hooks.slack.com/services/T000/B000/" + strings.Repeat("aB1", 12),
		"a password in a URL":         "postgres://shopapp:hunter2isnotenough@db.internal:5432/shop",
		"a JSON web token":            "eyJhbGciOiJIUzI1NiJ9." + strings.Repeat("eyJzdWIiOiIx", 3) + "." + strings.Repeat("c2lnbmF0dXJl", 3),
		"an RSA key":                  dashes + "BEGIN RSA PRIVATE KEY" + dashes + "\nMIIEpAIBAAKCAQEA1234\n" + dashes + "END RSA PRIVATE KEY" + dashes,
	}

	for name, secret := range cases {
		message := "could not sign in: " + secret + " (reported by the provider)"
		scrubbed := ScrubSecrets(message)
		if strings.Contains(scrubbed, secret) {
			t.Errorf("%s was posted in full: %q", name, scrubbed)
		}
		if strings.Contains(scrubbed, "hunter2isnotenough") || strings.Contains(scrubbed, "MIIEpAIBAAKCAQEA1234") {
			t.Errorf("%s: part of the value survived: %q", name, scrubbed)
		}
		if !strings.Contains(scrubbed, "could not sign in") || !strings.Contains(scrubbed, "(reported by the provider)") {
			t.Errorf("%s: the sentence around it was lost: %q", name, scrubbed)
		}
	}
}

// Ordinary writing must survive: a scrubber that hides whole sentences teaches
// people to ignore it, and the value of an alert is its words.
func TestOrdinaryTextIsLeftAlone(t *testing.T) {
	text := "The test suite passed on main but failed on the stage branch (2 checks)."
	if got := ScrubSecrets(text); got != text {
		t.Errorf("ScrubSecrets changed plain text to %q", got)
	}
}
