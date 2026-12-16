// Package webui embeds the built web UI so the aipm binary is self-contained.
//
// `make web` builds the React app and copies it into dist/. Without a build, dist/ only
// holds a placeholder and the server shows a short "UI not built" page instead.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built UI, or nil when the binary was built without it.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
