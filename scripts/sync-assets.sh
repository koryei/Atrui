#!/bin/sh
# Sync shared brand assets and relay home page from their canonical sources:
#   - site/assets/*, site/fonts/*, site/site.webmanifest
#       -> relay-worker/public/
#       -> internal/relay/static/
#   - site/fonts/{inter-latin.woff2,jetbrains-mono-latin.woff2}
#       -> internal/web/fonts/
#   - relay-worker/src/home.js (HOME template)
#       -> internal/relay/impl_home.go (homePage)
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

for dest in "$ROOT/relay-worker/public" "$ROOT/internal/relay/static"; do
	mkdir -p "$dest/assets" "$dest/fonts"
	cp "$ROOT/site/assets/"* "$dest/assets/"
	cp "$ROOT/site/fonts/"* "$dest/fonts/"
	cp "$ROOT/site/site.webmanifest" "$dest/site.webmanifest"
done

mkdir -p "$ROOT/internal/web/fonts"
cp "$ROOT/site/fonts/inter-latin.woff2" "$ROOT/internal/web/fonts/inter-latin.woff2"
cp "$ROOT/site/fonts/jetbrains-mono-latin.woff2" "$ROOT/internal/web/fonts/jetbrains-mono-latin.woff2"

home_src="$ROOT/relay-worker/src/home.js"
home_dst="$ROOT/internal/relay/impl_home.go"
tmp="$(mktemp "${TMPDIR:-/tmp}/atrui-home.XXXXXX")"
trap 'rm -f "$tmp"' EXIT

awk '
BEGIN {
	in_js = 0
	page = ""
	while ((getline line < ARGV[1]) > 0) {
		if (!in_js) {
			idx = index(line, "String.raw`")
			if (idx > 0) {
				in_js = 1
				page = substr(line, idx + length("String.raw`"))
			}
		} else if (line == "`;") {
			in_js = 0
			break
		} else {
			page = page "\n" line
		}
	}
	close(ARGV[1])
	if (page == "") {
		print "sync-assets.sh: could not read HOME from " ARGV[1] > "/dev/stderr"
		exit 1
	}
	ARGV[1] = ""
	in_go = 0
	replaced = 0
}
{
	if (!in_go) {
		if (index($0, "const homePage = `") == 1) {
			in_go = 1
			replaced = 1
			print "const homePage = `" page "\n`"
			next
		}
		print
	} else if ($0 == "`") {
		in_go = 0
	}
}
END {
	if (!replaced) {
		print "sync-assets.sh: could not find homePage in " FILENAME > "/dev/stderr"
		exit 1
	}
}
' "$home_src" "$home_dst" > "$tmp"
mv "$tmp" "$home_dst"
