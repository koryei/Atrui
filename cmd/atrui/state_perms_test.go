package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A project's .atrui folder holds the run log, the relay key and other notes
// about what Atrui is doing. On a shared machine only its owner may read it,
// so the folder is 0700 and the files in it are 0600.
func TestTheRunLogFolderStaysOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	// An .atrui folder left world-readable by an older Atrui must be tightened,
	// not just created correctly: upgrading has to fix the machines that
	// already exist.
	stateDir := filepath.Join(dir, stateDirName)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}

	file, path, err := openRunLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })

	assertStateMode(t, stateDir, 0o700)
	assertStateMode(t, path, 0o600)
}

// The relay settings carry the key that lets this computer be reached from
// outside, so the folder they sit in is owner-only too.
func TestTheRelaySettingsFolderStaysOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	if err := saveRelayConfig(dir, relayConfig{URL: "https://relay.example", Secret: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	assertStateMode(t, filepath.Join(dir, stateDirName), 0o700)
	assertStateMode(t, relayConfigPath(dir), 0o600)
}

func assertStateMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %o, want %o", filepath.Base(path), got, want)
	}
}
