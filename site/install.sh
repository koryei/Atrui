#!/bin/sh
# Atrui — one-line installer.
#
#   curl -fsSL https://atrui.tech/install.sh | sh
#
# It puts one program, `atrui`, on your computer and nothing else. It writes
# only that one file, and only into /usr/local/bin or ~/.local/bin. Remove it
# again at any time with `atrui uninstall`.
#
# This script is plain POSIX shell so it runs the same on macOS and Linux, with
# no bash, no Python and no package manager involved.

set -eu

REPO="koryei/atrui"
NAME="atrui"

say() { printf '%s\n' "$*"; }
fail() {
	printf '\natrui: %s\n' "$*" >&2
	exit 1
}

# ---- 1. Which computer is this? -------------------------------------------

os=$(uname -s 2>/dev/null || true)
case "$os" in
Linux) os=linux ;;
Darwin) os=darwin ;;
*)
	fail "this installer works on Linux and macOS; ${os:-this system} is not supported yet.
Build it yourself with: go install github.com/$REPO/cmd/$NAME@main"
	;;
esac

cpu=$(uname -m 2>/dev/null || true)
case "$cpu" in
x86_64 | amd64) cpu=amd64 ;;
arm64 | aarch64) cpu=arm64 ;;
*)
	fail "this installer works on 64-bit Intel and ARM computers; ${cpu:-this processor} is not supported yet."
	;;
esac

# ---- 2. Where should it go? ------------------------------------------------

# /usr/local/bin is the usual place and is already on everyone's PATH. When it
# is not writable (a shared machine, or a Mac that has no such folder) the
# program goes in ~/.local/bin instead, which needs no special permission.
if [ -n "${ATRUI_INSTALL_DIR:-}" ]; then
	# An explicit choice wins, for people who keep their programs elsewhere.
	dir="$ATRUI_INSTALL_DIR"
elif [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
	dir=/usr/local/bin
elif [ -n "${HOME:-}" ]; then
	dir="$HOME/.local/bin"
else
	fail "cannot find a folder to install into: set HOME and run this again."
fi
target="$dir/$NAME"

# ---- 3. Fetch the newest build --------------------------------------------

if command -v curl >/dev/null 2>&1; then
	# Only https is allowed, and only a modern version of it: --proto and
	# --proto-redir keep the first request and every redirect it leads to on
	# https, so a download can never be quietly moved to a plain-http address
	# where someone else could answer it. --max-filesize stops an address that
	# is not a release from filling the disk.
	fetch() {
		curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 \
			--max-filesize 134217728 "$1" -o "$2"
	}
elif command -v wget >/dev/null 2>&1; then
	fetch() {
		wget --https-only --max-redirect=5 -qO "$2" "$1"
	}
else
	fail "this installer needs curl or wget to download Atrui."
fi

tmp=$(mktemp "${TMPDIR:-/tmp}/atrui-install.XXXXXX") || fail "could not make a temporary file."
sums=$(mktemp "${TMPDIR:-/tmp}/atrui-sums.XXXXXX") || fail "could not make a temporary file."
# build is empty unless the code has to be compiled below. It is named here so
# the cleanup trap can remove that folder too: an install that fails halfway
# leaves nothing behind, wherever it stopped.
build=""
trap 'rm -f "$tmp" "$sums"; [ -z "$build" ] || rm -rf "$build"' EXIT INT TERM

asset="${NAME}_${os}_${cpu}"
base="https://github.com/$REPO/releases/latest/download"
say "Downloading Atrui for ${os}/${cpu}…"

# sha256_of prints the SHA-256 of a file, using whichever tool this computer
# has. Every Linux and macOS has at least one of the three.
sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$1" | sed 's/^.*= //'
	else
		return 1
	fi
}

if fetch "$base/$asset" "$tmp" 2>/dev/null && [ -s "$tmp" ]; then
	# A published build is only installed when it matches the checksum the
	# release lists for it, so a swapped or damaged download never runs.
	fetch "$base/SHA256SUMS" "$sums" 2>/dev/null && [ -s "$sums" ] ||
		fail "the release has no SHA256SUMS file, so the download cannot be checked; nothing was installed."
	want=$(awk -v n="$asset" '{ f = $2; sub(/^\*/, "", f); if (f == n) { print tolower($1); exit } }' "$sums")
	[ -n "$want" ] || fail "the release does not list a checksum for $asset; nothing was installed."
	got=$(sha256_of "$tmp") || fail "this computer has no sha256sum, shasum or openssl to check the download with; nothing was installed."
	[ "$got" = "$want" ] || fail "the download does not match its checksum; nothing was installed."
else
	# No release has been published yet, or it has no build for this computer.
	# Building the newest code needs Go, which is a fair thing to ask of
	# someone installing a Go program. Go checks what it fetches against its
	# own public checksum database, so this path is verified too.
	command -v go >/dev/null 2>&1 || fail "there is no published build for $os/$cpu yet, and Go is not installed.
Install Go from https://go.dev/dl/ and run this again."
	say "No published build yet; building the newest code with Go…"
	build=$(mktemp -d "${TMPDIR:-/tmp}/atrui-build.XXXXXX") || fail "could not make a folder to build in."
	# Go's public module proxy can serve a stale "newest", so ask GitHub
	# directly first and only fall back to the proxy when that fails.
	GOPROXY=direct GOBIN="$build" CGO_ENABLED=0 go install "github.com/$REPO/cmd/$NAME@main" ||
		GOBIN="$build" CGO_ENABLED=0 go install "github.com/$REPO/cmd/$NAME@main" ||
		fail "the build failed; nothing was installed."
	cp "$build/$NAME" "$tmp" || fail "could not read the built program."
	rm -rf "$build"
fi

# ---- 4. Put it in place ----------------------------------------------------

mkdir -p "$dir" || fail "could not make $dir."
chmod 755 "$tmp"
# Moving the file into place is one step, so an interrupted install never
# leaves half a program behind. (When the temporary folder is on another disk
# the move is a copy first, which is why the check above happens before it.)
mv -f "$tmp" "$target" || fail "could not write $target (try running with sudo)."
rm -f "$sums"
trap - EXIT INT TERM

# ---- 5. Say hello ----------------------------------------------------------

say ""
say "  ◈ Atrui is installed."
say ""
say "  $target"
say ""
case ":${PATH:-}:" in
*":$dir:"*) ;;
*)
	say "  Add it to your PATH first:"
	say "    export PATH=\"$dir:\$PATH\""
	say ""
	;;
esac
say "  Next:"
say "    cd your-project     # a git project, on the main branch"
say "    atrui               # then type what you want built"
say ""
say "  Update any time with:  atrui update"
say "  Remove it with:        atrui uninstall"
say ""
say "  ★ github.com/$REPO · koryei.tech · aarav.wtf"
say ""
