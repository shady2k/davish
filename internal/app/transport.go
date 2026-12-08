package app

import (
	"context"
	iofs "io/fs"

	"davish/internal/conn"
	"davish/internal/fs"
)

// transportFor composes the live connection with the editor's versioned writer.
func (a *App) transportFor(id string) conn.Transport {
	return a.conns.TransportWithWriter(id, a.writeFile)
}

func (a *App) writeFile(ctx context.Context, serverID, path string, data []byte, expect conn.FileVersion) (conn.FileInfo, error) {
	saved, err := a.files.Save(ctx, serverID, path, data, fs.SaveOptions{Expect: &fs.Expect{
		ModTime: expect.ModTime, Size: expect.Size,
	}})
	if err != nil {
		return conn.FileInfo{}, err
	}
	entry := saved.Entry
	return conn.FileInfo{
		Path: entry.Path, Name: entry.Name, Mode: iofs.FileMode(entry.Perm & 0o777),
		Version: conn.FileVersion{ModTime: entry.ModTime, Size: entry.Size},
	}, nil
}
