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
