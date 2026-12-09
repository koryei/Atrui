// Package site holds no Go code. This test file only guards the Atrui brand
// rules for atrui.tech (see BRAND_KIT.md), so a later edit to the page cannot
// quietly bring back glows, tiny text or a page that scrolls.
package site

import (
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPageKeepsTheBrandColours(t *testing.T) {
	css := read(t, "styles.css")
	for _, want := range []string{"#252a26", "#232824", "#303531", "#ecefec", "#a6b0a8", "#8a948c", "#34c46f", "#f4736f"} {
		if !strings.Contains(css, want) {
			t.Errorf("styles.css lacks the brand colour %s", want)
		}
	}
}

func TestPageIsFlat(t *testing.T) {
	css := read(t, "styles.css")
	if strings.Contains(css, "gradient(") {
		t.Error("styles.css uses a gradient; use a flat fill")
	}
	if strings.Contains(css, "backdrop-filter") || strings.Contains(css, "filter: blur") {
		t.Error("styles.css blurs something; use a flat fill")
	}
	if strings.Contains(css, "text-transform: uppercase") {
		t.Error("styles.css uses uppercase labels; use sentence case")
	}
	for _, m := range regexp.MustCompile(`(?m)^\s*box-shadow:\s*([^;]+);`).FindAllStringSubmatch(css, -1) {
		if strings.TrimSpace(m[1]) != "none" {
			t.Errorf("styles.css has a shadow %q; use a 1px hairline", m[1])
		}
	}
}

// Principle 2: numbers never jitter. The page sets tabular figures once, on the
// body, and no rule may use the "font" shorthand (which would reset them).
func TestNumbersAreTabular(t *testing.T) {
	css := read(t, "styles.css")
	body := regexp.MustCompile(`(?s)\nbody \{(.*?)\n\}`).FindStringSubmatch(css)
	if body == nil || !strings.Contains(body[1], "font-variant-numeric: tabular-nums") {
		t.Error("body must set font-variant-numeric: tabular-nums")
	}
	for _, m := range regexp.MustCompile(`(?m)^\s*font:\s*([^;]+);`).FindAllStringSubmatch(css, -1) {
		if strings.TrimSpace(m[1]) != "inherit" {
			t.Errorf("the font shorthand %q resets tabular figures", m[1])
		}
	}
}

// Nothing is set smaller than 12px (the unit --u is 1px up to 1440x900).
func TestNoTextSmallerThanTwelvePixels(t *testing.T) {
	css := read(t, "styles.css")
	re := regexp.MustCompile(`font-size:\s*(?:calc\(var\(--u\) \* ([\d.]+)\)|([\d.]+)px)`)
	for _, m := range re.FindAllStringSubmatch(css, -1) {
		raw := m[1]
		if raw == "" {
			raw = m[2]
		}
		if size, _ := strconv.ParseFloat(raw, 64); size < 12 {
			t.Errorf("%s sets text at %gpx; the floor is 12px", m[0], size)
		}
	}
}

// Principle 5: one viewport on desktop. The body is exactly the screen tall and
// does not scroll; the page may scroll only under 900px wide.
func TestDesktopPageFitsOneViewport(t *testing.T) {
	css := read(t, "styles.css")
	body := regexp.MustCompile(`(?s)\nbody \{(.*?)\n\}`).FindStringSubmatch(css)
	if body == nil {
		t.Fatal("no body rule")
	}
	for _, want := range []string{"height: 100dvh", "overflow: hidden", "grid-template-columns: minmax(0, 1fr)"} {
		if !strings.Contains(body[1], want) {
			t.Errorf("body lacks %q", want)
		}
	}
}

func TestPageHasTheInstallCommandThreeTabsAndTheCredit(t *testing.T) {
	html := read(t, "index.html")
	const install = "curl -fsSL https://atrui.tech/install.sh | sh"
	if !strings.Contains(html, install) || !strings.Contains(html, "data-copy") {
		t.Error("the copyable one-line install command is missing")
	}
	// The button must copy exactly the command it shows, or people paste
	// something different from what they read.
	if js := read(t, "app.js"); !strings.Contains(js, `const INSTALL_CMD = "`+install+`";`) {
		t.Error("app.js copies a different command from the one on the page")
	}
	if got := strings.Count(html, `role="tab"`); got != 3 {
		t.Errorf("the live preview has %d tabs, want 3", got)
	}
	for _, want := range []string{"Star this on GitHub", "Made by Aarav Banshiwala", "koryei.tech", "aarav.wtf", `<span class="wordmark">Atrui</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
}

// The one-line command is only worth pasting if the page says what the
// installer does with the download and how to undo it. These are the promises
// a stranger reads before running a script from the internet, so they stay.
func TestPageSaysWhatTheInstallerDoes(t *testing.T) {
	html := read(t, "index.html")
	for _, want := range []string{
		"Download checked against SHA256SUMS",
		"atrui update",
		"atrui uninstall",
		"64-bit Intel or ARM",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html no longer says %q", want)
		}
	}
	// A version badge has to name a version that exists. Nothing has been
	// tagged or released, so the badge shows the licence alone.
	if strings.Contains(html, ">v1.0") {
		t.Error("index.html claims v1.0; no such release exists")
	}
}

// The installer is the first thing most people run, so it has to stay plain
// POSIX shell: a minimal Linux box has no bash, and a script that only works
// in bash would fail there with a confusing error.
func TestInstallerIsPlainPosixShell(t *testing.T) {
	info, err := os.Stat("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Error("install.sh is not executable")
	}
	script := read(t, "install.sh")
	if !strings.HasPrefix(script, "#!/bin/sh") {
		t.Error("install.sh must start with #!/bin/sh")
	}
	for _, banned := range []string{"[[", "function ", "local ", "set -o pipefail", "echo -e"} {
		if strings.Contains(script, banned) {
			t.Errorf("install.sh uses %q, which is not POSIX shell", banned)
		}
	}
	for _, want := range []string{
		"linux", "darwin", "amd64", "arm64",
		"/usr/local/bin", ".local/bin",
		"atrui update", "atrui uninstall",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("install.sh lacks %q", want)
		}
	}
}

// A variable name must be braced when a non-ASCII character follows it. Under
// a non-UTF-8 locale, which is the default on many minimal Linux servers, the
// shell reads the bytes of the character as part of the name: "$cpu…" becomes
// the variable "cpu…", which is unset, and `set -u` stops the install with a
// message nobody can act on.
func TestInstallerBracesVariablesBeforeNonAsciiText(t *testing.T) {
	script := read(t, "install.sh")
	for i, line := range strings.Split(script, "\n") {
		for j := 0; j < len(line); j++ {
			if line[j] != '$' {
				continue
			}
			// Walk the name the shell would read.
			k := j + 1
			for k < len(line) && (isShellNameByte(line[k])) {
				k++
			}
			if k == j+1 || k >= len(line) || line[k] < 0x80 {
				continue
			}
			t.Errorf("line %d: %q ends a variable name with a non-ASCII byte; brace it as ${...}",
				i+1, line[j:k])
		}
	}
}

// isShellNameByte reports whether b can be part of a variable name.
func isShellNameByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// A syntax error in the installer would only show up on a stranger's computer,
// so it is checked here instead.
func TestInstallerParsesAsShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh on Windows")
	}
	out, err := exec.Command("sh", "-n", "install.sh").CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh does not parse: %v\n%s", err, out)
	}
}

// ---- search and sharing -------------------------------------------------

func metaContent(t *testing.T, html, attr, name string) string {
	t.Helper()
	re := regexp.MustCompile(`<meta\s+` + attr + `="` + regexp.QuoteMeta(name) + `"\s+content="([^"]*)"`)
	m := re.FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("index.html has no <meta %s=%q>", attr, name)
	}
	return m[1]
}

