package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/koryei/atrui/internal/sandbox"
)

// envNamePattern is what a valid environment variable name looks like.
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// loadDotEnv reads KEY=VALUE lines from <dir>/.env into the process
// environment, so API keys can live in one local file that git ignores.
//
// It is deliberately small: blank lines and lines starting with # are skipped,
// "export " is allowed, one pair of surrounding quotes is removed, and nothing
// else is interpreted. A variable that is already set in the real environment
// wins over the file, so a key exported in the shell is never silently replaced.
//
// It returns the names it set and, as a warning, whether other users on this
// machine can read the file (a file full of API keys should be private).
func loadDotEnv(dir string) (loaded []string, warning string, err error) {
	path := filepath.Join(dir, ".env")
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("read .env: %w", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for number := 1; scanner.Scan(); number++ {
		name, value, ok, err := parseEnvLine(scanner.Text())
		if err != nil {
			return loaded, "", fmt.Errorf(".env line %d: %w", number, err)
		}
		if !ok {
			continue
		}
		if _, alreadySet := os.LookupEnv(name); alreadySet {
			continue
		}
		if err := os.Setenv(name, value); err != nil {
			return loaded, "", fmt.Errorf(".env line %d: %w", number, err)
		}
		sandbox.MarkSensitiveEnv(name)
		loaded = append(loaded, name)
	}
	if err := scanner.Err(); err != nil {
		return loaded, "", fmt.Errorf("read .env: %w", err)
	}

	if info, err := file.Stat(); err == nil && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		warning = fmt.Sprintf("%s can be read by other users; run: chmod 600 %s", path, path)
	}
	return loaded, warning, nil
}

// parseEnvLine understands one line. ok is false for lines to skip.
func parseEnvLine(line string) (name, value string, ok bool, err error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false, nil
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "export "))

	name, value, found := strings.Cut(line, "=")
	name = strings.TrimSpace(name)
	if !found || !envNamePattern.MatchString(name) {
		return "", "", false, fmt.Errorf("expected NAME=value, got %q", truncateForError(line))
	}
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return name, value, true, nil
}

// truncateForError keeps a bad line short, and hides everything after the "="
// so a mistyped line can never print a key into a log.
func truncateForError(line string) string {
	if before, _, found := strings.Cut(line, "="); found {
		return before + "=..."
	}
	if len(line) > 20 {
		return line[:20] + "..."
	}
	return line
}

// scrubbedEnv returns the process environment stripped of API keys, relay
// secrets, webhook URLs, and variables loaded from .env, followed by extra.
func scrubbedEnv(extra ...string) []string {
	return sandbox.ScrubbedEnv(extra...)
}
