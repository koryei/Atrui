package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// atruiHome is the folder Atrui keeps its own settings in: $ATRUI_HOME when it
// is set, else ~/.atrui. It is never inside a project, so removing it can
// never touch someone's code.
func atruiHome() (string, error) {
	if home := os.Getenv("ATRUI_HOME"); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find your home folder: %w", err)
	}
	return filepath.Join(home, ".atrui"), nil
}

// updateCachePath is where the answer of the last update check is remembered.
// An empty path means the home folder could not be found, and the caller skips
// the check rather than guessing a location.
func updateCachePath() string {
	home, err := atruiHome()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "update.json")
}

// checkPurgeable refuses to delete a folder that is plainly not Atrui's own.
// ATRUI_HOME can point anywhere, so a typo or a stray export must never turn
// "remove Atrui's settings" into "remove my home folder" or my project.
func checkPurgeable(dir string) error {
	if dir == "" {
		return errors.New("Atrui's settings folder is not set")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("find %s: %w", dir, err)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if abs == filepath.Dir(abs) { // "/" or a drive root
		return fmt.Errorf("%s is the top of the disk, not an Atrui folder", abs)
	}

	// The folder must not be, or contain, a place the person works in.
	protected := map[string]string{}
	if home, err := os.UserHomeDir(); err == nil {
		protected["your home folder"] = home
	}
	if cwd, err := os.Getwd(); err == nil {
		protected["the folder you are in"] = cwd
	}
	for what, path := range protected {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if abs == path || strings.HasPrefix(path, abs+string(filepath.Separator)) {
			return fmt.Errorf("%s is %s or holds it, so it will not be deleted", abs, what)
		}
	}
	if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
		return fmt.Errorf("%s is a git repository, so it will not be deleted", abs)
	}
	// Removing the folder takes everything inside it, so a repository that
	// ended up there (a clone that went wrong, or ATRUI_HOME pointed at a
	// project) would be deleted along with the settings.
	if repo, found := nestedGitRepo(abs, 3); found {
		return fmt.Errorf("%s holds a git repository (%s), so it will not be deleted", abs, repo)
	}
	return nil
}

// nestedGitRepo looks inside dir, a few folders deep, for a repository: a ".git"
// folder, or the ".git" file a worktree and a submodule have instead. Removal is
// recursive, so one that is in there is a project, not a setting.
func nestedGitRepo(dir string, depth int) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			return dir, true
		}
	}
	if depth <= 1 {
		return "", false
	}
	for _, entry := range entries {
		// A symlink is not followed: ReadDir reports it as a file, so a link
		// that points at a repository outside this folder is not its content.
		if !entry.IsDir() {
			continue
		}
		if repo, found := nestedGitRepo(filepath.Join(dir, entry.Name()), depth-1); found {
			return repo, true
		}
	}
	return "", false
}
