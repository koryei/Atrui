package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The app's modules are baked into the binary, so the dashboard needs no
// network beyond the daemon and no build step: what ships is what a browser
// reads.
//
//go:embed static
var staticFS embed.FS

// serveStatic answers GET /static/{path...} from the embedded modules.
//
// Every file is served with no-cache and an ETag: the names are not hashed (no
// bundler runs), so a year-long immutable cache would serve stale code after
// an upgrade. The ETag makes the repeat request cheap instead.
func serveStatic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	// ValidPath is the traversal check: it refuses "..", absolute paths and
	// backslashes before anything touches the embedded filesystem.
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", staticContentType(name))
	w.Write(data)
}

// staticContentType names the type of a module by its extension. The set is
// small and fixed, so it is written down rather than sniffed.
func staticContentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".json":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}
