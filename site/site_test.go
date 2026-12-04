// Package site holds no Go code. This test file only guards the Obsidian
// Forge rules for atrui.tech (see BRAND_KIT.md), so a later edit to the page
// cannot quietly bring back glows, tiny text or a page that scrolls.
package site

import (
	"os"
	"regexp"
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
	for _, want := range []string{"#09090b", "#111114", "#222228", "#f59e0b", "#10b981", "#38bdf8", "#ef4444"} {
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
	if !strings.Contains(html, "go install github.com/koryei/atrui/cmd/atrui@latest") || !strings.Contains(html, "data-copy") {
		t.Error("the copyable go install command is missing")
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
