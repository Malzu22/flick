// Package web holds the Flick interface shared by every app.
package web

import (
	"embed"
	"io/fs"
)

//go:embed ui
var files embed.FS

// FS returns the interface files.
func FS() fs.FS {
	sub, _ := fs.Sub(files, "ui")
	return sub
}
