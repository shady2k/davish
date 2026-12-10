package conn

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"

	"github.com/pkg/sftp"

	"davish/internal/apperr"
)

func (f sshFilesystem) Replace(ctx context.Context, p string, data []byte) (FileInfo, error) {
	return f.replace(ctx, p, data, nil)
}

func (f sshFilesystem) replace(ctx context.Context, p string, data []byte, expect *FileVersion) (FileInfo, error) {
	target, fi, err := f.ResolveReplacement(p)
	if err != nil {
		return FileInfo{}, err
	}
	if expect != nil && !matchesFileVersion(fi, *expect) {
		return FileInfo{}, changedFile()
	}
	var orig *POSIXAttrs
	if fi != nil {
		orig, _ = fi.Sys().(*POSIXAttrs)
	}
	tmp := path.Join(path.Dir(target), ".davish-"+rand.Text())
	out, err := f.client.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return FileInfo{}, normalizeFileError(err)
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = f.client.Remove(tmp)
		}
	}()
	written, err := writeTemp(ctx, out, data, orig)
	if err != nil {
		return FileInfo{}, err
	}
	if expect != nil {
		now, err := f.Stat(target)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !matchesFileVersion(now, *expect)) {
			return FileInfo{}, changedFile()
		}
		if err != nil {
			return FileInfo{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return FileInfo{}, err
	}
	if err := f.client.PosixRename(tmp, target); err != nil {
		return FileInfo{}, normalizeFileError(err)
	}
	renamed = true
	info, err := f.client.Lstat(target)
	if err != nil {
		return FileInfo{}, normalizeFileError(err)
	}
	if !info.Mode().IsRegular() || info.Size() != written.Size() {
		return FileInfo{}, apperr.New(apperr.FSReplaced, "the file was replaced while it was being saved")
	}
	want, got := sftpAttrs(written), sftpAttrs(info)
	if want != nil && got != nil && (want.UID != got.UID || want.GID != got.GID) {
		return FileInfo{}, apperr.New(apperr.FSReplaced, "the file was replaced while it was being saved")
	}
	return fileInfo(target, info), nil
}

func matchesFileVersion(fi fs.FileInfo, expect FileVersion) bool {
	return fi != nil && fi.ModTime().Unix() == expect.ModTime && fi.Size() == expect.Size
}

func changedFile() error {
	return apperr.New(apperr.FSChanged, "the file changed on the server since it was opened")
}

func (f sshFilesystem) ResolveReplacement(p string) (string, fs.FileInfo, error) {
	target := p
	link, err := f.Lstat(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", nil, err
	}
	if err == nil && link.Mode()&os.ModeSymlink != 0 {
		target, err = f.RealPath(p)
		if err != nil {
			return "", nil, err
		}
		if err := f.checkLinkOwner(link, target); err != nil {
			return "", nil, err
		}
	}
	fi, err := f.Stat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return target, nil, nil
	case err != nil:
		return "", nil, err
	case fi.IsDir():
		return "", nil, apperr.New(apperr.InvalidInput, "path is a directory")
	}
	if attrs, _ := fi.Sys().(*POSIXAttrs); attrs == nil {
		return "", nil, apperr.New(apperr.Internal, "server sent no file attributes")
	}
	return target, fi, nil
}

type sshContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r sshContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (f sshFilesystem) checkLinkOwner(link fs.FileInfo, target string) error {
	refuse := apperr.New(apperr.FSPermissionDenied, "this is a link made by another user to a file that is not theirs, so it is not written through")
	owner, _ := link.Sys().(*POSIXAttrs)
	if owner == nil {
		return refuse
	}
	if owner.UID == 0 {
		return nil
	}
	info, err := f.Stat(target)
	if err != nil {
		return refuse
	}
	attrs, _ := info.Sys().(*POSIXAttrs)
	if attrs == nil || !linkAllowed(owner.UID, attrs.UID) {
		return refuse
	}
	return nil
}

func linkAllowed(linkUID, targetUID uint32) bool {
	return linkUID == 0 || linkUID == targetUID
}

// writeTemp sets attributes on the open file and returns its attributes before close.
func writeTemp(ctx context.Context, f *sftp.File, data []byte, orig *POSIXAttrs) (fs.FileInfo, error) {
	_, err := io.Copy(f, sshContextReader{ctx, bytes.NewReader(data)})
	if err == nil && orig != nil {
		err = keepOwnerAndMode(f, orig)
	}
	var info fs.FileInfo
	if err == nil {
		info, err = f.Stat()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return info, normalizeFileError(err)
}

func keepOwnerAndMode(f *sftp.File, orig *POSIXAttrs) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// Owner first: chown clears setuid and setgid.
	if st := sftpAttrs(info); st == nil || st.UID != orig.UID || st.GID != orig.GID {
		if err := f.Chown(int(orig.UID), int(orig.GID)); err != nil {
			return apperr.Wrap(apperr.FSPermissionDenied, "cannot keep the file's owner", err)
		}
	}
	return f.Chmod(fileMode(orig.Mode))
}

// fileMode converts POSIX permission bits to what sftp.Chmod expects.
func fileMode(mode uint32) os.FileMode {
	m := os.FileMode(mode & 0o777)
	if mode&0o4000 != 0 {
		m |= os.ModeSetuid
	}
	if mode&0o2000 != 0 {
		m |= os.ModeSetgid
	}
	if mode&0o1000 != 0 {
		m |= os.ModeSticky
	}
	return m
}
