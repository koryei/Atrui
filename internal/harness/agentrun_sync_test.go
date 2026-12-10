package harness

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// ---- the address ------------------------------------------------------

func TestNormalizeAgentRunBaseAddsV2OnlyWhenMissing(t *testing.T) {
	good := map[string]string{
		"https://api.agentrun.ai":       "https://api.agentrun.ai/v2",
		"https://api.agentrun.ai/":      "https://api.agentrun.ai/v2",
		"https://api.agentrun.ai/v2":    "https://api.agentrun.ai/v2",
		"https://api.agentrun.ai/v2/":   "https://api.agentrun.ai/v2",
		"http://127.0.0.1:8080":         "http://127.0.0.1:8080/v2",
		"https://example.test/proxy/v2": "https://example.test/proxy/v2",
		"https://example.test/agentrun": "https://example.test/agentrun/v2",
	}
	for in, want := range good {
		if got, err := normalizeAgentRunBase(in); err != nil || got != want {
			t.Errorf("normalizeAgentRunBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	bad := []string{
		"", "api.agentrun.ai", "ftp://api.agentrun.ai",
		"https://user:pass@api.agentrun.ai", "https://api.agentrun.ai/v2?x=1", "https://api.agentrun.ai/#top",
	}
	for _, in := range bad {
		if got, err := normalizeAgentRunBase(in); err == nil {
			t.Errorf("normalizeAgentRunBase(%q) = %q, want an error", in, got)
		}
	}
}

// ---- what is sent up --------------------------------------------------

func TestGatherUploadsSkipsHiddenAndBuildFilesAndHidesSecretValues(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"greeting.txt":            "hi\n",                                  // in scope
		"docs/page.txt":           "page\n",                                // in scope
		"README.md":               "# readme\n",                            // context
		"internal/x/interface.go": "package x\n",                           // context
		".env":                    "TOKEN=1\n",                             // hidden
		".git/config":             "[core]\n",                              // hidden folder
		"deploy.pem":              "pem\n",                                 // secret name
		"id_rsa":                  "key\n",                                 // secret name
		"data.db":                 "db\n",                                  // secret name
		"node_modules/pkg/a.js":   "x\n",                                   // build folder
		"bin/atrui":               "binary\n",                              // build folder
		"notes.txt":               "a token: " + liveKeyLookalike() + "\n", // secret text, outside scope
		"docs/leak.txt":           "key " + liveKeyLookalike() + "\n",      // secret text, inside scope
		"image.bin":               "a\x00b",                                // not text
	})

	up, err := gatherUploads(dir, []string{"greeting.txt", "docs/"})
	if err != nil {
		t.Fatal(err)
	}

	var scoped []string
	for _, f := range up.scoped {
		scoped = append(scoped, f.rel)
	}
	if !slices.Equal(scoped, []string{"docs/leak.txt", "docs/page.txt", "greeting.txt"}) {
		t.Errorf("scoped files = %v, want docs/leak.txt, docs/page.txt and greeting.txt", scoped)
	}
	bundle := string(up.context)
	for _, want := range []string{"README.md", "internal/x/interface.go"} {
		if !strings.Contains(bundle, "===== "+want+" =====") {
			t.Errorf("the context bundle lacks %s", want)
		}
	}
	for _, never := range []string{".env", "deploy.pem", "id_rsa", "data.db", "node_modules", "bin/atrui", "image.bin", ".git"} {
		if strings.Contains(bundle, never) {
			t.Errorf("the context bundle mentions %s", never)
		}
	}
	if strings.Contains(bundle, liveKeyLookalike()) {
		t.Error("a key-like text reached the bundle")
	}
	// A file with a key-like value is still sent, with only the value hidden.
	if !slices.Equal(up.redacted, []string{"docs/leak.txt", "notes.txt"}) {
		t.Errorf("redacted = %v, want the two files that held a key-like text", up.redacted)
	}
	if !strings.Contains(bundle, "===== notes.txt =====\na token: [REDACTED-1]") {
		t.Errorf("the other file should be in the bundle with its value hidden:\n%s", bundle)
	}
	if !slices.Contains(scoped, "docs/leak.txt") {
		t.Errorf("a file in scope with a key-like value must still be sent: %v", scoped)
	}
	// The top-level files come before the deeper ones.
	if strings.Index(bundle, "README.md") > strings.Index(bundle, "interface.go") {
		t.Error("top-level files should come first in the bundle")
	}
}

