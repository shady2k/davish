package conn

import (
	"context"
	"io/fs"
	"time"

	"github.com/pkg/sftp"
)

type sshFilesystem struct{ client *sftp.Client }

func (t *sshTransport) OpenFilesystem(ctx context.Context) (Filesystem, error) {
	return t.openFilesystem(ctx)
}

func (t *sshTransport) openFilesystem(ctx context.Context) (sshFilesystem, error) {
	if err := ctx.Err(); err != nil {
		return sshFilesystem{}, err
	}
	c, err := t.manager.sftpClient(t.id)
	return sshFilesystem{c}, err
}

// sshFileInfo exposes typed POSIX attributes while keeping the filesystem
// independent of the SFTP library's attribute and file-handle types.
type sshFileInfo struct {
	fs.FileInfo
	attrs *POSIXAttrs
}

func (i sshFileInfo) Sys() any { return i.attrs }

func normalizeInfo(fi fs.FileInfo, err error) (fs.FileInfo, error) {
	if err != nil {
		return nil, normalizeFileError(err)
	}
	return sshFileInfo{fi, sftpAttrs(fi)}, nil
}

func (f sshFilesystem) Lstat(p string) (fs.FileInfo, error) {
	return normalizeInfo(f.client.Lstat(p))
}

func (f sshFilesystem) Stat(p string) (fs.FileInfo, error) {
	return normalizeInfo(f.client.Stat(p))
}

func (f sshFilesystem) ReadDir(p string) ([]fs.FileInfo, error) {
	entries, err := f.client.ReadDir(p)
	if err != nil {
		return nil, normalizeFileError(err)
	}
	for i, entry := range entries {
		entries[i] = sshFileInfo{entry, sftpAttrs(entry)}
	}
	return entries, nil
}

func (f sshFilesystem) ReadLink(p string) (string, error) {
	target, err := f.client.ReadLink(p)
	return target, normalizeFileError(err)
}

func (f sshFilesystem) RealPath(p string) (string, error) {
	target, err := f.client.RealPath(p)
	return target, normalizeFileError(err)
}

func (f sshFilesystem) Getwd() (string, error) {
	target, err := f.client.Getwd()
	return target, normalizeFileError(err)
}

type sshFileReader struct{ *sftp.File }

func (f sshFileReader) Stat() (fs.FileInfo, error) { return normalizeInfo(f.File.Stat()) }

func (f sshFilesystem) Open(p string) (FileReader, error) {
	file, err := f.client.Open(p)
	if err != nil {
		return nil, normalizeFileError(err)
	}
	return sshFileReader{file}, nil
}

func (f sshFilesystem) OpenFile(p string, flag int) (FileWriter, error) {
	file, err := f.client.OpenFile(p, flag)
	if err != nil {
		return nil, normalizeFileError(err)
	}
	return sshFileReader{file}, nil
}

func (f sshFilesystem) Mkdir(p string) error { return normalizeFileError(f.client.Mkdir(p)) }

func (f sshFilesystem) Rename(from, to string) error {
	return normalizeFileError(f.client.Rename(from, to))
}

func (f sshFilesystem) Remove(p string) error { return normalizeFileError(f.client.Remove(p)) }

func (f sshFilesystem) Chmod(p string, mode fs.FileMode) error {
	return normalizeFileError(f.client.Chmod(p, mode))
}

func (f sshFilesystem) Chtimes(p string, at, mod time.Time) error {
	return normalizeFileError(f.client.Chtimes(p, at, mod))
}
