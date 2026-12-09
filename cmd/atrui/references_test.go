package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func projectWith(t *testing.T, files map[string]string) *referenceReader {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newReferenceReader(dir)
}

func TestAtFilesAreReadFromTheProject(t *testing.T) {
	r := projectWith(t, map[string]string{"SPEC.md": "Build a shop.", "docs/brand.md": "Use teal."})

	refs, err := r.files("Build it like @SPEC.md and follow @docs/brand.md, please. Again @SPEC.md.")

	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].Label != "SPEC.md" || refs[0].Body != "Build a shop." || refs[1].Body != "Use teal." {
		t.Errorf("refs = %+v", refs)
	}
}

func TestPunctuationAfterAFileNameIsNotPartOfIt(t *testing.T) {
	r := projectWith(t, map[string]string{"SPEC.md": "x"})
	refs, err := r.files("See @SPEC.md.")
	if err != nil || len(refs) != 1 || refs[0].Label != "SPEC.md" {
		t.Fatalf("refs = %+v, err = %v", refs, err)
	}
}

func TestAnEmailAddressIsNotAFileReference(t *testing.T) {
	r := projectWith(t, nil)
	refs, err := r.files("send mail to me@home.com when done")
	if err != nil || len(refs) != 0 {
		t.Errorf("refs = %+v, err = %v", refs, err)
	}
}

func TestAMissingFileStopsTheGoalWithAPlainSentence(t *testing.T) {
	_, err := projectWith(t, nil).files("use @NOPE.md")
	if err == nil || !strings.Contains(err.Error(), "could not find @NOPE.md") {
		t.Errorf("err = %v", err)
	}
}

func TestFilesOutsideTheProjectAndSecretsAreRefused(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("private"), 0o644)
	r := projectWith(t, map[string]string{
		".env":          "AGENTRUN_KEY_1=ar_live_abcdefgh",
		"deploy.txt":    "key: sk-abcdefghijklmnopqrstuvwxyz",
		"binary.dat":    "a\x00b",
		"server.pem":    "x",
		"fine/notes.md": "ok",
	})
	if err := os.Symlink(outside, filepath.Join(r.dir, "escape")); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}

	for _, mention := range []string{"@../notes.txt", "@escape/notes.txt", "@.env", "@deploy.txt", "@binary.dat", "@server.pem"} {
		if _, err := r.files("use " + mention); err == nil {
			t.Errorf("%s was attached", mention)
		}
	}
	if refs, err := r.files("use @fine"); err != nil || !strings.Contains(refs[0].Body, "- notes.md") {
		t.Errorf("a folder should list its files: %+v, %v", refs, err)
	}
}

func TestABigFileIsCutShortAndSaysSo(t *testing.T) {
	r := projectWith(t, map[string]string{"big.md": strings.Repeat("word ", 20000)})
	refs, err := r.files("@big.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs[0].Body) > maxFileBytes+100 || !strings.Contains(refs[0].Body, "rest of this file is not included") {
		t.Errorf("body is %d bytes and does not say it was cut", len(refs[0].Body))
	}
}

// openToLocalhost lets the reader reach the test server, which is on a private
// address the real reader would (rightly) refuse.
func openToLocalhost(r *referenceReader) {
	r.client = &http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{}).DialContext}}
}

