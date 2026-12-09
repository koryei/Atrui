package update

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// localReleaseServer starts the https test server a release is served from, and
// tells the download client to accept it: the same two things an operator of a
// private mirror would do. The download rule itself is unchanged, so what the
// tests of that rule prove still holds.
func localReleaseServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)

	old := downloadClient
	trusted := *downloadClient
	// The test server's certificate is signed by itself, so it is trusted for
	// this test only. What is being tested is which addresses may be asked for,
	// not the public certificate authorities.
	trusted.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	downloadClient = &trusted
	t.Cleanup(func() { downloadClient = old })

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse %s: %v", srv.URL, err)
	}
	downloadHosts[u.Hostname()] = true
	t.Cleanup(func() { delete(downloadHosts, u.Hostname()) })
	return srv
}

func TestNewerComparesNumbersNotText(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.2.0", "v0.1.0", true},
		{"v0.10.0", "v0.9.0", true}, // text comparison would say false
		{"v1.0.0", "v0.99.99", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0", "v0.2.0", false},
		{"dev", "v0.1.0", false}, // a development build is older than any release
		{"v0.1.0", "dev", true},
		{"dev", "dev", false},
		{"v1.2.3-rc1", "v1.2.2", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// checkerFor points a checker at a test server instead of GitHub.
func checkerFor(t *testing.T, handler http.HandlerFunc) *githubChecker {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &githubChecker{repo: Repo, base: srv.URL, client: srv.Client()}
}

func TestLatestReadsTheNewestReleaseAndPicksThisComputersBuild(t *testing.T) {
	want := assetName(runtime.GOOS, runtime.GOARCH)
	c := checkerFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+Repo+"/releases/latest" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		// A build for another computer comes first, so picking the right one
		// is actually tested.
		w.Write([]byte(`{"tag_name":"v0.2.0","body":"Faster planning.",
			"assets":[
				{"name":"atrui_plan9_mips","browser_download_url":"https://example.invalid/wrong"},
				{"name":"` + want + `","browser_download_url":"https://example.invalid/right"}
			]}`))
	})

	release, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if release.Version != "v0.2.0" || release.Notes != "Faster planning." {
		t.Errorf("release = %+v", release)
	}
	if release.URL != "https://example.invalid/right" {
		t.Errorf("URL = %q, want this computer's build", release.URL)
	}
}

func TestLatestSaysThereIsNoReleaseYet(t *testing.T) {
	c := checkerFor(t, func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	})
	if _, err := c.Latest(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("err = %v, want ErrNoRelease", err)
	}
}

func TestLatestLeavesTheURLOutWhenTheReleaseHasNoBuildForThisComputer(t *testing.T) {
	c := checkerFor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.2.0","assets":[{"name":"atrui_plan9_mips","browser_download_url":"https://example.invalid/x"}]}`))
	})
	release, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if release.URL != "" {
		t.Errorf("URL = %q, want empty so Atrui builds the newest code", release.URL)
	}
}

// releaseServer serves one build and a SHA256SUMS file for it, and returns the
// release that points at both. sumOf is what the checksum file claims the
// build contains, which a test changes to simulate a tampered download.
func releaseServer(t *testing.T, build, sumOf string) Release {
	t.Helper()
	const asset = "atrui_test_build"
	sum := sha256.Sum256([]byte(sumOf))
	mux := http.NewServeMux()
	mux.HandleFunc("/build", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(build)) })
	mux.HandleFunc("/sums", func(w http.ResponseWriter, _ *http.Request) {
		// Two builds are listed, as in a real release, so the right line is
		// the one that must be picked.
		fmt.Fprintf(w, "%s  atrui_other_build\n%s  %s\n", strings.Repeat("0", 64), hex.EncodeToString(sum[:]), asset)
	})
	srv := localReleaseServer(t, mux)
	return Release{Version: "v0.2.0", URL: srv.URL + "/build", Asset: asset, ChecksumsURL: srv.URL + "/sums"}
}

