// Package ui serves the Sutra console (built from web/) at BasePath (/sutra-con/).
// `make web` builds web/ and copies web/dist here; the Docker build does the same.
// Without a build, dist/placeholder.html is served.
package ui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// BasePath is where the console lives. It must match `base` in web/vite.config.ts.
// The console calls the API at BasePath + "/api/v1", so one path prefix
// (e.g. https://workflow.example.org/sutra-con/) is enough to reach both.
const BasePath = "/sutra-con"

//go:embed all:dist
var dist embed.FS

// Handler serves static files under BasePath/ and falls back to index.html for app routes.
//
// A missing file that looks like a file (under assets/, or with an extension such as
// .js or .css) gets a 404, not index.html. During a rolling deploy a browser can load
// the new index.html from a new pod and then ask an old pod for a new asset; a 404
// fails cleanly (a refresh fixes it), while index.html served as JavaScript breaks
// the page in a confusing way.
func Handler() http.Handler {
	root, _ := fs.Sub(dist, "dist")
	files := http.FileServer(http.FS(root))
	return http.StripPrefix(BasePath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		setSecurityHeaders(w)
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p == "" || p == "." {
			p = "index.html"
		}
		if info, err := fs.Stat(root, p); p != "index.html" && (err != nil || info.IsDir()) {
			if looksLikeFile(p) {
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			p = "index.html" // client-side route: let the app handle it
		}
		if _, err := fs.Stat(root, "index.html"); err != nil && p == "index.html" {
			// Console not built into this binary: serve the placeholder page.
			p = "placeholder.html"
		}
		switch {
		case p == "index.html":
			r.URL.Path = "/" // FileServer redirects /index.html to /, so ask for / directly
			w.Header().Set("Cache-Control", "no-store")
		case strings.HasPrefix(p, "assets/"):
			r.URL.Path = "/" + p
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case p == "placeholder.html":
			r.URL.Path = "/" + p
			w.Header().Set("Cache-Control", "no-store")
		default:
			r.URL.Path = "/" + p
		}
		files.ServeHTTP(w, r)
	}))
}

// looksLikeFile reports whether a path is a static file request rather than an app route:
// anything under assets/, or a top-level name with an extension (favicon.svg, theme.js).
// Nested app routes such as console/workflows/order-1.v2 can contain dots, so they
// always fall back to index.html.
func looksLikeFile(p string) bool {
	if p == "assets" || strings.HasPrefix(p, "assets/") {
		return true
	}
	return !strings.Contains(p, "/") && path.Ext(p) != ""
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; font-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'")
}
