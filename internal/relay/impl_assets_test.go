package relay

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The landing page (site/) is the source of the brand files. The Cloudflare
// Worker and the Go relay each carry a copy, because each has to serve them
// itself. These tests keep the copies from drifting apart.

func brandFiles(t *testing.T) []string {
	t.Helper()
	var names []string
	err := fs.WalkDir(staticFiles, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, strings.TrimPrefix(p, "static/"))
		}
		return err
	})
	if err != nil || len(names) == 0 {
		t.Fatalf("no brand files embedded: %v", err)
	}
	return names
}

func TestEveryCopyOfTheBrandFilesMatchesTheLandingPage(t *testing.T) {
	for _, name := range brandFiles(t) {
		want, err := os.ReadFile(filepath.Join("..", "..", "site", name))
		if err != nil {
			t.Fatalf("%s is not in site/: %v", name, err)
		}
		embedded, _ := staticFiles.ReadFile("static/" + name)
		if !bytes.Equal(embedded, want) {
			t.Errorf("internal/relay/static/%s differs from site/%s: copy it again", name, name)
		}
		worker, err := os.ReadFile(filepath.Join("..", "..", "relay-worker", "public", name))
		if err != nil {
			t.Errorf("relay-worker/public/%s is missing: %v", name, err)
		} else if !bytes.Equal(worker, want) {
			t.Errorf("relay-worker/public/%s differs from site/%s: copy it again", name, name)
		}
	}
}

func TestTheHomePageEveryRelayShowsIsTheSameText(t *testing.T) {
	js, err := os.ReadFile(filepath.Join("..", "..", "relay-worker", "src", "home.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(js)
	start := strings.Index(text, "String.raw`") + len("String.raw`")
	end := strings.Index(text[start:], "`;\n") + start
	if start < len("String.raw`") || end < start {
		t.Fatal("could not find the page in relay-worker/src/home.js")
	}
	if text[start:end] != homePage {
		t.Fatal("internal/relay/impl_home.go and relay-worker/src/home.js show different pages: edit home.js, then copy it across")
	}
}

func TestTheHomePageOnlyUsesFilesThatAreServed(t *testing.T) {
	have := map[string]bool{"/site.webmanifest": true, "/favicon.ico": true}
	for _, name := range brandFiles(t) {
		have["/"+name] = true
	}
	for _, line := range strings.Split(homePage, "\n") {
		for _, attr := range []string{`href="/`, `src="/`, `url("/`} {
			if i := strings.Index(line, attr); i >= 0 {
				ref := line[i+len(attr)-1:]
				ref = ref[:strings.IndexAny(ref, `"?#`)]
				if ref != "/" && !have[ref] && !strings.HasPrefix(ref, "/pair") {
					t.Errorf("the home page asks for %s, which no relay serves", ref)
				}
			}
		}
	}
}
