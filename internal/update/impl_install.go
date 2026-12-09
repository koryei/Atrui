package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// downloadTimeout is how long a build may take to arrive. A slow connection
// still finishes; a stuck one gives up instead of hanging forever.
const downloadTimeout = 5 * time.Minute

// Install puts the newest Atrui at target, the path of the running program.
// When the release has no build for this computer, it builds the newest code
// from the main branch instead.
func Install(ctx context.Context, r Release, target string) (Result, error) {
	return install(ctx, r, target)
}

// install puts the newest Atrui at target, the path of the running program.
func install(ctx context.Context, r Release, target string) (Result, error) {
	if target == "" {
		return Result{}, errors.New("no program path to replace")
	}
	if r.URL != "" {
		if err := download(ctx, r, target); err != nil {
			return Result{}, err
		}
		return Result{Version: r.Version}, nil
	}
	if err := build(ctx, target); err != nil {
		return Result{}, err
	}
	return Result{Version: "latest", Built: true}, nil
}

// download fetches a release's build, checks it against the release's
// SHA256SUMS file, and only then swaps it in for the running program. A release
// with no checksums file is refused: an unchecked build is never installed.
func download(ctx context.Context, r Release, target string) error {
	if r.ChecksumsURL == "" {
		return ErrNoChecksum
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	want, err := expectedChecksum(ctx, r.ChecksumsURL, r.Asset)
	if err != nil {
		return err
	}
	resp, err := get(ctx, r.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// The size GitHub declares is checked before reading, so a wrong address
	// that announces a huge file costs nothing; the rest is caught while it
	// arrives, by limitedBody.
	if resp.ContentLength > maxDownloadSize {
		return fmt.Errorf("%w: %s says it is %d bytes", ErrDownloadTooLarge, r.Asset, resp.ContentLength)
	}
	return replace(target, limitedBody(resp.Body, maxDownloadSize), want)
}

// get starts a GET request and returns the response when it is a 200.
func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	// The first address is checked as strictly as every redirect: a release
	// that points somewhere other than https on GitHub is refused before a
	// single byte is asked for.
	if err := checkDownloadURL(req.URL); err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	req.Header.Set("User-Agent", "atrui")
	resp, err := downloadClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return resp, nil
}

// downloadHosts are the only places a release file may come from. GitHub
// answers a download on github.com by pointing at a file store of its own, so
// those stores are trusted for the second step and nothing else is. A test adds
// its own server here instead of the rule being loosened for everyone.
var downloadHosts = map[string]bool{
	"github.com":                           true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

// downloadClient fetches release files. It follows a redirect only when the new
// address is https on a GitHub host, which is what stops a release whose
// download address was tampered with from sending this computer to some other
// machine for a program that would then run with the person's own permissions.
var downloadClient = &http.Client{
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("download %s: stopped after %d redirects", req.URL.Redacted(), maxRedirects)
		}
		return checkDownloadURL(req.URL)
	},
}

// maxRedirects is far more hops than GitHub takes (one or two) and only stops a
// redirect chain that never settles.
const maxRedirects = 10

// checkDownloadURL reports an error unless u is somewhere a release file may be
// fetched from: an https address on a GitHub host.
func checkDownloadURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: no address", ErrUntrustedDownload)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("%w: %s is not https", ErrUntrustedDownload, u.Redacted())
	}
	if !downloadHosts[u.Hostname()] {
		return fmt.Errorf("%w: %s is not a GitHub host", ErrUntrustedDownload, u.Hostname())
	}
	return nil
}

// maxDownloadSize is far more than any Atrui build needs, so it only stops an
// address that is not a release from filling the person's disk.
const maxDownloadSize int64 = 128 << 20

// limitedBody reads from r, but refuses to hand out more than limit bytes. It is
// how a download that claims to be a program turns out to be something else
// before it is written anywhere.
func limitedBody(r io.Reader, limit int64) io.Reader {
	return &limitedReader{r: r, left: limit}
}

type limitedReader struct {
	r    io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, ErrDownloadTooLarge
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

// maxChecksumsSize is far more than a list of a few builds needs; it only
// stops a wrong address from being read forever.
const maxChecksumsSize = 1 << 20

// expectedChecksum reads the release's SHA256SUMS file and returns the
// checksum listed for the named build.
func expectedChecksum(ctx context.Context, url, asset string) (string, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumsSize))
	if err != nil {
		return "", fmt.Errorf("read the checksums: %w", err)
	}
	return findChecksum(string(data), asset)
}

