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
	// Asset is the file name of that build, for example "atrui_linux_amd64".
	// It is how the build is found in the checksums file.
	Asset string
	// ChecksumsURL is where the release's SHA256SUMS file can be downloaded.
	// A build is only installed when its checksum is listed there and matches,
	// so a release without this file is refused, not trusted.
	ChecksumsURL string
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

// HeadChecker is a Checker that can also say which commit the main branch is
// at. It is how a build made from source (which has no release number) learns
// whether it is behind. The GitHub checker implements it; callers ask with a
// type assertion, so a simple stand-in Checker does not have to.
type HeadChecker interface {
	// Head returns the full commit hash at the tip of the main branch.
	Head(ctx context.Context) (string, error)
}

// SameCommit reports whether two commit hashes name the same commit. Either
// may be abbreviated (a build records twelve characters, GitHub sends forty),
// but both must be at least seven long, so an empty or tiny string never
// counts as a match.
func SameCommit(a, b string) bool { return sameCommit(a, b) }

// Cache is the remembered answer of the last check.
type Cache struct {
	// CheckedAt is when the check ran, so a caller can decide it is still
	// fresh enough to trust.
	CheckedAt time.Time `json:"checked_at"`
	// Latest is the newest version GitHub knew about at that moment.
	Latest string `json:"latest"`
}

// Errors returned by the checker and the installer.
var (
	// ErrNoRelease means nothing has been published on GitHub yet.
	ErrNoRelease = errors.New("no release has been published yet")
	// ErrNoBuild means the release has no build for this computer and there
	// is no Go toolchain to build one with.
	ErrNoBuild = errors.New("no build for this computer")
	// ErrNoChecksum means a release has a build for this computer but no
	// SHA256SUMS file to check it against, so it is not installed.
	ErrNoChecksum = errors.New("the release has no SHA256SUMS file to check the download against")
	// ErrChecksumMismatch means the downloaded build is not the file the
	// release's SHA256SUMS describes, so it was thrown away.
	ErrChecksumMismatch = errors.New("the download does not match the release's checksum")
	// ErrUntrustedDownload means a download address, or the address it
	// redirected to, was not an https address on a GitHub host, so nothing was
	// fetched. Only GitHub ever serves a release, so anything else is either a
	// mistake in the release or an attempt to hand this computer a program
	// that is not Atrui.
	ErrUntrustedDownload = errors.New("the download address is not a GitHub address over https")
	// ErrDownloadTooLarge means the download claimed more bytes than any
	// Atrui build has, so it was refused rather than written to disk.
	ErrDownloadTooLarge = errors.New("the download is larger than any Atrui build")
)
