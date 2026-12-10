package conn

import (
	"context"
	"io"
	"io/fs"
	"os"
	"time"
)

// Filesystem provides the operations needed by the standalone file editor
// for creating entries, inspecting links and making metadata-preserving backups.
type Filesystem interface {
	Lstat(string) (fs.FileInfo, error)
	Stat(string) (fs.FileInfo, error)
	// An entry with LinkDestination() (target string, isDir bool) carries
	// the provider's link resolution with the listing.
	ReadDir(string) ([]fs.FileInfo, error)
	ReadLink(string) (string, error)
	RealPath(string) (string, error)
	Getwd() (string, error)
	Open(string) (FileReader, error)
	OpenFile(string, int) (FileWriter, error)
	Mkdir(string) error
	// Rename must atomically refuse to replace an existing destination.
	Rename(string, string) error
	Remove(string) error
	Chmod(string, fs.FileMode) error
	Chtimes(string, time.Time, time.Time) error
	ResolveReplacement(string) (string, fs.FileInfo, error)
	Replace(context.Context, string, []byte) (FileInfo, error)
}

// FileReader is an open file used to preserve attributes when copying a backup.
type FileReader interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}

// FileWriter is an open file whose metadata can be set before it is closed.
type FileWriter interface {
	io.WriteCloser
	Stat() (os.FileInfo, error)
	Chmod(fs.FileMode) error
}

// OpenFilesystem obtains the optional editor capability from the selected
// FileOps. A provider can expose buffered reads and writes without it.
func OpenFilesystem(ctx context.Context, files FileOps) (Filesystem, error) {
	if provider, ok := files.(interface {
		OpenFilesystem(context.Context) (Filesystem, error)
	}); ok {
		return provider.OpenFilesystem(ctx)
	}
	return nil, ErrUnsupported
}
