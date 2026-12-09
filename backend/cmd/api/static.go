package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// staticDir is the folder holding the built React app (site/). When STATIC_DIR is set the API serves it
// itself, so one container answers both the pages and /api on the same origin (what DevHub deploys).
func staticDir() string { return strings.TrimSpace(os.Getenv("STATIC_DIR")) }

// spaHandler serves files from dir and falls back to index.html for app routes such as /i/<id>,
// /publications and /products. Unknown /api paths get a JSON 404 and missing assets a plain 404, never index.html.
func (a *app) spaHandler(dir string) http.HandlerFunc {
	index := filepath.Join(dir, "index.html")
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, r, http.StatusNotFound, "not_found", "No such endpoint")
			return
		}
		clean := filepath.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
		if full := filepath.Join(dir, filepath.FromSlash(clean)); clean != "/" {
			if info, err := os.Stat(full); err == nil && !info.IsDir() {
				if strings.HasPrefix(clean, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFile(w, r, full)
				return
			}
			if filepath.Ext(clean) != "" {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, index)
	}
}
