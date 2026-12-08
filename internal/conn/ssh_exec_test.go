package conn

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func needSh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX sh")
	}
}

// pathAfter runs the PATH setup for share under sh started with path, and
// returns the PATH a command then sees.
func pathAfter(t *testing.T, share, path string) string {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", pathSetup(share)+`printf '%s' "$PATH"`) //nolint:gosec // fixed setup run on a temp tree
	cmd.Env = []string{"PATH=" + path}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("sh: %v", err)
	}
	return string(out)
}

func pathHas(path, dir string) bool {
	return strings.Contains(":"+path+":", ":"+dir+":")
}

// sshd gives a command its compiled-in PATH, often /usr/bin:/bin, not the
// one a login shell builds: programs in /usr/local/bin (Docker on Synology),
// the sbin folders or /opt/bin (Entware) were "not installed" (#344, #263).
func TestPathSetupAddsTheFoldersSshdLeavesOut(t *testing.T) {
	needSh(t)
	got := pathAfter(t, t.TempDir(), "/usr/bin:/bin")
	if !strings.HasPrefix(got, "/usr/bin:/bin:") {
		t.Fatalf("PATH = %q: the server's own folders must come first", got)
	}
	for _, d := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/sbin", "/opt/bin", "/opt/sbin"} {
		if !pathHas(got, d) {
			t.Errorf("PATH = %q, missing %s", got, d)
		}
	}
}

// An empty PATH must not gain an empty entry, which sh reads as the
// current folder.
func TestPathSetupAddsNoEmptyEntry(t *testing.T) {
	needSh(t)
	got := pathAfter(t, t.TempDir(), "")
	if strings.HasPrefix(got, ":") || strings.Contains(got, "::") || strings.HasSuffix(got, ":") {
		t.Fatalf("PATH = %q has an empty entry", got)
	}
}

// QNAP's Container Station keeps docker in the volume that holds the apps
// (/share/CACHEDEV1_DATA/.qpkg/container-station/bin), on no PATH sshd
// knows (#344). Shares are links in /share too, and anyone who can write
// to a share could put a "docker" there, so only volume roots count.
func TestPathSetupFindsContainerStationOnQNAPVolumesOnly(t *testing.T) {
	needSh(t)
	share := t.TempDir()
	for _, d := range []string{
		"CACHEDEV1_DATA/.qpkg/container-station/bin",
		"MD0_DATA/.qpkg/container-station/bin",
		"Public/.qpkg/container-station/bin",
	} {
		if err := os.MkdirAll(filepath.Join(share, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	got := pathAfter(t, share, "/usr/bin:/bin")
	for _, d := range []string{"CACHEDEV1_DATA", "MD0_DATA"} {
		if want := filepath.Join(share, d, ".qpkg/container-station/bin"); !pathHas(got, want) {
			t.Errorf("PATH = %q, missing %s", got, want)
		}
	}
	if pathHas(got, filepath.Join(share, "Public/.qpkg/container-station/bin")) {
		t.Errorf("PATH = %q takes programs from a share", got)
	}
}

func TestOutputIsBounded(t *testing.T) {
	var b outputBuffer
	data := make([]byte, (16<<20)+1)
	if n, err := b.Write(data); n != len(data) || err != nil {
		t.Fatalf("sink did not drain output: n = %d, err = %v", n, err)
	}
	if !b.truncated || b.data.Len() != 16<<20 {
		t.Fatalf("truncated = %t, buffered = %d", b.truncated, b.data.Len())
	}
}