func TestInstallSwapsTheProgramInOneStep(t *testing.T) {
	const newProgram = "#!/bin/sh\necho the new atrui\n"
	release := releaseServer(t, newProgram, newProgram)

	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Install(context.Background(), release, target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "v0.2.0" || got.Built {
		t.Errorf("result = %+v", got)
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != newProgram {
		t.Errorf("target holds %q, want the new program", data)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("the new program is not runnable: %v", info.Mode())
	}
	// Nothing is left behind beside the program.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("folder holds %d files, want only the program", len(entries))
	}
}

func TestAFailedDownloadLeavesTheOldProgramWorking(t *testing.T) {
	srv := localReleaseServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gone", http.StatusInternalServerError)
	}))

	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	release := releaseServer(t, "new", "new")
	release.URL = srv.URL // the build itself fails; the checksums are fine
	if _, err := Install(context.Background(), release, target); err == nil {
		t.Fatal("a failed download was reported as success")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", data)
	}
}

func TestCacheRemembersTheLastCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "update.json")

	// Never checked: a zero answer, not an error.
	c, err := ReadCache(path)
	if err != nil || !c.CheckedAt.IsZero() || c.Latest != "" {
		t.Fatalf("ReadCache on a missing file = %+v, %v", c, err)
	}

	want := Cache{CheckedAt: time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC), Latest: "v0.2.0"}
	if err := WriteCache(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CheckedAt.Equal(want.CheckedAt) || got.Latest != want.Latest {
		t.Errorf("ReadCache = %+v, want %+v", got, want)
	}
}

func TestADamagedCacheOnlyCostsOneExtraCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := ReadCache(path)
	if err != nil || c.Latest != "" {
		t.Fatalf("ReadCache on a damaged file = %+v, %v", c, err)
	}
}

// A server that answers "200 OK" with an empty body must not wipe the program.
func TestAnEmptyDownloadLeavesTheOldProgramWorking(t *testing.T) {
	srv := localReleaseServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	release := releaseServer(t, "new", "new")
	release.URL = srv.URL // the build comes back empty
	if _, err := Install(context.Background(), release, target); err == nil {
		t.Fatal("an empty download was reported as success")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", data)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".atrui-update-*")); len(left) != 0 {
		t.Errorf("a half-written file was left behind: %v", left)
	}
}

// installOver puts an "old" program in a folder and tries to install release
// over it, returning the error and what the program file holds afterwards.
func installOver(t *testing.T, release Release) (error, string, string) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Install(context.Background(), release, target)
	data, readErr := os.ReadFile(target)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return err, string(data), dir
}

func TestATamperedDownloadIsRefusedAndTheOldProgramStays(t *testing.T) {
	// The checksum file describes one program; the server hands out another.
	err, held, dir := installOver(t, releaseServer(t, "a different program", "the program the release was built from"))
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("error = %v, want ErrChecksumMismatch", err)
	}
	if held != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", held)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".atrui-update-*")); len(left) != 0 {
		t.Errorf("the rejected download was left behind: %v", left)
	}
}

func TestAReleaseWithoutChecksumsIsRefused(t *testing.T) {
	release := releaseServer(t, "new", "new")
	release.ChecksumsURL = ""
	err, held, _ := installOver(t, release)
	if !errors.Is(err, ErrNoChecksum) {
		t.Fatalf("error = %v, want ErrNoChecksum", err)
	}
	if held != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", held)
	}
}

func TestABuildThatTheChecksumsDoNotListIsRefused(t *testing.T) {
	release := releaseServer(t, "new", "new")
	release.Asset = "atrui_not_in_the_list"
	err, held, _ := installOver(t, release)
	if !errors.Is(err, ErrNoChecksum) {
		t.Fatalf("error = %v, want ErrNoChecksum", err)
	}
	if held != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", held)
	}
}

