package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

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

func TestInstallSwapsTheProgramInOneStep(t *testing.T) {
	const newProgram = "#!/bin/sh\necho the new atrui\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(newProgram))
	}))
	defer srv.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Install(context.Background(), Release{Version: "v0.2.0", URL: srv.URL}, target)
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gone", http.StatusInternalServerError)
	}))
	defer srv.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(context.Background(), Release{Version: "v0.2.0", URL: srv.URL}, target); err == nil {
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(context.Background(), Release{Version: "v0.2.0", URL: srv.URL}, target); err == nil {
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
