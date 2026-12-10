package panel

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
	fileapp "davish/internal/fs"
)

// This is the editor's bounded request. Large copies need file.transfer
// rather than repeatedly assembling partial contents in memory.
const panelEditLimit = 1 << 20

type panelFiles struct{ bridge *bridge }

func (b *bridge) SFTP() conn.FileOps { return panelFiles{b} }

func (f panelFiles) OpenFilesystem(ctx context.Context) (conn.Filesystem, error) {
	return panelFilesystem{f, ctx}, nil
}

type filePath struct {
	Path string `json:"path"`
}

type fileRename struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type fileMetadata struct {
	Path    string `json:"path"`
	RawMode uint32 `json:"mode"`
	UID     uint32 `json:"uid"`
	GID     uint32 `json:"gid"`
	Bytes   int64  `json:"size"`
	UnixMod int64  `json:"modTime"`
}

func (m fileMetadata) Name() string       { return path.Base(m.Path) }
func (m fileMetadata) Size() int64        { return m.Bytes }
func (m fileMetadata) ModTime() time.Time { return time.Unix(m.UnixMod, 0) }
func (m fileMetadata) IsDir() bool        { return m.ModeBits().IsDir() }
func (m fileMetadata) Sys() any {
	return &conn.POSIXAttrs{Mode: m.RawMode, UID: m.UID, GID: m.GID}
}
func (m fileMetadata) Mode() fs.FileMode { return m.ModeBits() }
func (m fileMetadata) ModeBits() fs.FileMode {
	mode := fs.FileMode(m.RawMode & 0o777)
	switch m.RawMode & 0o170000 {
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	case 0o100000:
	default:
		mode |= fs.ModeIrregular
	}
	return mode
}

func (m fileMetadata) info(version string) conn.FileInfo {
	return conn.FileInfo{
		Path: m.Path, Name: m.Name(), Mode: m.ModeBits(),
		Version: conn.FileVersion{ModTime: m.UnixMod, Size: m.Bytes, Content: version},
		POSIX:   &conn.POSIXAttrs{Mode: m.RawMode, UID: m.UID, GID: m.GID},
	}
}

type fileListEntry struct {
	fileMetadata
	Target      string `json:"linkTarget"`
	TargetIsDir bool   `json:"targetIsDir"`
}

func (e *fileListEntry) UnmarshalJSON(data []byte) error {
	type entry fileListEntry
	if !decodeFrame(data, (*entry)(e), "path", "mode", "uid", "gid", "size", "modTime", "linkTarget", "targetIsDir") {
		return apperr.New(apperr.CmdFailed, "invalid file list entry from the panel bridge")
	}
	return nil
}

func (e fileListEntry) LinkDestination() (string, bool) {
	return e.Target, e.TargetIsDir
}

