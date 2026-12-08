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
	if expect != nil && !sameVersion(fi, *expect) {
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
	if err := writeTemp(ctx, f.client, tmp, out, data, orig); err != nil {
		return FileInfo{}, err
	}
	if expect != nil {
		now, err := f.Stat(target)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !sameVersion(now, *expect)) {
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
	info, err := f.client.Stat(target)
	if err != nil {
		return FileInfo{}, normalizeFileError(err)
	}
	return fileInfo(target, info), nil
}

func sameVersion(fi fs.FileInfo, expect FileVersion) bool {
	return fi != nil && fi.ModTime().Unix() == expect.ModTime && fi.Size() == expect.Size
}

func changedFile() error {
	return apperr.New(apperr.FSChanged, "the file changed on the server since it was opened")
}

func (f sshFilesystem) ResolveReplacement(p string) (string, fs.FileInfo, error) {
	target := p
	if fi, err := f.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if target, err = f.RealPath(p); err != nil {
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

// writeTemp writes data to tmp and gives it orig's owner and mode.
func writeTemp(ctx context.Context, sc *sftp.Client, tmp string, f *sftp.File, data []byte, orig *POSIXAttrs) error {
	_, err := io.Copy(f, sshContextReader{ctx, bytes.NewReader(data)})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return normalizeFileError(err)
	}
	if orig == nil {
		return nil
	}

	// Owner first: chown clears setuid and setgid.
	fi, err := sc.Stat(tmp)
	if err != nil {
		return normalizeFileError(err)
	}
	if st := sftpAttrs(fi); st == nil || st.UID != orig.UID || st.GID != orig.GID {
		if err := sc.Chown(tmp, int(orig.UID), int(orig.GID)); err != nil {
			// Writing anyway would hand the file to us; refuse instead.
			return apperr.Wrap(apperr.FSPermissionDenied, "cannot keep the file's owner", err)
		}
	}
	if err := sc.Chmod(tmp, fileMode(orig.Mode)); err != nil {
		return normalizeFileError(err)
	}
	return nil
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
