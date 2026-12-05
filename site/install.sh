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
Build it yourself with: go install github.com/$REPO/cmd/$NAME@latest"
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
if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
	dir=/usr/local/bin
elif [ -n "${HOME:-}" ]; then
	dir="$HOME/.local/bin"
else
	fail "cannot find a folder to install into: set HOME and run this again."
fi
target="$dir/$NAME"

# ---- 3. Fetch the newest build --------------------------------------------

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL "$1" -o "$2"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -qO "$2" "$1"; }
else
	fail "this installer needs curl or wget to download Atrui."
fi

tmp=$(mktemp "${TMPDIR:-/tmp}/atrui-install.XXXXXX") || fail "could not make a temporary file."
trap 'rm -f "$tmp"' EXIT INT TERM

url="https://github.com/$REPO/releases/latest/download/${NAME}_${os}_${cpu}"
say "Downloading Atrui for ${os}/${cpu}…"

if ! fetch "$url" "$tmp" 2>/dev/null || [ ! -s "$tmp" ]; then
	# No release has been published yet, or it has no build for this computer.
	# Building the newest code needs Go, which is a fair thing to ask of
	# someone installing a Go program.
	command -v go >/dev/null 2>&1 || fail "there is no published build for $os/$cpu yet, and Go is not installed.
Install Go from https://go.dev/dl/ and run this again."
	say "No published build yet; building the newest code with Go…"
	build=$(mktemp -d "${TMPDIR:-/tmp}/atrui-build.XXXXXX") || fail "could not make a folder to build in."
	GOBIN="$build" CGO_ENABLED=0 go install "github.com/$REPO/cmd/$NAME@latest" ||
		fail "the build failed; nothing was installed."
	cp "$build/$NAME" "$tmp" || fail "could not read the built program."
	rm -rf "$build"
fi

# ---- 4. Put it in place ----------------------------------------------------

mkdir -p "$dir" || fail "could not make $dir."
chmod 755 "$tmp"
# Moving the file into place is one step, so an interrupted install never
# leaves half a program behind.
mv -f "$tmp" "$target" || fail "could not write $target (try running with sudo)."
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
