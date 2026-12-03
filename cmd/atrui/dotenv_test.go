package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDotEnvLoadsPairsAndNeverOverridesTheRealEnvironment(t *testing.T) {
	dir := t.TempDir()
	content := "# keys\n\nVIBE_API_KEY=abc123\nexport AGENTRUN_BASE_URL=\"https://api.example.test/v1\"\nQUOTED='single'\nALREADY_SET=from-file\nEMPTY=\n"
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600))
	t.Setenv("ALREADY_SET", "from-shell")
	for _, name := range []string{"VIBE_API_KEY", "AGENTRUN_BASE_URL", "QUOTED", "EMPTY"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}

	loaded, warning, err := loadDotEnv(dir)
	if err != nil || warning != "" {
		t.Fatalf("err %v, warning %q", err, warning)
	}
	want := map[string]string{"VIBE_API_KEY": "abc123", "AGENTRUN_BASE_URL": "https://api.example.test/v1", "QUOTED": "single", "ALREADY_SET": "from-shell", "EMPTY": ""}
	for name, value := range want {
		if got := os.Getenv(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	if strings.Contains(strings.Join(loaded, ","), "ALREADY_SET") {
		t.Errorf("loaded = %v; a variable that was already set must be left alone", loaded)
	}
}

func TestDotEnvMissingFileIsFineAndBadLinesNeverPrintTheValue(t *testing.T) {
	if _, _, err := loadDotEnv(t.TempDir()); err != nil {
		t.Errorf("a missing .env is normal: %v", err)
	}

	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("OK_ONE=1\nnot a pair sk-live-SECRET\n"), 0o600))
	_, _, err := loadDotEnv(dir)
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("err = %v, want a line-2 error", err)
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("the error repeats the secret: %v", err)
	}

	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("BAD NAME=1\n"), 0o600))
	if _, _, err := loadDotEnv(dir); err == nil {
		t.Error("a name with a space should be rejected")
	}
}

func TestDotEnvWarnsWhenOtherUsersCanReadIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes work differently on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	must(t, os.WriteFile(path, []byte("A_KEY_FOR_TEST=1\n"), 0o644))
	t.Cleanup(func() { os.Unsetenv("A_KEY_FOR_TEST") })

	_, warning, err := loadDotEnv(dir)
	if err != nil || !strings.Contains(warning, "chmod 600") {
		t.Errorf("warning = %q, err = %v", warning, err)
	}
}
