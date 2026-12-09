package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"sync"
)

// staticFS is the embedded static folder, served at /static/.
var staticFS, _ = fs.Sub(staticFiles, "static")

var assetVersions sync.Map // path -> "?v=" + short hash of the file

// staticURL gives the URL of a static file with a hash of its contents in it, so
// a browser or Cloudflare that kept an old copy fetches the new one as soon
// as the file changes. Pages link stylesheets and scripts through it.
func staticURL(path string) string {
	if v, ok := assetVersions.Load(path); ok {
		return "/static/" + path + v.(string)
	}
	b, err := fs.ReadFile(staticFS, path)
	if err != nil {
		return "/static/" + path
	}
	sum := sha256.Sum256(b)
	v := "?v=" + hex.EncodeToString(sum[:6])
	assetVersions.Store(path, v)
	return "/static/" + path + v
}

// serveStatic serves the static folder. A URL from staticURL never changes its
// contents, so it may be kept for a year. Anything else, such as pictures,
// is kept for an hour.
func serveStatic() http.Handler {
	files := http.StripPrefix("/static/", http.FileServerFS(staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("v") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		files.ServeHTTP(w, r)
	})
}
