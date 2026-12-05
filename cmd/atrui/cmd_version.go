package main

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/koryei/atrui/internal/update"
)

// runVersion is `atrui version`: which Atrui is this? It never uses the
// network, so it answers instantly and works offline.
func runVersion(args []string, stdout, stderr io.Writer) error {
	fmt.Fprintln(stdout, describeVersion(update.Version, buildInfo()))
	fmt.Fprintf(stdout, "%s/%s, %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	fmt.Fprintln(stdout, "Is there something newer? Run: atrui update --check")
	return nil
}

// describeVersion is the first line of `atrui version`. A release build says
// its version number. A build made from source has no number, so it says which
// commit it was built from, which is what tells you whether it is up to date.
func describeVersion(version string, info *debug.BuildInfo) string {
	if version != "" && version != "dev" {
		return "Atrui " + version
	}
	commit, modified := buildCommit(info)
	switch {
	case commit == "":
		return "Atrui (built from source, commit unknown)"
	case modified:
		return "Atrui (built from source, commit " + commit + " plus local changes)"
	}
	return "Atrui (built from source, commit " + commit + ")"
}

// buildCommit is the commit this program was built from, shortened to twelve
// characters, and whether the working folder had uncommitted changes then.
// Two kinds of build record it differently: `go build` in a git checkout notes
// the revision, and `go install ...@latest` notes a version that ends with the
// commit ("v0.0.0-20261205044157-56449dd74362").
func buildCommit(info *debug.BuildInfo) (commit string, modified bool) {
	if info == nil {
		return "", false
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if commit == "" {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			if i := strings.LastIndex(v, "-"); i >= 0 {
				commit = v[i+1:]
			}
		}
	}
	if !looksLikeCommit(commit) {
		return "", false
	}
	return commit[:min(len(commit), 12)], modified
}

// looksLikeCommit says whether s is a plausible commit hash: 7 to 40 hex digits.
func looksLikeCommit(s string) bool {
	if len(s) < 7 || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
