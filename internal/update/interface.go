// Package update keeps Atrui up to date.
//
// It asks GitHub for the newest published release, downloads the build made
// for this computer, and swaps it in for the running program in one step. The
// new program is written beside the old one and renamed into place, so an
// interrupted update can never leave a half-written program behind: the file
// on disk is either the old Atrui or the new one, never a mix.
//
// When nothing has been published yet, or a release carries no build for this
// computer, Atrui builds the newest code from the main branch with the Go
// toolchain instead. That is slower, but it means `atrui update` works from the
// first day of the project.
//
// The package also remembers the answer of the last check in a small file, so
// the screen can show a quiet "update available" note without waiting for the
// network every time it redraws.
//
// This file is the package's whole public surface. Everything else lives in
// private impl_*.go files. Start with NewChecker.
package update

import (
	"context"
	"errors"
	"time"
)

// Repo is the GitHub repository Atrui is published from, as "owner/name".
const Repo = "koryei/atrui"

// Version is the version this program was built as. A release build sets it
// with:
//
//	go build -ldflags "-X github.com/koryei/atrui/internal/update.Version=v0.2.0"
//
// A build made any other way says "dev", which is older than every real
// version, so a development build is always offered the newest release.
var Version = "dev"

// Release is one published version of Atrui.
type Release struct {
	// Version is the release's tag, for example "v0.2.0".
	Version string
	// URL is where the build for this computer can be downloaded. It is empty
	// when the release has no build for it, which is not an error: Atrui then
	// builds the newest code itself.
	URL string
	// Notes is the release's own description, when it has one.
	Notes string
}

// Result says what an update actually did.
type Result struct {
	// Version is the version now installed, or "latest" when Atrui built the
	// newest code from the main branch instead of downloading a release.
	Version string
	// Built is true when the program was built from source rather than
	// downloaded, which is worth saying plainly because it takes longer.
	Built bool
}

// Checker finds the newest release.
type Checker interface {
	// Latest returns the newest release, with URL already pointing at the
	// build for this computer. It returns ErrNoRelease when nothing has been
	// published yet; that is not a failure, it only means there is no release
	// to download.
	Latest(ctx context.Context) (Release, error)
}

// NewChecker returns the checker that asks GitHub about repo ("owner/name").
func NewChecker(repo string) Checker { return newGitHubChecker(repo) }

// Newer reports whether version a is newer than version b. Both may be "dev",
// which is older than every real version. A version is compared number by
// number, so v0.10.0 is newer than v0.9.0 (a plain text comparison would get
// that backwards).
func Newer(a, b string) bool { return newer(a, b) }

// Install puts the newest Atrui at target, the path of the running program.
//
// When the release carries a build for this computer it is downloaded;
// otherwise the newest code is built from the main branch with the Go
// toolchain. Either way the new program is written beside the old one and
// renamed into place, so target is never half-written.
func Install(ctx context.Context, r Release, target string) (Result, error) {
	return install(ctx, r, target)
}

// Cache is the remembered answer of the last check.
type Cache struct {
	// CheckedAt is when the check ran, so a caller can decide it is still
	// fresh enough to trust.
	CheckedAt time.Time `json:"checked_at"`
	// Latest is the newest version GitHub knew about at that moment.
	Latest string `json:"latest"`
}

// ReadCache reads the remembered answer. A missing file is not an error: it
// returns a zero Cache, which simply means "never checked".
func ReadCache(path string) (Cache, error) { return readCache(path) }

// WriteCache remembers an answer for next time.
func WriteCache(path string, c Cache) error { return writeCache(path, c) }

// Errors returned by the checker and the installer.
var (
	// ErrNoRelease means nothing has been published on GitHub yet.
	ErrNoRelease = errors.New("no release has been published yet")
	// ErrNoBuild means the release has no build for this computer and there
	// is no Go toolchain to build one with.
	ErrNoBuild = errors.New("no build for this computer")
)
