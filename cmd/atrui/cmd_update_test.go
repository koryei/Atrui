package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/update"
)

// fakeChecker answers with one release, so no test reaches GitHub.
type fakeChecker struct {
	release update.Release
	err     error
}

func (f fakeChecker) Latest(context.Context) (update.Release, error) { return f.release, f.err }

// withChecker replaces the release lookup for one test.
func withChecker(t *testing.T, c update.Checker) {
	t.Helper()
	old := newUpdateChecker
	newUpdateChecker = func() update.Checker { return c }
	t.Cleanup(func() { newUpdateChecker = old })
}

// withProgram replaces the running program's path for one test, so nothing
// ever touches the real binary.
func withProgram(t *testing.T, target string) {
	t.Helper()
	old := runningProgram
	runningProgram = func() (string, error) { return target, nil }
	t.Cleanup(func() { runningProgram = old })
}

func TestUpdateSaysWhenItIsAlreadyUpToDate(t *testing.T) {
	withChecker(t, fakeChecker{release: update.Release{Version: update.Version}})

	var out, errOut bytes.Buffer
	if err := runUpdate(nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "up to date") {
		t.Errorf("output = %q, want it to say Atrui is up to date", out.String())
	}
}

func TestUpdateCheckOnlyReportsAndChangesNothing(t *testing.T) {
	withChecker(t, fakeChecker{release: update.Release{Version: "v99.0.0"}})
	target := filepath.Join(t.TempDir(), "atrui")
	if err := os.WriteFile(target, []byte("the old atrui"), 0o755); err != nil {
		t.Fatal(err)
	}
	withProgram(t, target)

	var out, errOut bytes.Buffer
	if err := runUpdate([]string{"--check"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "v99.0.0") {
		t.Errorf("output = %q, want the newer version named", out.String())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "the old atrui" {
		t.Error("--check replaced the program; it must only report")
	}
}

func TestUninstallAsksBeforeRemovingAnything(t *testing.T) {
	target := filepath.Join(t.TempDir(), "atrui")
	if err := os.WriteFile(target, []byte("atrui"), 0o755); err != nil {
		t.Fatal(err)
	}
	withProgram(t, target)
	oldAsk := askYes
	askYes = func(io.Writer) (bool, error) { return false, nil }
	t.Cleanup(func() { askYes = oldAsk })

	var out, errOut bytes.Buffer
	if err := runUninstall(nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Nothing was removed") {
		t.Errorf("output = %q, want it to say nothing was removed", out.String())
	}
	if _, err := os.Stat(target); err != nil {
		t.Error("the program was removed after the question was answered no")
	}
}

func TestUninstallRemovesTheProgramAndKeepsSettingsByDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "projects.yaml"), []byte("projects: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "atrui")
	if err := os.WriteFile(target, []byte("atrui"), 0o755); err != nil {
		t.Fatal(err)
	}
	withProgram(t, target)
	oldAsk := askYes
	askYes = func(io.Writer) (bool, error) { return true, nil }
	t.Cleanup(func() { askYes = oldAsk })

	var out, errOut bytes.Buffer
	if err := runUninstall(nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Error("the program is still there")
	}
	if _, err := os.Stat(filepath.Join(home, "projects.yaml")); err != nil {
		t.Error("settings were removed without --purge")
	}
}

func TestUninstallPurgeRemovesSettingsToo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "projects.yaml"), []byte("projects: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "atrui")
	if err := os.WriteFile(target, []byte("atrui"), 0o755); err != nil {
		t.Fatal(err)
	}
	withProgram(t, target)

	var out, errOut bytes.Buffer
	if err := runUninstall([]string{"--purge", "--yes"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Error("the program is still there")
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Error("--purge left the settings folder behind")
	}
}

// ATRUI_HOME can point anywhere, so --purge must refuse folders that are not
// Atrui's own, and must refuse before it removes the program.
func TestPurgeRefusesFoldersThatAreNotAtruis(t *testing.T) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder")
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()

	for name, dir := range map[string]string{
		"the top of the disk":   string(filepath.Separator),
		"the home folder":       userHome,
		"the folder you are in": cwd,
		"a folder above it":     filepath.Dir(cwd),
		"a git repository":      repo,
	} {
		t.Run(name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "atrui")
			if err := os.WriteFile(target, []byte("atrui"), 0o755); err != nil {
				t.Fatal(err)
			}
			withProgram(t, target)
			t.Setenv("ATRUI_HOME", dir)
			var out, errOut bytes.Buffer
			if err := runUninstall([]string{"--purge", "--yes"}, &out, &errOut); err == nil {
				t.Fatalf("--purge accepted %s", dir)
			}
			if _, err := os.Stat(target); err != nil {
				t.Error("the program was removed even though the purge was refused")
			}
		})
	}
	if err := checkPurgeable(""); err == nil {
		t.Error("an empty folder name was accepted")
	}
	if err := checkPurgeable(filepath.Join(t.TempDir(), ".atrui")); err != nil {
		t.Errorf("an ordinary settings folder was refused: %v", err)
	}
}