// findChecksum looks up a file in the text sha256sum prints: one line per
// file, "<64 hex digits>  <name>" (a "*" before the name marks binary mode).
func findChecksum(sums, asset string) (string, error) {
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != asset {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != sha256.Size*2 {
			return "", fmt.Errorf("the checksum listed for %s is not a SHA-256", asset)
		}
		return sum, nil
	}
	return "", fmt.Errorf("%w: %s is not listed", ErrNoChecksum, asset)
}

// build compiles the newest code from the main branch and swaps the result in.
// It needs the Go toolchain, which is the same tool that installed Atrui in
// the first place, so this is the fallback for a project with no releases yet.
func build(ctx context.Context, target string) error {
	goTool, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("%w: install Go from https://go.dev/dl/ and try again", ErrNoBuild)
	}
	dir, err := os.MkdirTemp("", "atrui-build-*")
	if err != nil {
		return fmt.Errorf("make a folder to build in: %w", err)
	}
	defer os.RemoveAll(dir)

	// Go's public module proxy remembers what "newest" meant for a while, so
	// asking it can hand back code that is hours old. Fetching straight from
	// GitHub always gives the real newest code; the proxy is only the fallback
	// for a computer that has no git installed.
	var lastErr error
	for _, proxy := range []string{"direct", ""} {
		out, err := goInstall(ctx, goTool, dir, proxy)
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = fmt.Errorf("build the newest Atrui: %w\n%s", err, out)
	}
	if lastErr != nil {
		return lastErr
	}

	built := filepath.Join(dir, "atrui")
	if runtime.GOOS == "windows" {
		built += ".exe"
	}
	f, err := os.Open(built)
	if err != nil {
		return fmt.Errorf("find the built program: %w", err)
	}
	defer f.Close()
	return replace(target, f, "")
}

// goInstall builds the newest main branch into dir. An empty proxy keeps the
// person's own Go setting; "direct" skips the module proxy and asks GitHub.
// Go still checks what it downloads against its public checksum database.
func goInstall(ctx context.Context, goTool, dir, proxy string) (string, error) {
	cmd := exec.CommandContext(ctx, goTool, "install", "github.com/"+Repo+"/cmd/atrui@main")
	// GOBIN puts the result in our own folder, so the person's Go setup is
	// left exactly as it was.
	cmd.Env = append(os.Environ(), "GOBIN="+dir, "CGO_ENABLED=0")
	if proxy != "" {
		cmd.Env = append(cmd.Env, "GOPROXY="+proxy)
	}
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// replace writes r beside target and renames it into place. When wantSHA is
// not empty, the written bytes must hash to it first; otherwise nothing is
// swapped and the old program stays. Writing beside the
// target keeps the rename on one disk, which is what makes it atomic: the file
// at target is either the old program or the new one, never a half-written mix.
func replace(target string, r io.Reader, wantSHA string) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".atrui-update-*")
	if err != nil {
		return fmt.Errorf("write beside %s (try running with sudo, or reinstall): %w", target, err)
	}
	tmpName := tmp.Name()
	// A successful rename moves the file away, so this only cleans up after a
	// failure.
	defer os.Remove(tmpName)

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hash), r)
	if err != nil {
		tmp.Close()
		if errors.Is(err, ErrDownloadTooLarge) {
			return fmt.Errorf("%w: it is over the %d byte limit; Atrui was not changed", ErrDownloadTooLarge, maxDownloadSize)
		}
		return fmt.Errorf("write the new program: %w", err)
	}
	// A server can answer "200 OK" with nothing in it. Swapping that in would
	// replace a working program with an empty file, so it is refused and the
	// old program stays exactly as it was.
	if written == 0 {
		tmp.Close()
		return errors.New("the download was empty, so Atrui was not changed; try again in a minute")
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write the new program: %w", err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); wantSHA != "" && got != wantSHA {
		return fmt.Errorf("%w (expected %.12s…, got %.12s…); Atrui was not changed", ErrChecksumMismatch, wantSHA, got)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return fmt.Errorf("make the new program runnable: %w", err)
	}
	return swap(tmpName, target)
}

// swap puts newPath at target. On Unix a rename over the old file is atomic.
// Windows refuses to rename over a running program, so there the old file is
// moved aside first and removed afterwards.
func swap(newPath, target string) error {
	if err := os.Rename(newPath, target); err == nil {
		return nil
	}
	old := target + ".old"
	os.Remove(old)
	if err := os.Rename(target, old); err != nil {
		return fmt.Errorf("replace %s: %w", target, err)
	}
	if err := os.Rename(newPath, target); err != nil {
		// Put the old program back, so a failed update never leaves the
		// person without a working Atrui.
		os.Rename(old, target)
		return fmt.Errorf("replace %s: %w", target, err)
	}
	os.Remove(old)
	return nil
}