func TestLinksAreReadAndReducedToText(t *testing.T) {
	page := `<html><head><style>p{}</style><script>alert(1)</script></head><body><h1>Pricing</h1><p>Three plans &amp; a trial.</p></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(page))
	}))
	defer srv.Close()
	r := projectWith(t, nil)
	openToLocalhost(r)

	refs := r.links(context.Background(), "match the style of "+srv.URL+"/pricing.")

	if len(refs) != 1 || refs[0].Problem != "" {
		t.Fatalf("refs = %+v", refs)
	}
	body := refs[0].Body
	if !strings.Contains(body, "Pricing") || !strings.Contains(body, "Three plans & a trial.") {
		t.Errorf("the words are missing: %q", body)
	}
	if strings.Contains(body, "alert") || strings.Contains(body, "<") {
		t.Errorf("markup or script survived: %q", body)
	}
}

func TestALinkThatFailsIsNotedNotFatal(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := projectWith(t, nil)
	openToLocalhost(r)

	refs := r.links(context.Background(), srv.URL+"/gone")

	if len(refs) != 1 || refs[0].Problem == "" || refs[0].Body != "" {
		t.Fatalf("refs = %+v", refs)
	}
	if got := describeReferences(refs, 1000); !strings.Contains(got, "could not be read") {
		t.Errorf("the model is not told the link was missing: %q", got)
	}
}

// The real reader must never open an address on the owner's own network, so a
// collaborator cannot use Atrui to look around inside it.
func TestTheRealReaderRefusesPrivateAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("internal secrets"))
	}))
	defer srv.Close()

	refs := projectWith(t, nil).links(context.Background(), srv.URL)

	if len(refs) != 1 || refs[0].Body != "" || !strings.Contains(refs[0].Problem, "private") {
		t.Fatalf("refs = %+v", refs)
	}
}

func TestReferenceMaterialStaysWithinItsBudget(t *testing.T) {
	refs := []reference{{Label: "a", Body: strings.Repeat("x", 600)}, {Label: "b", Body: strings.Repeat("y", 600)}}
	got := describeReferences(refs, 800)
	if len(got) > 900 || !strings.Contains(got, "b (left out") {
		t.Errorf("budget not kept (%d bytes): %q", len(got), got)
	}
}

// A long plan such as V1.md used to vanish from every task. Now the workers
// see its opening, and are told it was cut.
func TestALongReferenceIsCutNotDropped(t *testing.T) {
	var lines []string
	for i := 0; i < 400; i++ {
		lines = append(lines, fmt.Sprintf("line %03d of the plan", i))
	}
	refs := []reference{{Label: "V1.md", Body: strings.Join(lines, "\n")}}

	got := describeReferences(refs, 2000)

	if len(got) > 2000 {
		t.Errorf("budget broken (%d bytes)", len(got))
	}
	for _, want := range []string{"V1.md (first part only", "line 000 of the plan", "left out to keep the task short"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "line 399") || strings.Contains(got, "too much reference material") {
		t.Errorf("the tail should be cut and the reference not dropped: %q", got)
	}
}

func TestACutReferenceEndsOnAWholeLineAndCharacter(t *testing.T) {
	refs := []reference{{Label: "notes", Body: strings.Repeat("héllo wörld\n", 300)}}

	got := describeReferences(refs, 1500)

	if !utf8.ValidString(got) {
		t.Fatalf("cut in the middle of a character: %q", got)
	}
	body := got[strings.Index(got, ") ---\n")+len(") ---\n") : strings.Index(got, "\n[...")]
	if !strings.HasSuffix(body, "wörld") {
		t.Errorf("did not end on a whole line: %q", body[len(body)-20:])
	}
}

func TestSmallReferencesAreUnchangedAndShareTheBudget(t *testing.T) {
	refs := []reference{{Label: "a", Body: "short"}, {Label: "b", Body: strings.Repeat("y", 5000)}}

	got := describeReferences(refs, 2000)

	if !strings.Contains(got, "--- a ---\nshort\n") {
		t.Errorf("a small reference changed: %q", got)
	}
	if !strings.Contains(got, "b (first part only") || len(got) > 2000 {
		t.Errorf("the second reference should be cut to what is left (%d bytes): %q", len(got), got)
	}
}

func TestAReferenceWithNoRoomLeftIsNamedAsLeftOut(t *testing.T) {
	refs := []reference{{Label: "a", Body: strings.Repeat("x", 700)}, {Label: "b", Body: strings.Repeat("y", 5000)}}

	got := describeReferences(refs, 900)

	if !strings.Contains(got, "b (left out: too much reference material)") {
		t.Errorf("got %q", got)
	}
}

func TestReferencesBlockAtruiGitSymlinksAndCGNAT(t *testing.T) {
	r := projectWith(t, map[string]string{
		".atrui/passcode":    "123456",
		".atrui/session.key": "hmac-secret",
		".git/config":        "[core]\n",
		".env":               "OPENAI_API_KEY=sk-test",
	})
	if err := os.Symlink(filepath.Join(r.dir, ".env"), filepath.Join(r.dir, "alias.txt")); err != nil {
		t.Skip("cannot make symlink:", err)
	}
	if err := os.Symlink(filepath.Join(r.dir, ".atrui", "passcode"), filepath.Join(r.dir, "code.txt")); err != nil {
		t.Skip("cannot make symlink:", err)
	}

	for _, mention := range []string{
		"@.atrui/passcode",
		"@.atrui/session.key",
		"@.ATRUI/passcode",
		"@.atrui",
		"@.git/config",
		"@.GIT/config",
		"@alias.txt",
		"@code.txt",
	} {
		if _, err := r.files("check " + mention); err == nil {
			t.Errorf("%s was attached, want refusal", mention)
		}
	}

	for _, addr := range []string{"100.64.0.1", "100.127.255.254", "::ffff:100.64.0.1", "0.0.0.1", "169.254.169.254", "fc00::1"} {
		if ip := net.ParseIP(addr); isPublic(ip) {
			t.Errorf("isPublic(%s) = true, want false", addr)
		}
	}
	for _, addr := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if ip := net.ParseIP(addr); !isPublic(ip) {
			t.Errorf("isPublic(%s) = false, want true", addr)
		}
	}
}
