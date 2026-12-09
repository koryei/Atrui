package site

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeCurl answers the installer's downloads from a folder instead of GitHub:
// the last part of the address is the file name, and a missing file is the
// "not found" failure curl -f reports with exit code 22.
const fakeCurl = `#!/bin/sh
out=""; url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out=$2; shift ;;
	-*) ;;
	*) url=$1 ;;
	esac
	shift
done
name=${url##*/}
[ -f "$FAKE_RELEASE/$name" ] || exit 22
cp "$FAKE_RELEASE/$name" "$out"
`

// runInstaller runs install.sh against a fake release folder and returns what
// it printed, whether it failed, and the program it installed (empty if none).
func runInstaller(t *testing.T, files map[string]string) (output string, failed bool, installed string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no sh on Windows")
	}
	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	bin := filepath.Join(dir, "bin")
	dest := filepath.Join(dir, "dest")
	for _, d := range []string{release, bin, dest} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(release, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(fakeCurl), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", "install.sh")
	// Only the stand-in curl and the system tools are visible: no Go, so a
	// failed download cannot fall back to building from source.
	cmd.Env = []string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"HOME=" + dir,
		"TMPDIR=" + dir,
		"ATRUI_INSTALL_DIR=" + dest,
		"FAKE_RELEASE=" + release,
	}
	out, err := cmd.CombinedOutput()
	data, _ := os.ReadFile(filepath.Join(dest, "atrui"))
	return string(out), err != nil, string(data)
}

// assetFor is the file name the installer asks for on this computer.
func assetFor(t *testing.T) string {
	t.Helper()
	cpu := runtime.GOARCH
	if cpu != "amd64" && cpu != "arm64" {
		t.Skipf("the installer does not support %s", cpu)
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("the installer does not support %s", runtime.GOOS)
	}
	return "atrui_" + runtime.GOOS + "_" + cpu
}

func sumLine(content, name string) string {
	sum := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), name)
}

func TestInstallerInstallsABuildThatMatchesItsChecksum(t *testing.T) {
	asset := assetFor(t)
	const program = "#!/bin/sh\necho atrui\n"
	out, failed, installed := runInstaller(t, map[string]string{
		asset:        program,
		"SHA256SUMS": strings.Repeat("0", 64) + "  atrui_other\n" + sumLine(program, asset),
	})
	if failed || installed != program {
		t.Fatalf("failed=%v, installed %q\n%s", failed, installed, out)
	}
}

func TestInstallerRefusesABuildThatDoesNotMatchItsChecksum(t *testing.T) {
	asset := assetFor(t)
	out, failed, installed := runInstaller(t, map[string]string{
		asset:        "a swapped program",
		"SHA256SUMS": sumLine("the real program", asset),
	})
	if !failed || installed != "" || !strings.Contains(out, "does not match its checksum") {
		t.Fatalf("failed=%v, installed %q\n%s", failed, installed, out)
	}
}

func TestInstallerRefusesAReleaseWithoutChecksums(t *testing.T) {
	asset := assetFor(t)
	out, failed, installed := runInstaller(t, map[string]string{asset: "an unchecked program"})
	if !failed || installed != "" || !strings.Contains(out, "SHA256SUMS") {
		t.Fatalf("failed=%v, installed %q\n%s", failed, installed, out)
	}
}

func TestInstallerRefusesABuildTheChecksumsDoNotList(t *testing.T) {
	asset := assetFor(t)
	out, failed, installed := runInstaller(t, map[string]string{
		asset:        "a program",
		"SHA256SUMS": sumLine("a program", "atrui_some_other_build"),
	})
	if !failed || installed != "" || !strings.Contains(out, "does not list a checksum") {
		t.Fatalf("failed=%v, installed %q\n%s", failed, installed, out)
	}
}

// A download address can be answered by anyone unless the installer insists on
// https, and a redirect is where that insistence is easiest to lose. These are
// one flag each in the script, so they are checked by reading it: nothing else
// would notice the day one of them is dropped. The build folder is checked in
// the same place, because an install that fails halfway must leave nothing
// behind wherever it stopped.
func TestInstallerFetchesOnlyOverHttpsAndCleansUpEverything(t *testing.T) {
	script := read(t, "install.sh")
	for _, want := range []string{
		"--proto '=https'",       // the first request
		"--proto-redir '=https'", // and every redirect it leads to
		"--tlsv1.2",
		"--max-filesize",
		"--https-only", // the wget path, for computers without curl
	} {
		if !strings.Contains(script, want) {
			t.Errorf("install.sh lacks %q", want)
		}
	}

	start := strings.Index(script, "trap 'rm -f \"$tmp\" \"$sums\"")
	if start < 0 {
		t.Fatal("install.sh has no cleanup trap for its temporary files")
	}
	trapLine := script[start:]
	if end := strings.Index(trapLine, "\n"); end >= 0 {
		trapLine = trapLine[:end]
	}
	if !strings.Contains(trapLine, `rm -rf "$build"`) {
		t.Error("the cleanup trap does not remove the folder a failed build made")
	}
	// The folder is named before the trap is set, or `set -u` would stop a
	// failed install with a message about an unset variable.
	if !strings.Contains(script[:start], `build=""`) {
		t.Error("build is named only after the cleanup trap that removes it")
	}
}
