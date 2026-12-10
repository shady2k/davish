package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/fakessh"
)

type backupTestFS struct {
	*sftp.Client
}

func (sc backupTestFS) Open(p string) (conn.FileReader, error) {
	return sc.Client.Open(p)
}

func (sc backupTestFS) OpenFile(p string, flag int) (conn.FileWriter, error) {
	return sc.Client.OpenFile(p, flag)
}

func TestBackupKeepsModeAndTimes(t *testing.T) {
	posixOnly(t)
	sc := fakessh.LocalSFTP(t)
	p := filepath.Join(realTempDir(t), "app.conf")
	if err := os.WriteFile(p, []byte("secret"), 0o640); err != nil { //nolint:gosec // a mode or a temp path is what this test is about
		t.Fatal(err)
	}
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	name, err := backup(context.Background(), backupTestFS{sc}, p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 || !fi.ModTime().Equal(when) {
		t.Errorf("backup mode %v, time %v; want 0640 and %v", fi.Mode().Perm(), fi.ModTime(), when)
	}
	if b, _ := os.ReadFile(name); string(b) != "secret" { //nolint:gosec // test path
		t.Errorf("backup content %q", b)
	}
}

// The backup's times are set by name; if the name is a link by then, the file
// behind it is left alone.
func TestSetBackupTimesLeavesALinkTargetAlone(t *testing.T) {
	sc := fakessh.LocalSFTP(t)
	dir := t.TempDir()
	name := filepath.Join(dir, "a.bak")
	if err := os.WriteFile(name, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	made, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(other, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, name); err != nil {
		t.Fatal(err)
	}
	err = setBackupTimes(backupTestFS{sc}, name, made, time.Now())
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.FSChanged {
		t.Fatalf("setBackupTimes through a link = %v, want FS_CHANGED", err)
	}
	if fi, _ := os.Stat(other); !fi.ModTime().Equal(old) {
		t.Errorf("the file behind the link got new times: %v", fi.ModTime())
	}
}

func TestTrustedDirAcceptsYourOwnFolder(t *testing.T) {
	dir := realTempDir(t)
	if _, err := TrustedDir(fakessh.LocalSFTP(t), dir); err != nil {
		t.Fatalf("TrustedDir(own folder) = %v, want nil", err)
	}
}

func TestTrustedDirRefusesAFolderOthersMayWrite(t *testing.T) {
	posixOnly(t)
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0o777); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	if got := codeOf(second(TrustedDir(fakessh.LocalSFTP(t), dir))); got != apperr.FSSharedFolder {
		t.Fatalf("code = %q, want %q", got, apperr.FSSharedFolder)
	}
}

func TestTrustedDirRefusesAParentOthersMayWrite(t *testing.T) {
	posixOnly(t)
	parent := realTempDir(t)
	child := filepath.Join(parent, "child")
	if err := os.Mkdir(child, 0o755); err != nil { //nolint:gosec // a normal folder
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o777); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	if got := codeOf(second(TrustedDir(fakessh.LocalSFTP(t), child))); got != apperr.FSSharedFolder {
		t.Fatalf("code = %q, want %q", got, apperr.FSSharedFolder)
	}
}

func TestTrustedDirAcceptsAStickyFolder(t *testing.T) {
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0o777|os.ModeSticky); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	if _, err := TrustedDir(fakessh.LocalSFTP(t), dir); err != nil {
		t.Fatalf("TrustedDir(sticky folder) = %v, want nil", err)
	}
}

// A link you own leads to your own folder: allowed, and the folder is
// returned, so the build happens there and not through the link.
func TestTrustedDirFollowsYourOwnLink(t *testing.T) {
	posixOnly(t)
	root := realTempDir(t)
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil { //nolint:gosec // a normal folder
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	sc := fakessh.LocalSFTP(t)
	// This server's RealPath does not resolve links (OpenSSH's does); a link
	// left on the real path is refused (TestTrustedDirRefusesALinkOnTheRealPath).
	if resolved, err := sc.RealPath(link); err != nil || resolved == link {
		t.Skip("the test server's RealPath does not resolve links")
	}
	got, err := TrustedDir(sc, link)
	if err != nil || got != target {
		t.Fatalf("TrustedDir(link to own folder) = %q, %v; want %q, nil", got, err, target)
	}
}

func TestTrustedDirRefusesALinkToASharedFolder(t *testing.T) {
	posixOnly(t)
	root := realTempDir(t)
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil { //nolint:gosec // made shared below
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o777); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	sc := fakessh.LocalSFTP(t)
	// This server's RealPath does not resolve links (OpenSSH's does), so the
	// shared folder the link leads to cannot be seen here.
	if resolved, err := sc.RealPath(link); err != nil || resolved == link {
		t.Skip("the test server's RealPath does not resolve links")
	}
	if got := codeOf(second(TrustedDir(sc, link))); got != apperr.FSSharedFolder {
		t.Fatalf("code = %q, want %q", got, apperr.FSSharedFolder)
	}
}

// In a folder others can rename in, the backup's times would be set by a name
// that could be a link by then: the backup is made, with its mode, and keeps
// its own times.
func TestBackupSkipsTimesInASharedFolder(t *testing.T) {
	posixOnly(t)
	sc := fakessh.LocalSFTP(t)
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0o777); err != nil { //nolint:gosec // a shared folder is what this test is about
		t.Fatal(err)
	}
	p := filepath.Join(dir, "app.conf")
	if err := os.WriteFile(p, []byte("secret"), 0o640); err != nil { //nolint:gosec // a mode or a temp path is what this test is about
		t.Fatal(err)
	}
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	name, err := backup(context.Background(), backupTestFS{sc}, p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 || fi.ModTime().Equal(when) {
		t.Errorf("backup mode %v, time %v; want 0640 and a time other than %v", fi.Mode().Perm(), fi.ModTime(), when)
	}
}
