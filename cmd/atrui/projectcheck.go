package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// projectCheck is the command that proves a task works, found from what the
// project is made of. Every task planned from a goal must pass it before its
// work is merged, which is what "Tests passed" in the feed means. It returns
// "" when the project has no tests Atrui knows how to run; tasks then merge
// without a check, and the feed does not claim they were tested.
func projectCheck(dir string) string {
	switch {
	case exists(filepath.Join(dir, "go.mod")):
		return "go vet ./... && go test ./..."
	case hasNpmTest(filepath.Join(dir, "package.json")):
		return "npm test --silent"
	case exists(filepath.Join(dir, "Cargo.toml")):
		return "cargo test --quiet"
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// hasNpmTest is true when package.json defines a real test script (not the
// placeholder that `npm init` writes, which always fails).
func hasNpmTest(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return false
	}
	script := strings.TrimSpace(pkg.Scripts["test"])
	return script != "" && !strings.Contains(script, "no test specified")
}
