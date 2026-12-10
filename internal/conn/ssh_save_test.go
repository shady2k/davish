package conn

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"davish/internal/apperr"
	"davish/internal/fakessh"
)

func TestLinkAllowed(t *testing.T) {
	for _, c := range []struct {
		link, target uint32
		want         bool
	}{
		{0, 0, true},       // root's link to a root file
		{0, 1000, true},    // root linked to a user's file: root decided it
		{1000, 1000, true}, // a user's link to their own file
		{1000, 0, false},   // a user's link to a root file: the planted link
		{1000, 33, false},  // a user's link to another user's file
	} {
		if got := linkAllowed(c.link, c.target); got != c.want {
			t.Errorf("linkAllowed(%d, %d) = %v, want %v", c.link, c.target, got, c.want)
		}
	}
}

func TestWriteTargetFollowsALinkToYourOwnFileAndRefusesOneToNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs POSIX owners and modes")
	}
	if os.Geteuid() == 0 {
		t.Skip("root's links are followed, whatever they point to")
	}
	sc := fakessh.LocalSFTP(t)
	dir := t.TempDir()
	actual := filepath.Join(dir, "real.conf")
	if err := os.WriteFile(actual, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.conf")
	dangling := filepath.Join(dir, "dangling.conf")
	if err := os.Symlink(actual, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	// (This server's RealPath does not resolve links; OpenSSH's does. The
	// owner rule is the same either way.)
	if got, _, err := (sshFilesystem{sc}).ResolveReplacement(link); err != nil || got == "" {
		t.Errorf("link to own file: %q, %v", got, err)
	}
	if _, _, err := (sshFilesystem{sc}).ResolveReplacement(dangling); err == nil {
		t.Error("a link to nothing was written through")
	} else {
		var app *apperr.Error
		if !errors.As(err, &app) || (app.Code != apperr.FSPermissionDenied && app.Code != apperr.NotFound) {
			t.Errorf("link to nothing: %v", err)
		}
	}
}

// Owner and mode go on the open file. tmp is swapped for a link to another
// file right after it is made; the file the link points to must keep its mode.
func TestKeepOwnerAndModeActsOnTheOpenFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs POSIX owners and modes")
	}
	sc := fakessh.LocalSFTP(t)
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("secret"), 0o640); err != nil { //nolint:gosec // a mode or a temp path is what this test is about
		t.Fatal(err)
	}
	tmp := filepath.Join(dir, ".f.davish-tmp")
	f, err := sc.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		t.Fatal(err)
	}
	// The swap: the name now leads to the victim.
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, tmp); err != nil {
		t.Fatal(err)
	}
	st := &POSIXAttrs{UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), Mode: 0o600} //nolint:gosec // ids fit
	if err := keepOwnerAndMode(f, st); err != nil {
		t.Fatal(err)
	}
	f.Close() //nolint:errcheck,gosec // test
	if fi, err := os.Stat(victim); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("the file the swapped name led to was changed: %v, %v", fi.Mode().Perm(), err)
	}
}

func TestWriteKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs POSIX owners and modes")
	}
	sc := fakessh.LocalSFTP(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "a.conf")
	if err := os.WriteFile(p, []byte("old"), 0o640); err != nil { //nolint:gosec // a mode or a temp path is what this test is about
		t.Fatal(err)
	}
	if _, err := (sshFilesystem{sc}).Replace(t.Context(), p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("file mode = %v, err = %v", fi, err)
	}
	if data, err := os.ReadFile(p); err != nil || string(data) != "new" { //nolint:gosec // reads the fixture created in t.TempDir
		t.Fatalf("file content = %q, err = %v", data, err)
	}
}
