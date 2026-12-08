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

// FileWriter is the standalone application's existing version-checked save operation.
type FileWriter func(ctx context.Context, serverID, path string, data []byte, expect FileVersion) (FileInfo, error)

type sshTransport struct {
	manager *Manager
	id      string
	write   FileWriter
}

// Transport binds operations to a server in the manager.
func (m *Manager) Transport(id string) Transport {
	return m.TransportWithWriter(id, nil)
}

// TransportWithWriter uses the same save operation as the standalone editor.
func (m *Manager) TransportWithWriter(id string, write FileWriter) Transport {
	return &sshTransport{manager: m, id: id, write: write}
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

func (t *sshTransport) Read(ctx context.Context, path string, span *ByteRange) (ReadResult, error) {
	const maxFile = 16 << 20
	var offset, length int64 = 0, maxFile + 1
	if span != nil {
		if span.Offset < 0 || span.Length < 0 || span.Length > maxFile || span.Offset > (1<<63-1)-span.Length {
			return ReadResult{}, apperr.New(apperr.InvalidInput, "invalid file range")
		}
		offset, length = span.Offset, span.Length
	}
	return fileCall(ctx, t, func(client *sftp.Client) (ReadResult, error) {
		f, err := client.Open(path)
		if err != nil {
			return ReadResult{}, err
		}
		defer f.Close() //nolint:errcheck // read only
		fi, err := f.Stat()
		if err != nil {
			return ReadResult{}, err
		}
		data, err := io.ReadAll(io.NewSectionReader(f, offset, length))
		if err != nil {
			return ReadResult{}, err
		}
		if len(data) > maxFile {
			return ReadResult{}, ErrTruncated
		}
		return ReadResult{Info: fileInfo(path, fi), Data: data}, nil
	})
}

func (t *sshTransport) Write(ctx context.Context, path string, data []byte, expect FileVersion) (FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return FileInfo{}, err
	}
	if t.write == nil {
		return FileInfo{}, ErrUnsupported
	}
	return t.write(ctx, t.id, path, data, expect)
}

func fileInfo(path string, fi fs.FileInfo) FileInfo {
	return FileInfo{
		Path: path, Name: fi.Name(), Mode: fi.Mode(),
		Version: FileVersion{ModTime: fi.ModTime().Unix(), Size: fi.Size()},
	}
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
		client, err := t.manager.SFTP(t.id)
		if err != nil {
			done <- result{err: err}
			return
		}
		if err := ctx.Err(); err != nil {
			done <- result{err: err}
			return
		}
		value, err := run(client)
		switch {
		case errors.Is(err, fs.ErrPermission):
			err = apperr.Wrap(apperr.FSPermissionDenied, "file access denied", err)
		case sftpCode(err, sftp.ErrSSHFxConnectionLost), sftpCode(err, sftp.ErrSSHFxNoConnection), errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe):
			err = apperr.Wrap(apperr.ConnNotConnected, "file connection lost", err)
		case sftpCode(err, sftp.ErrSSHFxOpUnsupported):
			err = ErrUnsupported
		}
		done <- result{value, err}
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
