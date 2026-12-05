package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheProjectCheckComesFromWhatTheProjectIsMadeOf(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"go", map[string]string{"go.mod": "module x"}, "go vet ./... && go test ./..."},
		{"npm", map[string]string{"package.json": `{"scripts":{"test":"vitest run"}}`}, "npm test --silent"},
		{"npm placeholder", map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`}, ""},
		{"rust", map[string]string{"Cargo.toml": "[package]"}, "cargo test --workspace --message-format=short"},
		{"nothing known", map[string]string{"README.md": "hi"}, ""},
	}
	for _, c := range cases {
		dir := t.TempDir()
		for name, body := range c.files {
			os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
		}
		if got := projectCheck(dir); got != c.want {
			t.Errorf("%s: projectCheck = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAJavaScriptProjectIsTestedWithItsOwnPackageManager(t *testing.T) {
	cases := []struct {
		name, lockfile, check, setup string
	}{
		{"pnpm", "pnpm-lock.yaml", "pnpm test", "pnpm install --frozen-lockfile --prefer-offline"},
		{"yarn", "yarn.lock", "yarn test", "yarn install --frozen-lockfile"},
		{"npm with a lockfile", "package-lock.json", "npm test --silent", "npm ci --prefer-offline --no-audit --no-fund"},
		{"npm without one", "", "npm test --silent", "npm install --no-audit --no-fund"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644)
		if c.lockfile != "" {
			os.WriteFile(filepath.Join(dir, c.lockfile), nil, 0o644)
		}
		if got := projectCheck(dir); got != c.check {
			t.Errorf("%s: check = %q, want %q", c.name, got, c.check)
		}
		if got := projectSetup(dir); got != c.setup {
			t.Errorf("%s: setup = %q, want %q", c.name, got, c.setup)
		}
	}
}

func TestProjectsThatNeedNoInstallStepGetNone(t *testing.T) {
	for name, file := range map[string]string{"go": "go.mod", "rust": "Cargo.toml", "nothing": "README.md"} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, file), []byte("x"), 0o644)
		if got := projectSetup(dir); got != "" {
			t.Errorf("%s: setup = %q, want none", name, got)
		}
	}
}

// pretendInstalled makes only the named programs "installed" for one test.
func pretendInstalled(t *testing.T, programs ...string) {
	t.Helper()
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(name string) (string, error) {
		for _, p := range programs {
			if p == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", os.ErrNotExist
	}
}

func TestAGoalIsRefusedWhenThisComputerCannotRunTheTests(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), nil, 0o644)
	pretendInstalled(t) // nothing installed

	err := checkProjectTools(dir)
	if err == nil {
		t.Fatal("want a refusal when node and pnpm are missing")
	}
	for _, want := range []string{"node and pnpm are not installed", "brew install node pnpm", "send the goal again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q should contain %q", err, want)
		}
	}
}

func TestAGoalIsAcceptedWhenTheTestProgramsAreInstalled(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644)
	pretendInstalled(t, "node", "npm")

	if err := checkProjectTools(dir); err != nil {
		t.Errorf("refused although node and npm are installed: %v", err)
	}
}

func TestOnlyTheMissingProgramIsNamed(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), nil, 0o644)
	pretendInstalled(t, "node")

	err := checkProjectTools(dir)
	if err == nil || !strings.Contains(err.Error(), "pnpm is not installed") || strings.Contains(err.Error(), "node and") {
		t.Errorf("err = %v, want it to name only pnpm", err)
	}
}

func TestAProjectWithNoKnownTestsIsNeverRefused(t *testing.T) {
	pretendInstalled(t)
	if err := checkProjectTools(t.TempDir()); err != nil {
		t.Errorf("a project without tests was refused: %v", err)
	}
}
