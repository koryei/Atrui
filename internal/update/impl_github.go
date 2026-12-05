package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// githubAPI is where GitHub answers questions about a repository.
const githubAPI = "https://api.github.com"

// NewChecker returns the checker that asks GitHub about repo ("owner/name").
func NewChecker(repo string) Checker { return newGitHubChecker(repo) }

// Newer reports whether version a is newer than version b. Both may be "dev",
// which is older than every real version. A version is compared number by
// number, so v0.10.0 is newer than v0.9.0 (a plain text comparison would get
// that backwards).
func Newer(a, b string) bool { return newer(a, b) }

// githubChecker asks GitHub for the newest release of one repository.
type githubChecker struct {
	repo   string
	base   string
	client *http.Client
}

func newGitHubChecker(repo string) *githubChecker {
	return &githubChecker{
		repo: repo,
		base: githubAPI,
		// A check must never hold up the program, so it gives up quickly.
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// asset is one file attached to a release.
type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

// releaseJSON is the part of GitHub's answer this package reads.
type releaseJSON struct {
	TagName string  `json:"tag_name"`
	Body    string  `json:"body"`
	Assets  []asset `json:"assets"`
}

func (c *githubChecker) Latest(ctx context.Context) (Release, error) {
	url := c.base + "/repos/" + c.repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Release{}, fmt.Errorf("ask GitHub for the newest release: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "atrui")

	resp, err := c.client.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("ask GitHub for the newest release: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		// Nothing has been published yet. That is a normal state for a young
		// project, not a failure.
		return Release{}, ErrNoRelease
	default:
		return Release{}, fmt.Errorf("ask GitHub for the newest release: %s", resp.Status)
	}

	var r releaseJSON
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return Release{}, fmt.Errorf("read GitHub's answer: %w", err)
	}
	if r.TagName == "" {
		return Release{}, ErrNoRelease
	}
	return Release{
		Version:      r.TagName,
		URL:          assetURL(r.Assets, runtime.GOOS, runtime.GOARCH),
		Asset:        assetName(runtime.GOOS, runtime.GOARCH),
		ChecksumsURL: assetURLByName(r.Assets, checksumsName),
		Notes:        r.Body,
	}, nil
}

// assetURL finds the download for one computer among a release's files. It
// returns "" when the release has no build for it, which tells Install to
// build the newest code instead.
func assetURL(assets []asset, goos, goarch string) string {
	return assetURLByName(assets, assetName(goos, goarch))
}

// checksumsName is the file in every release that lists the SHA-256 of each
// build, in the format the sha256sum program prints.
const checksumsName = "SHA256SUMS"

// assetURLByName finds one file of a release by its exact name.
func assetURLByName(assets []asset, name string) string {
	for _, a := range assets {
		if a.Name == name {
			return a.URL
		}
	}
	return ""
}

// assetName is what a release calls the build for one computer, for example
// "atrui_linux_amd64" or "atrui_windows_amd64.exe". The install script looks
// for exactly the same names.
func assetName(goos, goarch string) string {
	name := "atrui_" + goos + "_" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// newer compares two versions number by number, so v0.10.0 is newer than
// v0.9.0 (a plain text comparison would get that backwards).
func newer(a, b string) bool {
	av, aok := parseVersion(a)
	bv, bok := parseVersion(b)
	switch {
	case !aok && !bok:
		return false
	case !aok:
		// "dev" is a build made outside a release, so it is older than every
		// real version and is always offered the newest one.
		return false
	case !bok:
		return true
	}
	for i := range av {
		if av[i] != bv[i] {
			return av[i] > bv[i]
		}
	}
	return false
}

// parseVersion turns "v1.2.3" into [1 2 3]. Anything that is not a version,
// such as "dev", is reported as not being one.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if v == "" {
		return out, false
	}
	parts := strings.Split(v, ".")
	if len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		// A pre-release suffix such as "1.2.3-rc1" compares as its number.
		if number, _, found := strings.Cut(p, "-"); found {
			p = number
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Head asks GitHub for the commit at the tip of the main branch. The "sha"
// media type makes GitHub answer with just the hash, not the whole commit.
func (c *githubChecker) Head(ctx context.Context) (string, error) {
	url := c.base + "/repos/" + c.repo + "/commits/main"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("ask GitHub for the newest commit: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github.sha")
	req.Header.Set("User-Agent", "atrui")

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("ask GitHub for the newest commit: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ask GitHub for the newest commit: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return "", fmt.Errorf("read GitHub's answer: %w", err)
	}
	sha := strings.TrimSpace(string(data))
	if len(sha) < 7 {
		return "", fmt.Errorf("GitHub sent %q instead of a commit hash", sha)
	}
	return sha, nil
}

// sameCommit compares two commit hashes where one may be shortened.
func sameCommit(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if len(a) < 7 || len(b) < 7 {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return strings.HasPrefix(b, a)
}
