package site

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Go treats a module path as case-sensitive: `go install` fails when it is
// written with a different case than the `module` line in go.mod, even though
// GitHub itself does not mind. So every install command a person may copy, on
// the site or in the docs, must spell the path exactly as go.mod does.

func modulePath(t *testing.T) string {
	t.Helper()
	for _, line := range strings.Split(read(t, "../go.mod"), "\n") {
		if path, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(path)
		}
	}
	t.Fatal("go.mod has no module line")
	return ""
}

var goInstall = regexp.MustCompile(`(?i)\bgo (?:install|get)\s+(?:-\S+\s+)?(github\.com/koryei/atrui)(/\S*)?`)

func TestEveryInstallCommandSpellsTheModulePathExactly(t *testing.T) {
	want := modulePath(t)
	files := []string{"../README.md", "../docs/ADVANCED.md", "../docs/brand/og-image.html", "index.html", "install.sh", "404.html", "app.js"}
	found := 0
	for _, file := range files {
		for _, m := range goInstall.FindAllStringSubmatch(read(t, file), -1) {
			found++
			if m[1] != want {
				t.Errorf("%s writes %q, but go.mod says %q", file, m[1], want)
			}
		}
	}
	if found == 0 {
		t.Fatal("no install command was found to check: the test is looking in the wrong places")
	}
}

// install.sh builds its own `go install` line from REPO, so REPO is checked too.
func TestTheInstallerBuildsTheModulePathExactly(t *testing.T) {
	want := strings.TrimPrefix(modulePath(t), "github.com/")
	m := regexp.MustCompile(`(?m)^REPO="([^"]+)"`).FindStringSubmatch(read(t, "install.sh"))
	if m == nil || m[1] != want {
		t.Fatalf("install.sh REPO = %v, want %q", m, want)
	}
}

// Every Go file imports packages by the module path, so a different case there
// would not compile; this catches a half-finished rename in a folder the
// compiler is not run over (generated or example code).
func TestNoFileUsesAnotherCaseOfTheModulePath(t *testing.T) {
	want := modulePath(t)
	bad := regexp.MustCompile(`(?i)github\.com/koryei/atrui(/cmd|/internal)`)
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); n == ".git" || n == "node_modules" || n == "worktrees" {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(path); ext != ".go" && ext != ".md" && ext != ".sh" && ext != ".html" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, m := range bad.FindAllString(string(data), -1) {
			if !strings.HasPrefix(m, want) {
				t.Errorf("%s uses %q, not the module path %q", path, m, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
