package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The @ picker offers the project's own files and nothing that would be a
// mistake to attach: no dependencies, no build output, no keys.
func TestProjectFilesSkipsDependenciesAndSecrets(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"main.go",
		"README.md",
		"internal/tui/impl_view.go",
		"node_modules/left-pad/index.js",
		".git/config",
		".env",
		".env.local",
		".DS_Store",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	files, err := projectFiles(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(files, ",")
	for _, want := range []string{"main.go", "README.md", "internal/tui/impl_view.go"} {
		if !strings.Contains(got, want) {
			t.Errorf("the picker is missing %q: %q", want, got)
		}
	}
	for _, unwanted := range []string{"node_modules", ".env", ".git/", ".DS_Store"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the picker offers %q: %q", unwanted, got)
		}
	}
}

// A folder that cannot be read is skipped, not fatal: a picker that offers
// most of the project is still useful.
func TestProjectFilesSurvivesAMissingFolder(t *testing.T) {
	files, err := projectFiles(context.Background(), filepath.Join(t.TempDir(), "gone"))
	if err != nil {
		t.Fatalf("a missing folder should not fail the list: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("files = %q, want none", files)
	}
}
