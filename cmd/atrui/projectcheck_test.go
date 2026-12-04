package main

import (
	"os"
	"path/filepath"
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
		{"rust", map[string]string{"Cargo.toml": "[package]"}, "cargo test --quiet"},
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
