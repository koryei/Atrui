package main

import (
	"bytes"
	"context"
	"errors"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/update"
)

const (
	commitA = "56449dd74362877a9bbed2b4559cc88e425f5f80"
	commitB = "c8b24d3f624d4c1f9a3e7b1d0e5f6a7b8c9d0e1f"
)

func infoWith(version string, settings ...debug.BuildSetting) *debug.BuildInfo {
	return &debug.BuildInfo{Main: debug.Module{Version: version}, Settings: settings}
}

func TestVersionNamesAReleaseOrTheCommitASourceBuildCameFrom(t *testing.T) {
	cases := []struct {
		name    string
		version string
		info    *debug.BuildInfo
		want    string
	}{
		{"a release", "v0.2.0", nil, "Atrui v0.2.0"},
		{"go install from a pseudo-version", "dev",
			infoWith("v0.0.0-20261205044157-56449dd74362"), "commit 56449dd74362)"},
		{"go build in a checkout", "dev",
			infoWith("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: commitA}), "commit 56449dd74362)"},
		{"a checkout with changes", "dev",
			infoWith("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: commitA}, debug.BuildSetting{Key: "vcs.modified", Value: "true"}),
			"plus local changes"},
		{"nothing recorded", "dev", infoWith("(devel)"), "commit unknown"},
		{"no build info at all", "dev", nil, "commit unknown"},
		{"a version that is not a commit", "dev", infoWith("v1.2.3-rc1"), "commit unknown"},
	}
	for _, c := range cases {
		if got := describeVersion(c.version, c.info); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q does not contain %q", c.name, got, c.want)
		}
	}
}

func TestVersionCommandAndFlagsAllAnswer(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}, {"-v"}} {
		var out, errOut bytes.Buffer
		if code := run(append(args, "--no-auto-update"), &out, &errOut); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, errOut.String())
		}
		if !strings.HasPrefix(out.String(), "Atrui") || !strings.Contains(out.String(), "atrui update --check") {
			t.Errorf("%v printed %q", args, out.String())
		}
	}
}

// headChecker is a checker with no release that can say where main is.
type headChecker struct {
	fakeChecker
	head string
}

func (h headChecker) Head(context.Context) (string, error) { return h.head, nil }

func withBuild(t *testing.T, commit string) {
	t.Helper()
	old := buildInfo
	buildInfo = func() *debug.BuildInfo {
		return infoWith("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: commit})
	}
	t.Cleanup(func() { buildInfo = old })
}

func checkUpdate(t *testing.T, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := runUpdate(args, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestASourceBuildOnTheNewestCommitSaysSo(t *testing.T) {
	withChecker(t, headChecker{fakeChecker{err: update.ErrNoRelease}, commitA})
	withBuild(t, commitA)
	if got := checkUpdate(t, "--check"); !strings.Contains(got, "newest code (commit 56449dd74362)") {
		t.Errorf("--check said %q", got)
	}
	// Without --check it must not rebuild a program that is already current.
	withProgram(t, t.TempDir()+"/atrui")
	if got := checkUpdate(t); !strings.Contains(got, "newest code") {
		t.Errorf("update said %q", got)
	}
}

func TestASourceBuildBehindMainSaysWhichCommitIsNewer(t *testing.T) {
	withChecker(t, headChecker{fakeChecker{err: update.ErrNoRelease}, commitB})
	withBuild(t, commitA)
	got := checkUpdate(t, "--check")
	for _, want := range []string{"Newer code is available", "c8b24d3f624d", "56449dd74362", "atrui update"} {
		if !strings.Contains(got, want) {
			t.Errorf("--check said %q, want %q in it", got, want)
		}
	}
}

func TestWithoutAHeadCheckerTheOldMessageStays(t *testing.T) {
	withChecker(t, fakeChecker{err: errors.Join(update.ErrNoRelease)})
	withBuild(t, commitA)
	if got := checkUpdate(t, "--check"); !strings.Contains(got, "No release has been published yet") {
		t.Errorf("--check said %q", got)
	}
}
