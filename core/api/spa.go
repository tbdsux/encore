package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// SPA serves the static files of a single-page app from fsys. Paths without a file extension
// that match no file get index.html, so client-side routes load the app. Paths under /api/ and
// /ws/ are never the app's: they get a 404 problem, not HTML, so API clients and the service
// worker see a real error.
func SPA(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if isBackend(p) {
			notFound(w, r)
			return
		}
		name := strings.TrimPrefix(p, "/")
		if path.Ext(name) == "" {
			// Directories too, so no file listing is ever served.
			if fi, err := fs.Stat(fsys, name); err != nil || fi.IsDir() {
				http.ServeFileFS(w, r, fsys, "index.html")
				return
			}
		}
		if strings.HasPrefix(name, "assets/") {
			// Vite names these files by content hash.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

func isBackend(p string) bool {
	for _, prefix := range []string{"/api", "/ws"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}
