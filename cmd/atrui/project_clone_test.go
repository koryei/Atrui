package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A folder that is already on this computer is used as it is, so adding a
// project never clones over something that is already there.
func TestAddingAFolderUsesItAsItIs(t *testing.T) {
	dir := t.TempDir()
	got, note, err := resolveProjectPath(context.Background(), dir)
	if err != nil {
		t.Fatalf("adding %s failed: %v", dir, err)
	}
	if got != dir {
		t.Errorf("resolved to %q, want %q", got, dir)
	}
	if note != "" {
		t.Errorf("a folder that was already there reported %q", note)
	}
}

// A leading ~ is expanded, because that is how a person writes a home folder.
func TestAddingAFolderExpandsHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder in this environment")
	}
	got, err := expandHome("~/code/remy")
	if err != nil {
		t.Fatalf("expandHome failed: %v", err)
	}
	if want := filepath.Join(home, "code/remy"); got != want {
		t.Errorf("expandHome = %q, want %q", got, want)
	}
	// A path with no ~ is left alone, so a relative path still works.
	if got, _ := expandHome("code/remy"); got != "code/remy" {
		t.Errorf("expandHome changed a plain path to %q", got)
	}
}

// A folder that is not there and does not look like a link is refused with a
// sentence that says what to do instead.
func TestAddingSomethingThatIsNeitherAFolderNorALinkIsRefused(t *testing.T) {
	_, _, err := resolveProjectPath(context.Background(), "/definitely/not/here")
	if err == nil {
		t.Fatal("a missing folder was accepted")
	}
	if !strings.Contains(err.Error(), "does not look like a repository link") {
		t.Errorf("the refusal does not explain itself: %v", err)
	}
}

// The forms a person actually pastes are recognised as links.
func TestRepositoryLinksAreRecognised(t *testing.T) {
	for _, link := range []string{
		"https://github.com/koryei/Atrui",
		"http://example.com/acme/site.git",
		"ssh://git@example.com/acme/site",
		"git@github.com:koryei/Atrui.git",
		"koryei/Atrui",
	} {
		if !looksLikeRepoURL(link) {
			t.Errorf("%q was not recognised as a link", link)
		}
	}
	for _, notLink := range []string{"remy", "./remy", "/code/remy", "a/b/c"} {
		if looksLikeRepoURL(notLink) {
			t.Errorf("%q was treated as a link", notLink)
		}
	}
}

// The folder a clone lands in is named after the repository, without the .git
// suffix, and a bare owner/name is expanded to GitHub.
func TestACloneIsNamedAfterItsRepository(t *testing.T) {
	cases := map[string]string{
		"https://github.com/koryei/Atrui":     "Atrui",
		"https://github.com/koryei/Atrui.git": "Atrui",
		"https://github.com/koryei/Atrui/":    "Atrui",
		"git@github.com:koryei/Atrui.git":     "Atrui",
		"koryei/Atrui":                        "Atrui",
	}
	for link, want := range cases {
		if got := repoName(link); got != want {
			t.Errorf("repoName(%q) = %q, want %q", link, got, want)
		}
	}
	if got := cloneURL("koryei/Atrui"); got != "https://github.com/koryei/Atrui" {
		t.Errorf("cloneURL expanded to %q", got)
	}
	if got := cloneURL("https://example.com/acme/site"); got != "https://example.com/acme/site" {
		t.Errorf("cloneURL rewrote a full address to %q", got)
	}
}
