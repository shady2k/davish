package panel

import (
	"context"
	"encoding/json"
	"strings"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/fs"
)

func uploadBinding(source conn.TransportSource) binding {
	return binding{2, func(ctx context.Context, args []json.RawMessage) (any, error) {
		var path string
		var data []byte
		if json.Unmarshal(args[0], &path) != nil || json.Unmarshal(args[1], &data) != nil || data == nil {
			return nil, apperr.New(apperr.InvalidInput, "invalid file upload")
		}
		if err := fs.CheckPath(path); err != nil {
			return nil, err
		}
		if strings.Contains(path, "\\") {
			return nil, apperr.New(apperr.InvalidInput, "invalid file upload path")
		}
		files, err := conn.FilesFor(source, panelHostID)
		if err != nil {
			return nil, err
		}
		versioned, ok := files.(conn.VersionedFileOps)
		if !ok {
			return nil, apperr.New(apperr.PlatformUnsupported, "The selected host does not support versioned file uploads.")
		}
		// An empty expected version makes this create-only, including when
		// a file or symlink appears while the launcher waits for approval.
		_, _, err = versioned.Commit(ctx, path, data, "", false)
		return nil, err
	}}
}
