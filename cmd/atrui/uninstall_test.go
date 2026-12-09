package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Removing Atrui's settings folder takes everything inside it, so a repository
// that ended up there is a project, not a setting, and stops the removal. Both
// kinds of repository are checked: a plain ".git" folder, and the ".git" file a
// worktree or a submodule has instead.
func TestAFolderHoldingARepositoryIsNeverPurged(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "cloned")
	must(t, os.MkdirAll(filepath.Join(plain, ".git"), 0o755))
	worktree := filepath.Join(t.TempDir(), "checked-out")
	must(t, os.MkdirAll(worktree, 0o755))
	must(t, os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: ../elsewhere\n"), 0o644))
	// Two folders down, which is still inside what a purge removes.
	deep := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(deep, "projects", "site", ".git"), 0o755))

	for name, dir := range map[string]string{"a clone": plain, "a worktree": worktree, "a clone two deep": deep} {
		err := checkPurgeable(dir)
		if err == nil {
			t.Errorf("%s in the settings folder would have been deleted", name)
			continue
		}
		if !strings.Contains(err.Error(), "git repository") {
			t.Errorf("%s: the refusal does not explain itself: %v", name, err)
		}
	}
}

// A settings folder that is only settings is still removable, or nobody could
// ever uninstall.
func TestAnOrdinarySettingsFolderIsPurgeable(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "update.json"), []byte("{}"), 0o600))
	must(t, os.MkdirAll(filepath.Join(dir, "logs"), 0o700))
	if err := checkPurgeable(dir); err != nil {
		t.Fatalf("plain settings were refused: %v", err)
	}
}

// The folder is checked once before the question and again after the answer.
// The question can sit on screen for as long as the person takes, and something
// could be cloned or unpacked into that folder in the meantime; the second check
// is what keeps it from being removed with Atrui's own files.
func TestAPurgeIsCheckedAgainAfterTheAnswer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	program := filepath.Join(t.TempDir(), "atrui")
	must(t, os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755))

	oldProgram, oldAsk := runningProgram, askYes
	runningProgram = func() (string, error) { return program, nil }
	arrived := filepath.Join(home, "projects", "site")
	askYes = func(io.Writer) (bool, error) {
		// While the question is on screen, a project lands in the folder that
		// is about to be deleted.
		if err := os.MkdirAll(filepath.Join(arrived, ".git"), 0o755); err != nil {
			return false, err
		}
		return true, nil
	}
	t.Cleanup(func() { runningProgram, askYes = oldProgram, oldAsk })

	var out bytes.Buffer
	err := runUninstall([]string{"--purge"}, &out, &out)
	if err == nil {
		t.Fatal("the folder was purged even though a repository had appeared in it")
	}
	if !strings.Contains(err.Error(), "git repository") {
		t.Errorf("the refusal does not explain itself: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(arrived, ".git")); statErr != nil {
		t.Errorf("the repository was removed anyway: %v", statErr)
	}
	if _, statErr := os.Stat(program); statErr != nil {
		t.Errorf("the program was removed before the folder could be checked: %v", statErr)
	}
}
