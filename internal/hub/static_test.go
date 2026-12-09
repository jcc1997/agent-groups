package hub

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"agent-groups/internal/hub/webdist"
)

func staticTestFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte(`<html><body><div id="app"></div></body></html>`)},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('app')")},
	}
}

func TestSPAHandlerServesIndexAndAssets(t *testing.T) {
	handler := newSPAHandler(staticTestFS())

	// Root and client-side routes fall back to index.html (no-store).
	for _, path := range []string{"/", "/leaders/abc", "/projects/1/board/req_1"} {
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

	// Missing assets and API paths are 404, not index.html.
	for _, path := range []string{"/assets/missing.js", "/api/v1/meta", "/api/v1/nope"} {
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

func TestStaticHandlerRejectsNonGet(t *testing.T) {
	handler := newSPAHandler(staticTestFS())
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status = %d, want 405", rec.Code)
	}
}
