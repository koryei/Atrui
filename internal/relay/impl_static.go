package relay

import (
	"embed"
	"mime"
	"net/http"
	"path"
	"strings"
)

// The logo, icons, fonts, share image and web manifest the home page uses.
// They are the same files the landing page (site/) and the Cloudflare Worker
// (relay-worker/public) use, so every Atrui address looks like Atrui. A test
// fails if a copy drifts from site/.
//
//go:embed static
var staticFiles embed.FS

// contentTypes covers the few file types mime does not know on every system.
var contentTypes = map[string]string{
	".woff2":       "font/woff2",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
}

// serveStatic answers /assets/<file>, /fonts/<file> and the two files browsers
// ask for by name, /site.webmanifest and /favicon.ico.
func (s *server) serveStatic(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := name
		if file == "" { // /assets/{file} and /fonts/{file}: one name, never a path
			file = strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		}
		data, err := staticFiles.ReadFile("static/" + file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ext := path.Ext(file)
		kind := contentTypes[ext]
		if kind == "" {
			kind = mime.TypeByExtension(ext)
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(data)
	}
}