func TestPageHasTheMetadataSearchEnginesAndShareCardsNeed(t *testing.T) {
	html := read(t, "index.html")

	title := regexp.MustCompile(`<title>([^<]*)</title>`).FindStringSubmatch(html)
	if title == nil || len([]rune(title[1])) > 60 {
		t.Errorf("the <title> is missing or longer than 60 characters: %v", title)
	}
	if d := metaContent(t, html, "name", "description"); len([]rune(d)) < 70 || len([]rune(d)) > 160 {
		t.Errorf("the description is %d characters, want 70 to 160", len([]rune(d)))
	}
	if !strings.Contains(html, `<link rel="canonical" href="https://atrui.tech/">`) {
		t.Error("the canonical address is missing")
	}
	if got := metaContent(t, html, "name", "twitter:card"); got != "summary_large_image" {
		t.Errorf("twitter:card = %q", got)
	}
	for _, name := range []string{"og:title", "og:description", "og:url", "og:image", "og:image:alt", "og:site_name"} {
		if metaContent(t, html, "property", name) == "" {
			t.Errorf("%s is empty", name)
		}
	}
	for _, name := range []string{"twitter:title", "twitter:description", "twitter:image", "twitter:image:alt"} {
		if metaContent(t, html, "name", name) == "" {
			t.Errorf("%s is empty", name)
		}
	}
}