func fileCall[T any](ctx context.Context, b *bridge, operation string, args any) (T, error) {
	var value T
	err := b.request(ctx, execRequest{Op: operation, Args: args}, func(frame []byte, id uint32) error {
		var reply struct {
			Op    string
			ID    uint32
			Value T
		}
		if decodeFrame(frame, &reply, "op", "id", "value") && reply.Op == operation && reply.ID == id {
			value = reply.Value
			return nil
		}
		var refusal struct {
			Op    string
			ID    uint32
			Error string
		}
		if decodeFrame(frame, &refusal, "op", "id", "error") && refusal.Op == operation && refusal.ID == id {
			if refusal.Error == "version_conflict" && operation == "file.write" {
				return apperr.New(apperr.FSChanged, "the file changed on the host since it was read")
			}
			switch refusal.Error {
			case "not_found":
				return os.ErrNotExist
			case "already_exists":
				return apperr.New(apperr.FSExists, "path already exists")
			case "permission_denied":
				return os.ErrPermission
			}
			if err := operationError(refusal.Error); err != nil {
				return err
			}
		}
		b.cancel()
		return apperr.New(apperr.CmdFailed, "invalid file reply from the panel bridge")
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return value, nil
}

func (f panelFiles) Stat(ctx context.Context, path string) (conn.FileInfo, error) {
	meta, err := fileCall[fileMetadata](ctx, f.bridge, "file.stat", filePath{path})
	return meta.info(""), err
}

func (f panelFiles) List(ctx context.Context, path string) ([]conn.FileInfo, error) {
	entries, err := fileCall[[]fileListEntry](ctx, f.bridge, "file.list", filePath{path})
	if err != nil {
		return nil, err
	}
	infos := make([]conn.FileInfo, len(entries))
	for i, m := range entries {
		infos[i] = m.info("")
		infos[i].LinkTarget = m.Target
	}
	return infos, nil
}

func (f panelFiles) Read(ctx context.Context, path string, opts conn.ReadOptions) (conn.ReadResult, error) {
	offset, length := int64(0), int64(panelEditLimit)
	if opts.Range != nil {
		offset, length = opts.Range.Offset, min(opts.Range.Length, length)
	}
	reply, err := fileCall[struct {
		File    fileMetadata `json:"file"`
		Version string       `json:"version"`
		Data    []byte       `json:"data"`
	}](ctx, f.bridge, "file.read", struct {
		filePath
		Offset int64 `json:"offset"`
		Length int64 `json:"length"`
	}{filePath{path}, offset, length})
	if err != nil {
		return conn.ReadResult{}, err
	}
	if reply.File.Bytes > panelEditLimit && (opts.Range == nil || opts.Range.Length > panelEditLimit) {
		return conn.ReadResult{}, apperr.New(apperr.FSTooLarge, "the file exceeds the panel editor's size limit")
	}
	if reply.Version == "" || reply.Data == nil || int64(len(reply.Data)) != min(length, max(0, reply.File.Bytes-offset)) {
		return conn.ReadResult{}, apperr.New(apperr.CmdFailed, "incomplete versioned file read")
	}
	return conn.ReadResult{Info: reply.File.info(reply.Version), Data: reply.Data}, nil
}

func (panelFiles) Write(context.Context, string, []byte, conn.FileVersion) (conn.FileInfo, error) {
	return conn.FileInfo{}, conn.ErrUnsupported
}

func (f panelFiles) Commit(ctx context.Context, path string, data []byte, expected string, backup bool) (conn.FileInfo, string, error) {
	if len(data) > panelEditLimit {
		return conn.FileInfo{}, "", apperr.New(apperr.FSTooLarge, "the file exceeds the panel editor's size limit")
	}
	if len(expected) > 256 {
		return conn.FileInfo{}, "", apperr.New(apperr.InvalidInput, "invalid file version")
	}
	reply, err := fileCall[struct {
		File    fileMetadata `json:"file"`
		Version string       `json:"version"`
		Backup  string       `json:"backup"`
	}](ctx, f.bridge, "file.write", struct {
		filePath
		Data   []byte `json:"data"`
		Expect string `json:"expect"`
		Backup bool   `json:"backup"`
	}{filePath{path}, data, expected, backup})
	if err != nil {
		return conn.FileInfo{}, "", err
	}
	if reply.Version == "" {
		return conn.FileInfo{}, "", apperr.New(apperr.CmdFailed, "the host did not return the saved file version")
	}
	return reply.File.info(reply.Version), reply.Backup, nil
}

func (f panelFiles) CheckWritable(ctx context.Context, path string) (bool, error) {
	return fileCall[bool](ctx, f.bridge, "file.access", filePath{path})
}

type panelFilesystem struct {
	files panelFiles
	ctx   context.Context
}

func (f panelFilesystem) Getwd() (string, error) {
	return fileCall[string](f.ctx, f.files.bridge, "file.home", struct{}{})
}

func (f panelFilesystem) Lstat(path string) (fs.FileInfo, error) {
	return fileCall[fileMetadata](f.ctx, f.files.bridge, "file.lstat", filePath{path})
}

func (f panelFilesystem) Stat(path string) (fs.FileInfo, error) {
	return fileCall[fileMetadata](f.ctx, f.files.bridge, "file.stat", filePath{path})
}

func (f panelFilesystem) ReadLink(path string) (string, error) {
	return fileCall[string](f.ctx, f.files.bridge, "file.readlink", filePath{path})
}

func (f panelFilesystem) ReadDir(path string) ([]fs.FileInfo, error) {
	entries, err := fileCall[[]fileListEntry](f.ctx, f.files.bridge, "file.list", filePath{path})
	if err != nil {
		return nil, err
	}
	infos := make([]fs.FileInfo, len(entries))
	for i, m := range entries {
		infos[i] = m
	}
	return infos, nil
}

func (f panelFilesystem) Mkdir(path string) error {
	ok, err := fileCall[bool](f.ctx, f.files.bridge, "file.mkdir", filePath{path})
	return fileEffectResult(ok, err)
}

func (f panelFilesystem) Rename(from, to string) error {
	ok, err := fileCall[bool](f.ctx, f.files.bridge, "file.rename", fileRename{from, to})
	return fileEffectResult(ok, err)
}

func fileEffectResult(ok bool, err error) error {
	if err != nil {
		return err
	}
	if !ok {
		return apperr.New(apperr.CmdFailed, "the panel bridge did not confirm the file change")
	}
	return nil
}

// Replacement, backup and mode changes belong to the versioned commit.
func (panelFilesystem) RealPath(string) (string, error) { return "", conn.ErrUnsupported }

func (panelFilesystem) Open(string) (conn.FileReader, error) { return nil, conn.ErrUnsupported }

func (panelFilesystem) OpenFile(string, int) (conn.FileWriter, error) {
	return nil, conn.ErrUnsupported
}
func (panelFilesystem) Remove(string) error                        { return conn.ErrUnsupported }
func (panelFilesystem) Chmod(string, fs.FileMode) error            { return conn.ErrUnsupported }
func (panelFilesystem) Chtimes(string, time.Time, time.Time) error { return conn.ErrUnsupported }
func (panelFilesystem) ResolveReplacement(string) (string, fs.FileInfo, error) {
	return "", nil, conn.ErrUnsupported
}

func (panelFilesystem) Replace(context.Context, string, []byte) (conn.FileInfo, error) {
	return conn.FileInfo{}, conn.ErrUnsupported
}

func mountFiles(p *panel, source conn.TransportSource) {
	service := fileapp.New(source, nil, slog.Default())
	host := panelHostID
	p.bindings = map[string]binding{
		"FilesHome": stringBinding(0, func(ctx context.Context, _ []string) (any, error) {
			return service.Home(ctx, host)
		}),
		"FilesList": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.List(ctx, host, args[0])
		}),
		"FilesStat": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.Stat(ctx, host, args[0])
		}),
		"FilesRead": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.Read(ctx, host, args[0])
		}),
		"FilesAccess": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.Access(ctx, host, args[0])
		}),
		"FilesCreate": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return nil, service.Create(ctx, host, args[0])
		}),
		"FilesMkdir": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return nil, service.Mkdir(ctx, host, args[0])
		}),
		"FilesRename": stringBinding(2, func(ctx context.Context, args []string) (any, error) {
			return nil, service.Rename(ctx, host, args[0], args[1])
		}),
		"FilesSave": {1, func(ctx context.Context, args []json.RawMessage) (any, error) {
			var save struct {
				filePath
				Data    []byte `json:"data"`
				Version string `json:"version"`
				Backup  bool   `json:"backup"`
			}
			if !decodeFrame(args[0], &save, "path", "data", "version", "backup") {
				return nil, apperr.New(apperr.InvalidInput, "invalid editor save")
			}
			return service.Save(ctx, host, save.Path, save.Data, fileapp.SaveOptions{
				Expect: &fileapp.Expect{Version: save.Version}, Backup: save.Backup,
			})
		}},
	}
}
