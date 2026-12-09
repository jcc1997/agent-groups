// Package webdist embeds the production frontend build (web/dist) into the hub
// binary so a single binary serves the UI without Vite (D1 §2, ADR-0001).
//
// The files/ directory is populated by `make web` (copy of web/dist). The
// committed .gitkeep keeps `go build ./...`/`go test ./...` working on a clean
// checkout before the frontend has been built; the hub then serves a friendly
// "run make web" hint instead of the SPA.
package webdist

import (
	"embed"
	"io/fs"
)

//go:embed all:files
var embedded embed.FS

// FS returns the embedded web build rooted at its index.html.
func FS() (fs.FS, error) {
	return fs.Sub(embedded, "files")
}