// liveKeyLookalike is text shaped like a hosted AgentRun key. It is built in two
// pieces so that no file in this repository holds a key-shaped string.
func liveKeyLookalike() string { return "ar_live_" + strings.Repeat("a1", 8) }

func TestGatherUploadsKeepsTheBundleSmall(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{}
	for i := range 40 {
		files["pkg/f"+string(rune('a'+i%26))+string(rune('a'+i/26))+".go"] = strings.Repeat("x", maxContextFile-10)
	}
	writeTree(t, dir, files)

	up, err := gatherUploads(dir, []string{"out.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(up.context) > maxContextTotal {
		t.Errorf("the bundle is %d bytes, over the %d limit", len(up.context), maxContextTotal)
	}
}

func TestGatherUploadsIgnoresSymbolicLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	secretDir := t.TempDir()
	writeTree(t, secretDir, map[string]string{"outside.txt": "outside the project\n"})
	dir := t.TempDir()
	must(t, os.Symlink(filepath.Join(secretDir, "outside.txt"), filepath.Join(dir, "link.txt")))
	must(t, os.Symlink(secretDir, filepath.Join(dir, "linkdir")))

	up, err := gatherUploads(dir, []string{"link.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(up.scoped) != 0 || strings.Contains(string(up.context), "outside the project") {
		t.Errorf("a linked file was sent: scoped = %v", up.scoped)
	}
}

// ---- what is brought back ---------------------------------------------

func fetchClient(t *testing.T, f *fakeAgentRun) *arClient {
	t.Helper()
	c, err := newARClient(http.DefaultClient, f.endpoint(), testKey)
	must(t, err)
	return c
}

func TestFetchChangesWritesOnlyInScopeFilesAndCountsTheRest(t *testing.T) {
	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{
		"greeting.txt":     "new\n",             // changed
		"docs/same.txt":    "same\n",            // identical to what is there
		"docs/deep/new.go": "package deep\n",    // new, in a new folder
		"src/other.go":     "package src\n",     // out of scope
		".hidden/x":        "x",                 // hidden
		"ATRUI_CONTEXT.md": "never copied back", // our own bundle
	}
	f.incompleteFor = 2 // the list is "not complete" twice before it is
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"greeting.txt": "old\n", "docs/same.txt": "same\n"})

	report, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"greeting.txt", "docs"}, 2*time.Second, time.Millisecond)

	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(report.written, []string{"docs/deep/new.go", "greeting.txt"}) || report.unchanged != 1 || !slices.Equal(report.ignored, []string{"src/other.go"}) {
		t.Errorf("report = %+v", report)
	}
	if readFile(t, filepath.Join(dir, "greeting.txt")) != "new\n" || readFile(t, filepath.Join(dir, "docs/deep/new.go")) != "package deep\n" {
		t.Error("the in-scope files were not written")
	}
	for _, name := range []string{"src/other.go", ".hidden/x", "ATRUI_CONTEXT.md"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			t.Errorf("%s should not have been written", name)
		}
	}
	f.snapshot(func() {
		if f.listCalls != 3 {
			t.Errorf("the list was read %d times, want 3 (two incomplete, one complete)", f.listCalls)
		}
	})
}

