package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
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
		if err := download(ctx, r.URL, target); err != nil {
			return Result{}, err
		}
		return Result{Version: r.Version}, nil
	}
	if err := build(ctx, target); err != nil {
		return Result{}, err
	}
	return Result{Version: "latest", Built: true}, nil
}

// download fetches a release's build and swaps it in for the running program.
func download(ctx context.Context, url, target string) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	req.Header.Set("User-Agent", "atrui")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return replace(target, resp.Body)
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

	cmd := exec.CommandContext(ctx, goTool, "install", "github.com/"+Repo+"/cmd/atrui@latest")
	// GOBIN puts the result in our own folder, so the person's Go setup is
	// left exactly as it was.
	cmd.Env = append(os.Environ(), "GOBIN="+dir, "CGO_ENABLED=0")
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build the newest Atrui: %w\n%s", err, strings.TrimSpace(out.String()))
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
	return replace(target, f)
}

// replace writes r beside target and renames it into place. Writing beside the
// target keeps the rename on one disk, which is what makes it atomic: the file
// at target is either the old program or the new one, never a half-written mix.
func replace(target string, r io.Reader) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".atrui-update-*")
	if err != nil {
		return fmt.Errorf("write beside %s (try running with sudo, or reinstall): %w", target, err)
	}
	tmpName := tmp.Name()
	// A successful rename moves the file away, so this only cleans up after a
	// failure.
	defer os.Remove(tmpName)

	written, err := io.Copy(tmp, r)
	if err != nil {
		tmp.Close()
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
