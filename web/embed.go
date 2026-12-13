// Package web holds the browser UI (React + TypeScript, in src/) and embeds
// its built files into the Go binary, so cartograph-server is one file with
// nothing else to install.
//
// The built files in dist/ are committed, so "go build" works without
// Node.js. After changing src/, rebuild them:
//
//	cd web && npm ci && npm run build
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var dist embed.FS

// Handler serves the UI.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // only if the embed directive above is wrong
	}
	return http.FileServer(http.FS(sub))
}