// Only GitHub serves a release, and only over https. A release that points
// anywhere else is refused before a byte is fetched, so a changed download
// address cannot make this computer fetch a program from somewhere else.
func TestADownloadAddressThatIsNotHttpsOnGitHubIsRefused(t *testing.T) {
	for _, raw := range []string{
		"http://github.com/koryei/atrui/releases/download/v0.2.0/atrui_linux_amd64",
		"http://objects.githubusercontent.com/x",
		"https://example.invalid/atrui_linux_amd64",
		"https://github.com.example.invalid/atrui",
		"https://raw.githubusercontent.com/koryei/atrui/main/atrui",
		"file:///tmp/atrui",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if err := checkDownloadURL(u); !errors.Is(err, ErrUntrustedDownload) {
			t.Errorf("%s was accepted: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"https://github.com/koryei/atrui/releases/download/v0.2.0/atrui_linux_amd64",
		"https://objects.githubusercontent.com/github-production-release-asset/x?sig=y",
		"https://release-assets.githubusercontent.com/github-production-release-asset/x",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if err := checkDownloadURL(u); err != nil {
			t.Errorf("%s was refused: %v", raw, err)
		}
	}
}

// A redirect is the step that actually leaves GitHub's front door, so it is
// checked as strictly as the address in the release.
func TestARedirectToAnotherComputerIsRefused(t *testing.T) {
	srv := localReleaseServer(t, func() http.Handler {
		mux := http.NewServeMux()
		sum := sha256.Sum256([]byte("new"))
		mux.HandleFunc("/sums", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, "%s  atrui_test_build\n", hex.EncodeToString(sum[:]))
		})
		mux.HandleFunc("/build", func(w http.ResponseWriter, r *http.Request) {
			// GitHub answers a download by pointing at its own file store.
			// Anything else is where an attacker would like this to go.
			http.Redirect(w, r, "https://example.invalid/atrui", http.StatusFound)
		})
		return mux
	}())

	release := Release{
		Version:      "v0.2.0",
		URL:          srv.URL + "/build",
		Asset:        "atrui_test_build",
		ChecksumsURL: srv.URL + "/sums",
	}
	err, held, dir := installOver(t, release)
	if !errors.Is(err, ErrUntrustedDownload) {
		t.Fatalf("error = %v, want ErrUntrustedDownload", err)
	}
	if held != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", held)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".atrui-update-*")); len(left) != 0 {
		t.Errorf("the refused download was left behind: %v", left)
	}
}

// A download that keeps handing out bytes is cut off at the limit, so an
// address that is not a release cannot fill the disk. The limit is passed in
// here so the test does not have to send 128 MiB to prove it.
func TestADownloadBiggerThanTheLimitIsRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := replace(target, limitedBody(strings.NewReader(strings.Repeat("x", 64)), 32), "")
	if !errors.Is(err, ErrDownloadTooLarge) {
		t.Fatalf("error = %v, want ErrDownloadTooLarge", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", data)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".atrui-update-*")); len(left) != 0 {
		t.Errorf("the oversized download was left behind: %v", left)
	}
}

// A server can also say up front how big the answer is. That number is checked
// before anything is read, so an impossible size costs no time and no disk.
func TestADownloadThatSaysItIsTooBigIsRefusedWithoutReadingIt(t *testing.T) {
	srv := localReleaseServer(t, func() http.Handler {
		mux := http.NewServeMux()
		sum := sha256.Sum256([]byte("new"))
		mux.HandleFunc("/sums", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, "%s  atrui_test_build\n", hex.EncodeToString(sum[:]))
		})
		mux.HandleFunc("/build", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "2000000000")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("new"))
		})
		return mux
	}())

	release := Release{
		Version:      "v0.2.0",
		URL:          srv.URL + "/build",
		Asset:        "atrui_test_build",
		ChecksumsURL: srv.URL + "/sums",
	}
	// The checksum has to be read first, and only then is the size known.
	err, held, _ := installOver(t, release)
	if !errors.Is(err, ErrDownloadTooLarge) {
		t.Fatalf("error = %v, want ErrDownloadTooLarge", err)
	}
	if held != "the old atrui" {
		t.Errorf("target holds %q, want the old program untouched", held)
	}
}

