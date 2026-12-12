//go:build panel

// Package frontend provides the Server Panel web assets.
package frontend

import (
	"embed"
	"io/fs"
)

//go:embed all:dist/panel
var panelAssets embed.FS

// PanelAssets returns the filesystem rooted at the panel entry page.
func PanelAssets() (fs.FS, error) {
	return fs.Sub(panelAssets, "dist/panel")
}
