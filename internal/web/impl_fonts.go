package web

import (
	"embed"
	"net/http"
)

// The two brand typefaces travel inside the binary, so the dashboard looks the
// same on a laptop with no internet as it does on atrui.tech. Both are open
// fonts (see fonts/LICENSE.txt).
//
//go:embed fonts/inter-latin.woff2 fonts/jetbrains-mono-latin.woff2 fonts/LICENSE.txt
var brandFonts embed.FS

// serveFont answers GET /fonts/{file} for the embedded files only.
func serveFont(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	data, err := brandFonts.ReadFile("fonts/" + name)
	if err != nil || name == "" {
		http.NotFound(w, r)
		return
	}
	if name == "LICENSE.txt" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "font/woff2")
	}
	// The files never change for a given build, so browsers may keep them.
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(data)
}
