package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Adding a project from the screen accepts either a folder that is already on
// this computer or a link to a repository, which is cloned first. The clone
// goes into one place so a person does not have to think about where, and the
// answer says exactly where it landed.

// cloneRoot is the folder a cloned project goes into: ~/Atrui/<name>.
const cloneRoot = "Atrui"

// looksLikeRepoURL is true for the forms a git remote takes: an https or ssh
// address, a git@host:owner/name shorthand, or a bare owner/name on GitHub.
func looksLikeRepoURL(s string) bool {
	switch {
	case strings.HasPrefix(s, "https://"), strings.HasPrefix(s, "http://"),
		strings.HasPrefix(s, "ssh://"), strings.HasPrefix(s, "git://"),
		strings.HasPrefix(s, "git@"):
		return true
	}
	// "owner/name" with no slash beyond the one, and no dot in the first part,
	// is how people paste a GitHub repository.
	parts := strings.Split(s, "/")
	return len(parts) == 2 && parts[0] != "" && parts[1] != "" &&
		!strings.Contains(parts[0], ".") && !strings.HasPrefix(s, ".")
}

// repoName is the folder name a repository should get: the last part of its
// address, without the ".git" suffix. It returns "" for a name that is not a
// folder name at all, such as "." or "..", which would otherwise clone a project
// over the folder that holds it.
func repoName(url string) string {
	trimmed := strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")
	if i := strings.LastIndexAny(trimmed, "/:"); i >= 0 {
		trimmed = trimmed[i+1:]
	}
	switch trimmed {
	case "", ".", "..", "~":
		return ""
	}
	// A name that still holds a separator would put the clone outside the
	// folder meant for it. Windows also refuses a few characters outright, and
	// a space or a dot at the end of a name is a mistake everywhere.
	if strings.ContainsAny(trimmed, "/\\\x00") || strings.HasPrefix(trimmed, ".") ||
		strings.TrimSuffix(trimmed, ".") != trimmed || strings.HasPrefix(trimmed, " ") {
		return ""
	}
	return trimmed
}

// cloneURL is the address git is given. A bare "owner/name" is expanded to
// GitHub, because that is what a person pasting one means.
func cloneURL(s string) string {
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "ssh://") || strings.HasPrefix(s, "git://") || strings.HasPrefix(s, "git@") {
		return s
	}
	return "https://github.com/" + s
}

// resolveProjectPath turns what a person typed into a folder that exists,
// cloning a repository when they gave a link. It returns the folder and, when
// it cloned, a sentence saying where the clone went.
func resolveProjectPath(ctx context.Context, typed string) (dir, note string, err error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", "", errors.New("give the project's folder, or a link to its repository")
	}
	// A folder that is already here wins, even if its name looks like a link:
	// "acme/site" may well be a folder two levels down.
	if expanded, err := expandHome(typed); err == nil {
		if info, statErr := os.Stat(expanded); statErr == nil && info.IsDir() {
			abs, absErr := filepath.Abs(expanded)
			if absErr != nil {
				return "", "", absErr
			}
			return abs, "", nil
		}
	}
	if !looksLikeRepoURL(typed) {
		return "", "", fmt.Errorf("there is no folder at %s, and it does not look like a repository link either", typed)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("cannot tell where your home folder is: %w", err)
	}
	name := repoName(typed)
	if name == "" {
		return "", "", fmt.Errorf("cannot tell the repository's name from %s", typed)
	}
	dir = filepath.Join(home, cloneRoot, name)
	if _, statErr := os.Stat(dir); statErr == nil {
		return "", "", fmt.Errorf("%s is already there; add it by its folder instead", dir)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", "", fmt.Errorf("cannot make %s: %w", filepath.Dir(dir), err)
	}

	cmd := exec.CommandContext(ctx, "git", cloneArgs(typed, dir)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("could not clone %s: %s", typed, lastOutputLine(string(out)))
	}
	return dir, "Cloned into " + dir + ".", nil
}

// cloneArgs is the git command line for making a project's copy. A repository
// brings its own settings along with its code, so the clone is made to trust
// none of them: no hooks run (core.hooksPath), and no local file paths, file://
// submodules or other transport helpers are used (protocol.file.allow=never).
// The "--" keeps an address that happens to start with a dash from being read as
// one more option.
func cloneArgs(typed, dir string) []string {
	return []string{
		"-c", "protocol.file.allow=never",
		"-c", "core.hooksPath=/dev/null",
		"clone", "--depth", "1", "--", cloneURL(typed), dir,
	}
}

// expandHome turns a leading "~" into the home folder, so "~/code/remy" works
// the way it does in a shell.
func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if p == "~" {
		return home, nil
	}
	return filepath.Join(home, p[2:]), nil
}
