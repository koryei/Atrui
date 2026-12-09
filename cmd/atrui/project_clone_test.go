package main

import (
	"context"
	"os"
	"os/exec"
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

// A name that is not a folder name would put the clone over the folder that
// holds it: ".." is the parent, "." is the same folder, and an empty name is
// nowhere. Those links are refused instead of being turned into a path.
func TestARepositoryNameThatIsNotAFolderIsRefused(t *testing.T) {
	for _, link := range []string{
		"https://example.com/acme/..",
		"https://example.com/acme/.",
		"https://example.com/acme/.git",
		"git@example.com:acme/..",
		"https://example.com/acme/.hidden",
	} {
		if got := repoName(link); got != "" {
			t.Errorf("repoName(%q) = %q, want it refused", link, got)
		}
	}
	// Adding one says why, rather than cloning somewhere unexpected.
	if _, _, err := resolveProjectPath(context.Background(), "https://example.com/acme/.."); err == nil {
		t.Error("a link that names no folder was accepted")
	}
}

// A cloned repository brings its own settings along with its code, so none of
// them may run: no hooks, no local file transports, and the address sits behind
// "--" so that one starting with a dash is not read as another option.
func TestACloneRunsNoneOfTheRepositorysOwnSettings(t *testing.T) {
	const url = "https://example.com/acme/site"
	args := cloneArgs(url, "/tmp/site")

	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-c protocol.file.allow=never",
		"-c core.hooksPath=/dev/null",
		"clone --depth 1 --",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("clone args lack %q: %v", want, args)
		}
	}
	sep := -1
	for i, arg := range args {
		if arg == "--" {
			sep = i
		}
	}
	if sep < 0 || len(args) != sep+3 || args[sep+1] != url || args[sep+2] != "/tmp/site" {
		t.Fatalf("the address and folder are not behind --: %v", args)
	}
}

// git has to accept the command line itself: the flags above are read by git,
// not by us, and a wrong one would only show up the first time someone added a
// project.
func TestCloneArgumentsAreAcceptedByGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cmd := exec.Command("git", cloneArgs("/definitely/not/a/repository/atrui-test", filepath.Join(t.TempDir(), "x"))...)
	out, _ := cmd.CombinedOutput()
	text := string(out)
	if strings.Contains(text, "unknown option") || strings.Contains(text, "unknown switch") {
		t.Fatalf("git did not understand the clone arguments: %s", text)
	}
	if !strings.Contains(text, "fatal:") {
		t.Errorf("git said %q, want a refusal about the repository itself", text)
	}
}
