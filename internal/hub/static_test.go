package hub

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"agent-groups/internal/hub/webdist"
)

func staticTestFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte(`<html><body><div id="app"></div></body></html>`)},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('app')")},
		"manifest.webmanifest": &fstest.MapFile{
			Data: []byte(`{"name":"Agent Groups","short_name":"Agent Groups"}`),
		},
	}
}

func TestSPAHandlerServesWebManifestContentType(t *testing.T) {
	wantCT := "application/manifest+json; charset=utf-8"
	wantBody := `{"name":"Agent Groups","short_name":"Agent Groups"}`

	// GET and HEAD must both carry the explicit manifest Content-Type; HEAD
	// must return headers only.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		handler := newSPAHandler(staticTestFS())
		req := httptest.NewRequest(method, "/manifest.webmanifest", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /manifest.webmanifest status = %d, want 200", method, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != wantCT {
			t.Fatalf("%s /manifest.webmanifest content-type = %q, want %q", method, ct, wantCT)
		}
		body, _ := io.ReadAll(rec.Body)
		if method == http.MethodGet && string(body) != wantBody {
			t.Fatalf("GET /manifest.webmanifest body = %q, want %q", body, wantBody)
		}
		if method == http.MethodHead && len(body) != 0 {
			t.Fatalf("HEAD /manifest.webmanifest body = %q, want empty", body)
		}
	}

	// The extension check is case-insensitive, so an upper-case variant under
	// another name is not left to the host's mime.TypeByExtension either.
	dist := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte(`<html><body><div id="app"></div></body></html>`)},
		"sub/App.WEBMANIFEST": &fstest.MapFile{Data: []byte(wantBody)},
	}
	handler := newSPAHandler(dist)
	req := httptest.NewRequest(http.MethodGet, "/sub/App.WEBMANIFEST", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != wantCT {
		t.Fatalf("GET /sub/App.WEBMANIFEST status=%d content-type=%q, want 200 %q", rec.Code, rec.Header().Get("Content-Type"), wantCT)
	}
}

func TestSPAHandlerServesIndexAndAssets(t *testing.T) {
	handler := newSPAHandler(staticTestFS())

	// Root and client-side routes fall back to index.html (no-store), including
	// project document routes whose file path carries an extension.
	for _, path := range []string{
		"/", "/leaders/abc", "/projects/1/board/iss_1",
		"/projects/proj_1/docs/prd.board.jsonl",
		"/projects/proj_1/docs/notes.md",
		"/projects/proj_1/docs/sub/%E7%99%BD%E6%9D%BF.board.jsonl",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("%s content-type = %q", path, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s cache-control = %q", path, cc)
		}
		if !strings.Contains(rec.Body.String(), `id="app"`) {
			t.Fatalf("%s body = %q", path, rec.Body.String())
		}
	}

	// Real assets are served with their own content type.
	req := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("asset status=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if body, _ := io.ReadAll(rec.Body); !strings.Contains(string(body), "console.log") {
		t.Fatalf("asset body = %q", body)
	}

	// Missing assets and API paths are 404, not index.html (and only project
	// docs routes get the dotted-path fallback).
	for _, path := range []string{
		"/assets/missing.js", "/api/v1/meta", "/api/v1/nope",
		"/projects/proj_1/issues/iss_1.json", "/projects/proj_1/docs-x/a.js",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, rec.Code)
		}
	}
}

func TestSPAHandlerNotBuiltHint(t *testing.T) {
	dist := fstest.MapFS{"files/.gitkeep": &fstest.MapFile{Data: []byte{}}}
	handler := newSPAHandler(dist)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "make web") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestHubServesEmbeddedUIFallback(t *testing.T) {
	// Works both before (friendly 503 hint) and after `make web` (index.html):
	// a clean checkout has no embedded build, a built binary does.
	dist, err := webdist.FS()
	built := false
	if err == nil {
		if info, statErr := fs.Stat(dist, "index.html"); statErr == nil && !info.IsDir() {
			built = true
		}
	}
	env := newTestEnv(t)
	req, err := http.NewRequest(http.MethodGet, env.server.URL+"/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if built {
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET / status = %d, want 200 (embedded build present)", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "id=\"app\"") && !strings.Contains(string(body), "app-root") {
			t.Fatalf("GET / body does not look like the SPA shell: %q", string(body))
		}
		return
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("GET / status = %d, want 503 (no embedded build in unit tests)", resp.StatusCode)
	}
}

// TestServerServesWebDirFromDisk covers the development-only `--web-dir`
// option: the SPA is read from disk per request instead of the embedded copy.
func TestServerServesWebDirFromDisk(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<html><body><div id="app"></div></body></html>`), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('disk')"), 0o600); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	handler := New(Deps{WebDir: dir}).Handler()

	for _, path := range []string{"/", "/leaders/abc"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="app"`) {
			t.Fatalf("%s status=%d body=%q", path, rec.Code, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log('disk')") {
		t.Fatalf("asset status=%d body=%q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status=%d, want 404", rec.Code)
	}
}

func TestStaticHandlerRejectsNonGet(t *testing.T) {
	handler := newSPAHandler(staticTestFS())
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status = %d, want 405", rec.Code)
	}
}