func TestShareImageIsTheRightSizeAndEveryIconExists(t *testing.T) {
	f, err := os.Open("assets/og-image.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 1200 || cfg.Height != 630 {
		t.Errorf("og-image.png is %dx%d, want 1200x630", cfg.Width, cfg.Height)
	}
	for name, size := range map[string]int{"apple-touch-icon.png": 180, "icon-192.png": 192, "icon-512.png": 512, "favicon-32.png": 32} {
		g, err := os.Open("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		c, err := png.DecodeConfig(g)
		g.Close()
		if err != nil || c.Width != size || c.Height != size {
			t.Errorf("%s should be %dx%d (error: %v, got %dx%d)", name, size, size, err, c.Width, c.Height)
		}
	}
}

func TestStructuredDataManifestAndSitemapAreValid(t *testing.T) {
	html := read(t, "index.html")
	m := regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`).FindStringSubmatch(html)
	if m == nil {
		t.Fatal("the schema.org data is missing")
	}
	var ld struct {
		Graph []map[string]any `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(m[1]), &ld); err != nil {
		t.Fatalf("the schema.org data is not valid JSON: %v", err)
	}
	types := map[string]bool{}
	for _, node := range ld.Graph {
		if s, ok := node["@type"].(string); ok {
			types[s] = true
		}
	}
	if !types["WebSite"] || !types["SoftwareApplication"] {
		t.Errorf("schema.org types = %v, want WebSite and SoftwareApplication", types)
	}
	if strings.Contains(m[1], "aggregateRating") || strings.Contains(m[1], "ratingValue") {
		t.Error("the schema.org data claims ratings; there are none to show")
	}

	var manifest struct {
		Name  string `json:"name"`
		Icons []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}
	if err := json.Unmarshal([]byte(read(t, "site.webmanifest")), &manifest); err != nil || manifest.Name != "Atrui" {
		t.Fatalf("site.webmanifest is invalid: %v", err)
	}
	for _, icon := range manifest.Icons {
		if _, err := os.Stat(icon.Src); err != nil {
			t.Errorf("the manifest names %s, which does not exist", icon.Src)
		}
	}

	sitemap := read(t, "sitemap.xml")
	if !strings.Contains(sitemap, "<loc>https://atrui.tech/</loc>") {
		t.Error("sitemap.xml does not list the home page")
	}
	robots := read(t, "robots.txt")
	if !strings.Contains(robots, "Sitemap: https://atrui.tech/sitemap.xml") || strings.Contains(robots, "Disallow: /\n") {
		t.Error("robots.txt must point at the sitemap and must not block the site")
	}
	if !strings.Contains(read(t, "404.html"), "noindex") {
		t.Error("404.html should not be indexed")
	}
}
