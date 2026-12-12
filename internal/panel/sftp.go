package panel

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"path"
	"time"

	"github.com/pkg/sftp"
)

// SFTP opens a read-only view over file.* without starting a listener.
func (b *Bridge) SFTP(ctx context.Context) (*sftp.Client, error) {
	home, err := b.FilesHome(ctx)
	if err != nil {
		return nil, err
	}
	return newSFTP(ctx, b, home)
}

func newSFTP(ctx context.Context, bridge *Bridge, home string) (*sftp.Client, error) {
	local, remote := net.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = local.Close() })
	handlers := readOnlySFTP{bridge: bridge, ctx: ctx}
	server := sftp.NewRequestServer(remote, sftp.Handlers{
		FileGet: handlers, FilePut: handlers, FileCmd: handlers, FileList: handlers,
	}, sftp.WithStartDirectory(home))
	go func() {
		defer stop()
		defer func() { _ = remote.Close() }()
		_ = server.Serve()
	}()
	client, err := sftp.NewClientPipe(local, local)
	if err != nil {
		_ = local.Close()
	}
	return client, err
}

type readOnlySFTP struct {
	bridge *Bridge
	ctx    context.Context
}

func (s readOnlySFTP) Fileread(req *sftp.Request) (io.ReaderAt, error) {
	flags := req.Pflags()
	if flags.Write || flags.Creat || flags.Trunc || flags.Append || flags.Excl {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	info, err := s.bridge.FilesStat(req.Context(), req.Filepath)
	if err != nil {
		return nil, sftpError(err)
	}
	if !(sftpInfo{info}).Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return sftpFile{s.bridge, req.Context(), req.Filepath}, nil
}

func (readOnlySFTP) Filewrite(*sftp.Request) (io.WriterAt, error) {
	return nil, sftp.ErrSSHFxPermissionDenied
}

func (readOnlySFTP) OpenFile(*sftp.Request) (sftp.WriterAtReaderAt, error) {
	return nil, sftp.ErrSSHFxPermissionDenied
}

func (readOnlySFTP) Filecmd(*sftp.Request) error { return sftp.ErrSSHFxPermissionDenied }

func (s readOnlySFTP) Filelist(req *sftp.Request) (sftp.ListerAt, error) {
	switch req.Method {
	case "List":
		entries, err := s.bridge.FilesList(req.Context(), req.Filepath)
		if err != nil {
			return nil, sftpError(err)
		}
		result := make(infoList, 0, len(entries))
		for _, entry := range entries {
			result = append(result, sftpInfo{entry.FileMetadata})
		}
		return result, nil
	case "Stat":
		return s.stat(req, "file.stat")
	default:
		return nil, sftp.ErrSSHFxPermissionDenied
	}
}

func (s readOnlySFTP) Lstat(req *sftp.Request) (sftp.ListerAt, error) {
	return s.stat(req, "file.lstat")
}

func (s readOnlySFTP) stat(req *sftp.Request, op string) (sftp.ListerAt, error) {
	info, err := s.bridge.fileStat(req.Context(), op, req.Filepath)
	if err != nil {
		return nil, sftpError(err)
	}
	return infoList{sftpInfo{info}}, nil
}

func (s readOnlySFTP) Readlink(name string) (string, error) {
	if err := checkPath(name); err != nil {
		return "", err
	}
	target, err := fileCall[string](s.ctx, s.bridge, "file.readlink", filePath{name})
	return target, sftpError(err)
}

type sftpFile struct {
	bridge *Bridge
	ctx    context.Context
	name   string
}

func (f sftpFile) ReadAt(dst []byte, off int64) (int, error) {
	total := 0
	for total < len(dst) {
		length := min(maxFileBytes, len(dst)-total)
		reply, err := f.bridge.readRange(f.ctx, f.name, off+int64(total), int64(length))
		if err != nil {
			return total, sftpError(err)
		}
		n := copy(dst[total:total+length], reply.Data)
		total += n
		if n < length {
			return total, io.EOF
		}
	}
	return total, nil
}

func sftpError(err error) error {
	var failure Failure
	if errors.As(err, &failure) {
		switch failure {
		case "not_found":
			return fs.ErrNotExist
		case "permission_denied", "policy_denied":
			return sftp.ErrSSHFxPermissionDenied
		case "already_exists":
			return fs.ErrExist
		}
	}
	return err
}

type infoList []fs.FileInfo

func (l infoList) ListAt(dst []fs.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(dst, l[offset:])
	if n < len(dst) {
		return n, io.EOF
	}
	return n, nil
}

type sftpInfo struct{ metadata FileMetadata }

func (i sftpInfo) Name() string       { return path.Base(i.metadata.Path) }
func (i sftpInfo) Size() int64        { return i.metadata.Size }
func (i sftpInfo) ModTime() time.Time { return time.Unix(i.metadata.ModTime, 0) }
func (i sftpInfo) IsDir() bool        { return i.Mode().IsDir() }
func (i sftpInfo) Sys() any           { return &sftp.FileStat{UID: i.metadata.UID, GID: i.metadata.GID} }

func (i sftpInfo) Mode() fs.FileMode {
	mode := fs.FileMode(i.metadata.Mode & 0o777)
	switch i.metadata.Mode & 0o170000 {
	case 0o100000:
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	default:
		mode |= fs.ModeIrregular
	}
	return mode
}