func TestFetchChangesDoesNotTrustAnIncompleteOrCutShortList(t *testing.T) {
	t.Run("never complete", func(t *testing.T) {
		f := newFakeAgentRun(t)
		f.outFiles = map[string]string{"greeting.txt": "x"}
		f.incompleteFor = 1 << 20
		_, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", t.TempDir(), []string{"greeting.txt"}, 30*time.Millisecond, time.Millisecond)
		if err == nil {
			t.Error("a list that is never complete must be an error")
		}
	})
	t.Run("truncated", func(t *testing.T) {
		f := newFakeAgentRun(t)
		f.outFiles = map[string]string{"greeting.txt": "x"}
		f.truncated = true
		dir := t.TempDir()
		_, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"greeting.txt"}, time.Second, time.Millisecond)
		if err == nil {
			t.Error("a cut-short list must be an error")
		}
		if _, statErr := os.Stat(filepath.Join(dir, "greeting.txt")); statErr == nil {
			t.Error("nothing should be written from a list that cannot be trusted")
		}
	})
}

func TestFetchChangesRefusesPathsThatLeaveTheFolder(t *testing.T) {
	outside := t.TempDir()
	cases := map[string]string{
		"parent folder": "../escape.txt",
		"absolute path": filepath.ToSlash(filepath.Join(outside, "escape.txt")),
	}
	for name, evil := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeAgentRun(t)
			f.outFiles = map[string]string{evil: "must not appear"}
			parent := t.TempDir()
			dir := filepath.Join(parent, "work")
			must(t, os.MkdirAll(dir, 0o755))

			// Scope "." puts every path in scope, so only the path checks stand guard.
			_, _ = fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"."}, time.Second, time.Millisecond)

			for _, where := range []string{filepath.Join(parent, "escape.txt"), filepath.Join(outside, "escape.txt")} {
				if _, err := os.Stat(where); err == nil {
					t.Errorf("a file was written to %s", where)
				}
			}
		})
	}
}

func TestFetchChangesRefusesToWriteThroughALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{"docs/trick.txt": "must not appear"}
	outside := t.TempDir()
	dir := t.TempDir()
	must(t, os.Symlink(outside, filepath.Join(dir, "docs"))) // docs/ leads out of the project

	_, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"docs"}, time.Second, time.Millisecond)

	if err == nil {
		t.Error("writing through a link that leaves the project must be refused")
	}
	if _, statErr := os.Stat(filepath.Join(outside, "trick.txt")); statErr == nil {
		t.Error("a file was written through the link")
	}
}

func TestFetchChangesRefusesDanglingSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	f := newFakeAgentRun(t)
	f.outFiles = map[string]string{"docs/dangling.txt": "must not appear"}
	outside := t.TempDir()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "docs"), 0o755))
	must(t, os.Symlink(filepath.Join(outside, "created.txt"), filepath.Join(dir, "docs", "dangling.txt")))

	_, err := fetchChanges(t.Context(), fetchClient(t, f), "run_1", dir, []string{"docs/"}, time.Second, time.Millisecond)

	if err == nil {
		t.Error("writing through a dangling symlink must be refused")
	}
	if _, statErr := os.Stat(filepath.Join(outside, "created.txt")); statErr == nil {
		t.Error("a file was created outside the worktree via dangling symlink")
	}
}

// A project's BRAND_KIT.md must reach every agent, even when the project has
// more top-level reading material than the bundle can hold.
func TestBrandKitAlwaysReachesTheAgent(t *testing.T) {
	dir := t.TempDir()
	// Four near-full files use up the bundle, so a kit sorted after them would
	// be dropped unless it is given its place first.
	kit := "amber is the only accent. " + strings.Repeat("flat fills, hairlines. ", 8) + "\n"
	files := map[string]string{"BRAND_KIT.md": kit, "task.txt": "x\n"}
	for i := 0; i < 6; i++ {
		files[fmt.Sprintf("AAA_notes_%d.md", i)] = strings.Repeat("x", maxContextFile-100)
	}
	writeTree(t, dir, files)

	up, err := gatherUploads(dir, []string{"task.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(up.context), "===== BRAND_KIT.md =====\namber is the only accent") {
		t.Error("the context bundle lacks BRAND_KIT.md")
	}
	if !strings.Contains(agentInstructions, "BRAND_KIT.md") {
		t.Error("the agent's standing orders do not mention the brand kit")
	}
}
