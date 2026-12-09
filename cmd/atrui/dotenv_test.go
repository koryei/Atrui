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

func TestScrubbedEnvRemovesSecretsAndDotEnvKeys(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("CUSTOM_SECRET_FOR_TEST=secret-val\n"), 0o600))
	t.Cleanup(func() { os.Unsetenv("CUSTOM_SECRET_FOR_TEST") })
	_, _, err := loadDotEnv(dir)
	if err != nil {
		t.Fatal(err)
	}

	secrets := map[string]string{
		"AGENTRUN_KEY_1":        "ar-secret",
		"MISTRAL_API_KEY":       "mis-secret",
		"OPENAI_API_KEY":        "sk-secret",
		"ANTHROPIC_API_KEY":     "ant-secret",
		"RELAY_KEY":             "rel-secret",
		"ATRUI_RELAY_KEY":       "arel-secret",
		"DISCORD_WEBHOOK_URL":   "https://discord.com/api/webhooks/1/2",
		"TELEGRAM_BOT_TOKEN":    "123:abc",
		"ATRUI_LOG_WEBHOOK_URL": "https://discord.com/api/webhooks/3/4",
	}
	for k, v := range secrets {
		t.Setenv(k, v)
	}
	t.Setenv("ATRUI_KEEP_TEST", "visible")

	env := scrubbedEnv("CGO_ENABLED=0", "ATRUI_TICKET=T-1")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for k := range secrets {
		if strings.Contains(joined, "\n"+k+"=") {
			t.Errorf("scrubbedEnv leaked %s", k)
		}
	}
	if strings.Contains(joined, "\nCUSTOM_SECRET_FOR_TEST=") {
		t.Errorf("scrubbedEnv leaked .env-loaded key")
	}
	for _, want := range []string{"\nATRUI_KEEP_TEST=visible\n", "\nCGO_ENABLED=0\n", "\nATRUI_TICKET=T-1\n"} {
		if !strings.Contains(joined, want) {
			t.Errorf("scrubbedEnv missing %q", strings.TrimSpace(want))
		}
	}

	if runtime.GOOS != "windows" {
		out, err := runShellIn(t.Context(), t.TempDir(), "env")
		if err != nil {
			t.Fatalf("runShellIn env: %v", err)
		}
		for k := range secrets {
			if strings.Contains(out, k+"=") {
				t.Errorf("subprocess env leaked %s", k)
			}
		}
		if strings.Contains(out, "CUSTOM_SECRET_FOR_TEST=") {
			t.Errorf("subprocess env leaked .env key")
		}
	}
}
