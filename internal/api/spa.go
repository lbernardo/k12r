package api

import (
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// consoleCSP allows only the console's own files. Inline styles are allowed
// because Radix injects a <style> element to lock scrolling behind dialogs.
// The one WebSocket target is the console's own host, because not every
// browser lets 'self' cover ws and wss.
func consoleCSP(external *url.URL) string {
	ws := "wss"
	if external.Scheme == "http" {
		ws = "ws"
	}
	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; font-src 'self'; connect-src 'self' " + ws + "://" + external.Host + "; " +
		"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}

// consoleMissing is served when the binary was built without the console.
const consoleMissing = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>k12r</title></head>
<body><h1>k12r</h1>
<p>The web console is not part of this build. Run <code>make web-build</code> and build k12r again.</p>
<p>The API under <code>/api/v1</code> and the CLI keep working.</p>
</body></html>
`

// handleConsole serves the single-page web console: files of the build as
// they are, and index.html for every other path so client routes survive a
// reload. Unknown API paths get a JSON 404 instead of the page.
func (s *Server) handleConsole(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "not_found", "no such API endpoint")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only GET and HEAD are allowed here")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", consoleCSP(s.cfg.ExternalURL))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")

	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" && name != "index.html" && fs.ValidPath(name) && !strings.HasPrefix(path.Base(name), ".") {
		if st, err := fs.Stat(s.cfg.Web, name); err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				h.Set("Cache-Control", "no-cache")
			}
			http.ServeFileFS(w, r, s.cfg.Web, name)
			return
		}
	}
	if name == "assets" || strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r)
		return
	}
	s.serveIndex(w, r)
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	body, err := fs.ReadFile(s.cfg.Web, "index.html")
	if err != nil {
		body = []byte(consoleMissing)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
