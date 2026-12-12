//go:build !panel

// Package frontend provides the Server Panel web assets.
package frontend

import (
	"errors"
	"io/fs"
)

// PanelAssets reports that the Server Panel frontend was not embedded.
func PanelAssets() (fs.FS, error) {
	return nil, errors.New("build davish-panel with scripts/panel-build.sh to embed the frontend")
}
