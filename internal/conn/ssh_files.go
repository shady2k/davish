package conn

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"

	"github.com/pkg/sftp"

	"davish/internal/apperr"
)

type sshTransport struct {
	manager *Manager
	id      string
}

// Transport binds operations to a server in the manager.
func (m *Manager) Transport(id string) Transport {
	return &sshTransport{manager: m, id: id}
}

func (t *sshTransport) SFTP() FileOps { return t }

func (t *sshTransport) Stat(ctx context.Context, path string) (FileInfo, error) {
	return fileCall(ctx, t, func(client *sftp.Client) (FileInfo, error) {
		if path == "." {
			var err error
			path, err = client.Getwd()
			if err != nil {
				return FileInfo{}, err
			}
		}
		fi, err := client.Lstat(path)
		if err != nil {
			return FileInfo{}, err
		}
		info := fileInfo(path, fi)
		if fi.Mode()&fs.ModeSymlink != 0 {
			info.LinkTarget, err = client.ReadLink(path)
		}
		return info, err
	})
}

func (t *sshTransport) List(ctx context.Context, dir string) ([]FileInfo, error) {
	return fileCall(ctx, t, func(client *sftp.Client) ([]FileInfo, error) {
		entries, err := client.ReadDirContext(ctx, dir)
		if err != nil {
			return nil, err
		}
		out := make([]FileInfo, 0, len(entries))
		for _, entry := range entries {
			out = append(out, fileInfo(path.Join(dir, entry.Name()), entry))
		}
		return out, nil
	})
}

func (t *sshTransport) Read(ctx context.Context, path string, opts ReadOptions) (ReadResult, error) {
	const maxFile = 16 << 20
	var offset, length int64 = 0, maxFile + 1
	if span := opts.Range; span != nil {
		if span.Offset < 0 || span.Length < 0 || span.Length > maxFile || span.Offset > (1<<63-1)-span.Length {
			return ReadResult{}, apperr.New(apperr.InvalidInput, "invalid file range")
		}
		offset, length = span.Offset, span.Length
	}
	return fileCall(ctx, t, func(client *sftp.Client) (ReadResult, error) {
		if opts.RegularOnly {
			fi, err := client.Stat(path)
			if err != nil {
				return ReadResult{}, err
			}
			if !fi.Mode().IsRegular() {
				return ReadResult{}, fs.ErrInvalid
			}
		}
		f, err := client.Open(path)
		if err != nil {
			return ReadResult{}, err
		}
		defer f.Close() //nolint:errcheck // read only
		var info FileInfo
		if opts.Metadata {
			fi, err := f.Stat()
			if err != nil {
				return ReadResult{}, err
			}
			if fi.IsDir() {
				return ReadResult{}, apperr.New(apperr.InvalidInput, "path is a directory")
			}
			info = fileInfo(path, fi)
		}
		data, err := io.ReadAll(io.NewSectionReader(f, offset, length))
		if err != nil {
			return ReadResult{}, err
		}
		if len(data) > maxFile {
			return ReadResult{}, ErrTruncated
		}
		return ReadResult{Info: info, Data: data}, nil
	})
}

func (t *sshTransport) Write(ctx context.Context, path string, data []byte, expect FileVersion) (FileInfo, error) {
	f, err := t.openFilesystem(ctx)
	if err != nil {
		return FileInfo{}, err
	}
	return f.replace(ctx, path, data, &expect)
}

func fileInfo(path string, fi fs.FileInfo) FileInfo {
	return FileInfo{
		Path: path, Name: fi.Name(), Mode: fi.Mode(),
		Version: FileVersion{ModTime: fi.ModTime().Unix(), Size: fi.Size()},
		POSIX:   sftpAttrs(fi),
	}
}

func sftpAttrs(fi fs.FileInfo) *POSIXAttrs {
	if st, ok := fi.Sys().(*sftp.FileStat); ok && st != nil {
		return &POSIXAttrs{Mode: st.Mode, UID: st.UID, GID: st.GID}
	}
	return nil
}

// The shared SFTP client belongs to the manager. Cancellation returns to the
// caller without closing that client or impacting other operations.
func fileCall[T any](ctx context.Context, t *sshTransport, run func(*sftp.Client) (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	done := make(chan result, 1)
	go func() {
		client, err := t.manager.sftpClient(t.id)
		if err != nil {
			done <- result{err: err}
			return
		}
		if err := ctx.Err(); err != nil {
			done <- result{err: err}
			return
		}
		value, err := run(client)
		done <- result{value, normalizeFileError(err)}
	}()
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case r := <-done:
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		return r.value, r.err
	}
}

func sftpCode(err error, code error) bool {
	var status *sftp.StatusError
	return errors.Is(err, code) || (errors.As(err, &status) && errors.Is(status.FxCode(), code))
}

func normalizeFileError(err error) error {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return apperr.Wrap(apperr.FSPermissionDenied, "file access denied", err)
	case sftpCode(err, sftp.ErrSSHFxConnectionLost), sftpCode(err, sftp.ErrSSHFxNoConnection), errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe):
		return apperr.Wrap(apperr.ConnNotConnected, "file connection lost", err)
	case sftpCode(err, sftp.ErrSSHFxOpUnsupported):
		return ErrUnsupported
	default:
		return err
	}
}