func TestFindChecksumReadsWhatSha256sumPrints(t *testing.T) {
	good := strings.Repeat("ab", 32)
	sums := "# comment line\n" + good + "  atrui_linux_amd64\n" + strings.Repeat("CD", 32) + " *atrui_windows_amd64.exe\n"
	if got, err := findChecksum(sums, "atrui_linux_amd64"); err != nil || got != good {
		t.Errorf("linux = %q, %v", got, err)
	}
	if got, err := findChecksum(sums, "atrui_windows_amd64.exe"); err != nil || got != strings.Repeat("cd", 32) {
		t.Errorf("windows (binary mark, upper case) = %q, %v", got, err)
	}
	if _, err := findChecksum(sums, "atrui_plan9_mips"); !errors.Is(err, ErrNoChecksum) {
		t.Errorf("an unlisted build gave %v, want ErrNoChecksum", err)
	}
	if _, err := findChecksum("abc  atrui_linux_amd64\n", "atrui_linux_amd64"); err == nil {
		t.Error("a checksum that is not 64 hex digits was accepted")
	}
}

func TestLatestFindsTheChecksumsFileAndThisBuildsName(t *testing.T) {
	want := assetName(runtime.GOOS, runtime.GOARCH)
	c := checkerFor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.2.0","assets":[
			{"name":"SHA256SUMS","browser_download_url":"https://example.invalid/sums"},
			{"name":"` + want + `","browser_download_url":"https://example.invalid/build"}]}`))
	})
	release, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if release.ChecksumsURL != "https://example.invalid/sums" || release.Asset != want {
		t.Errorf("release = %+v", release)
	}
}

func TestHeadReadsTheCommitAtTheTipOfMain(t *testing.T) {
	const sha = "c8b24d3f624d4c1f9a3e7b1d0e5f6a7b8c9d0e1f"
	c := checkerFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+Repo+"/commits/main" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		if r.Header.Get("Accept") != "application/vnd.github.sha" {
			t.Errorf("Accept = %q, want the sha media type", r.Header.Get("Accept"))
		}
		w.Write([]byte(sha + "\n"))
	})
	got, err := c.Head(context.Background())
	if err != nil || got != sha {
		t.Fatalf("Head = %q, %v", got, err)
	}
}

func TestHeadRefusesAnswersThatAreNotACommit(t *testing.T) {
	c := checkerFor(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("nope")) })
	if _, err := c.Head(context.Background()); err == nil {
		t.Error("a short answer was accepted as a commit")
	}
	down := checkerFor(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", http.StatusForbidden) })
	if _, err := down.Head(context.Background()); err == nil {
		t.Error("an HTTP error was accepted")
	}
}

func TestSameCommitAcceptsAShortenedHashButNeverAnEmptyOne(t *testing.T) {
	full := "56449dd74362877a9bbed2b4559cc88e425f5f80"
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"56449dd74362", full, true},
		{full, "56449dd74362", true},
		{"56449DD74362", full, true},
		{"56449dd74362", "c8b24d3f624d4c1f9a3e7b1d0e5f6a7b8c9d0e1f", false},
		{"", full, false},
		{"", "", false},
		{"5644", full, false}, // too short to mean anything
	} {
		if got := SameCommit(c.a, c.b); got != c.want {
			t.Errorf("SameCommit(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// The remembered answer is small but private to the user: it says when this
// computer last went looking for a release. It and its folder stay owner-only.
func TestTheUpdateCacheAndItsFolderStayOwnerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".atrui")
	path := filepath.Join(dir, "update.json")
	if err := WriteCache(path, Cache{Latest: "v0.2.0"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		path string
		mode os.FileMode
	}{
		{dir, 0o700},
		{path, 0o600},
	} {
		info, err := os.Stat(want.path)
		if err != nil {
			t.Fatalf("stat %s: %v", want.path, err)
		}
		if got := info.Mode().Perm(); got != want.mode {
			t.Errorf("%s mode = %o, want %o", filepath.Base(want.path), got, want.mode)
		}
	}
}
