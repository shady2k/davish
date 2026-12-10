package conn

import (
	"context"
	"errors"
	"io/fs"
)

// Transport performs operations on one selected host.
type Transport interface {
	Exec(context.Context, ExecRequest) (ExecResult, error)
	SFTP() FileOps
}

// TransportSource resolves operations for a selected server.
type TransportSource interface {
	Transport(serverID string) Transport
}

// TransportFor selects the transport for a server known to the caller.
type TransportFor func(serverID string) Transport

// Transport selects the server using the wrapped function.
func (f TransportFor) Transport(id string) Transport { return f(id) }

// ExecRequest supplies one typed Action for the bound host, or one of Argv
// and Line for standalone command execution.
type ExecRequest struct {
	Action ExecAction
	Argv   []string
	Line   string
	Stdin  []byte
}

// ExecResult is returned only for a complete command response. A nonzero
// exit status is still a complete response.
type ExecResult struct {
	Stdout, Stderr []byte
	Exit           int
}

var (
	// ErrUnsupported marks a capability the transport does not provide.
	ErrUnsupported = errors.New("transport operation unsupported")
	// ErrTruncated marks a response that exceeded the operation limit.
	ErrTruncated = errors.New("transport output exceeds limit")
)

// FileOps is the buffered file capability. A transport without it returns
// nil from SFTP. Cancellation does not roll back writes already committed.
type FileOps interface {
	Stat(ctx context.Context, path string) (FileInfo, error)
	List(ctx context.Context, dir string) ([]FileInfo, error)
	Read(ctx context.Context, path string, options ReadOptions) (ReadResult, error)
	Write(ctx context.Context, path string, data []byte, expect FileVersion) (FileInfo, error)
}

// FileVersion is the size and modification time observed together.
type FileVersion struct {
	ModTime int64
	Size    int64
	// Content is an opaque host-issued version of the bytes observed.
	Content string
}

// VersionedFileOps commits against the provider that returned the content
// version. An empty expected version requires an absent destination.
type VersionedFileOps interface {
	Commit(ctx context.Context, path string, data []byte, expected string, backup bool) (info FileInfo, backupPath string, err error)
	CheckWritable(context.Context, string) (bool, error)
}

// FileInfo describes the path without exposing the transport client.
type FileInfo struct {
	Path, Name, LinkTarget string
	Mode                   fs.FileMode
	Version                FileVersion
	POSIX                  *POSIXAttrs
}

// ByteRange selects at most Length bytes from Offset. A nil range reads the
// whole file, subject to the provider's size limit.
type ByteRange struct{ Offset, Length int64 }

// POSIXAttrs carries the host's raw mode and owner when available.
type POSIXAttrs struct{ Mode, UID, GID uint32 }

// ReadOptions describes a buffered read. Metadata requests attributes from the
// opened file, and RegularOnly rejects devices and directories before opening.
type ReadOptions struct {
	Range       *ByteRange
	Metadata    bool
	RegularOnly bool
}

// FilesFor returns the selected host's file capability.
func FilesFor(source TransportSource, id string) (FileOps, error) {
	if source != nil {
		if transport := source.Transport(id); transport != nil {
			if ops := transport.SFTP(); ops != nil {
				return ops, nil
			}
		}
	}
	return nil, ErrUnsupported
}

// ReadResult carries data and attributes from the same open file.
type ReadResult struct {
	Info FileInfo
	Data []byte
}
