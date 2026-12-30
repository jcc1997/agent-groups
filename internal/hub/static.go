package hub

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"agent-groups/internal/hub/webdist"
)

// distFS returns the SPA filesystem: an operator-supplied directory in dev
// (`--web-dir`), otherwise the build embedded at compile time.
func (s *Server) distFS() (fs.FS, error) {
	if s.webDir != "" {
		return os.DirFS(s.webDir), nil
	}
	return webdist.FS()
}

// handleStatic serves the SPA (embedded build by default, or --web-dir in
// development), mounted on the method-agnostic "/" catch-all so Go 1.22's
// ServeMux does not conflict with method+path API patterns; the GET/HEAD check
// happens here.
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok": false, "error": map[string]any{"code": "METHOD_NOT_ALLOWED", "message": "GET/HEAD only"},
		})
		return
	}
	dist, err := s.distFS()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": map[string]any{"code": "WEB_NOT_BUILT", "message": "web UI is not embedded; run `make web` (or `make build`)"},
		})
		return
	}
	newSPAHandler(dist).ServeHTTP(w, r)
}

// newSPAHandler serves the embedded SPA build with index.html fallback for
// client-side routes (D1 §2 single binary). API/MCP paths are never handled here.
func newSPAHandler(dist fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(dist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
				"ok": false, "error": map[string]any{"code": "METHOD_NOT_ALLOWED", "message": "GET/HEAD only"},
			})
			return
		}
		clean := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
		rel := strings.TrimPrefix(clean, "/")
		if rel == "" {
			rel = "index.html"
		}
		// Never let the SPA fallback swallow API/MCP routes.
		if rel == "api" || strings.HasPrefix(rel, "api/") || rel == "mcp" {
			writeError(w, errNotFound())
			return
		}
		if info, err := fs.Stat(dist, rel); err == nil && !info.IsDir() {
			if strings.HasSuffix(rel, "index.html") {
				w.Header().Set("Cache-Control", "no-store")
			}
			// Web app manifests must be served with a JSON MIME type or Chrome
			// rejects them (under nosniff) and falls back to the origin as the
			// installed app name. Do not rely on mime.TypeByExtension, which
			// varies by host OS (text/plain on Linux, text/javascript on macOS).
			if strings.EqualFold(path.Ext(rel), ".webmanifest") {
				w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// Root or client-side route (no file extension): fall back to index.html.
		// Project document routes carry a real file path (.md / .board.jsonl),
		// so reloading or deep-linking them must still serve the SPA.
		if rel == "index.html" || !strings.Contains(path.Base(rel), ".") || isProjectDocsRoute(rel) {
			index, err := fs.ReadFile(dist, "index.html")
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{
					"ok":    false,
					"error": map[string]any{"code": "WEB_NOT_BUILT", "message": "web UI is not built into this binary; run `make web` (or `make build`)"},
				})
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(index)
			}
			return
		}
		writeError(w, errNotFound())
	})
}

// isProjectDocsRoute reports whether rel is a client-side project document
// route: projects/<projectId>/docs/<file path>, whose file may contain dots.
func isProjectDocsRoute(rel string) bool {
	parts := strings.Split(rel, "/")
	return len(parts) >= 4 && parts[0] == "projects" && parts[1] != "" && parts[2] == "docs"
}

// attachStatic wires the SPA (embedded or --web-dir) as the fallback for
// non-API GET routes.
func (s *Server) attachStatic(mux *http.ServeMux) {
	dist, err := s.distFS()
	if err != nil {
		s.log.Warn("web build not embedded", "error", err)
		return
	}
	mux.Handle("/", newSPAHandler(dist))
}
