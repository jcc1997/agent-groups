package hub

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SEC-4: every Hub response carries the defense-in-depth security headers.
func assertSecurityHeaders(t *testing.T, label string, h http.Header) {
	t.Helper()
	csp := h.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatalf("%s: missing Content-Security-Policy", label)
	}
	for _, want := range []string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' blob: data:",
		"connect-src 'self'",
		"object-src 'none'",
		"frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Fatalf("%s: CSP %q missing %q", label, csp, want)
		}
	}
	if strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("%s: CSP must not allow unsafe-eval: %q", label, csp)
	}
	if strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("%s: script-src must not allow inline scripts: %q", label, csp)
	}
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("%s: X-Content-Type-Options = %q, want nosniff", label, got)
	}
	if got := h.Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("%s: Referrer-Policy = %q, want no-referrer", label, got)
	}
	if got := h.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("%s: X-Frame-Options = %q, want DENY", label, got)
	}
	permissions := h.Get("Permissions-Policy")
	if permissions == "" {
		t.Fatalf("%s: missing Permissions-Policy", label)
	}
	for _, want := range []string{"camera=()", "microphone=()", "geolocation=()"} {
		if !strings.Contains(permissions, want) {
			t.Fatalf("%s: Permissions-Policy %q missing %q", label, permissions, want)
		}
	}
}

func TestSecurityHeadersOnStaticAndSPARoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<html><body><div id="app"></div></body></html>`), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('app')"), 0o600); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	handler := New(Deps{WebDir: dir}).Handler()
	for _, tc := range []struct {
		name, method, path string
		want               int
	}{
		{"spa root", http.MethodGet, "/", http.StatusOK},
		{"spa route fallback", http.MethodGet, "/leaders/abc", http.StatusOK},
		{"static asset", http.MethodGet, "/assets/app.js", http.StatusOK},
		{"missing asset", http.MethodGet, "/assets/missing.js", http.StatusNotFound},
		{"health", http.MethodGet, "/api/v1/health", http.StatusOK},
		{"method not allowed", http.MethodPost, "/", http.StatusMethodNotAllowed},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
		}
		assertSecurityHeaders(t, tc.name, rec.Header())
	}
}

func TestSecurityHeadersOnAPIResponses(t *testing.T) {
	env := newTestEnv(t)
	handler := env.hub.Handler()
	for _, tc := range []struct {
		name, method, path, bearer string
		want                       int
	}{
		{"api health", http.MethodGet, "/api/v1/health", "", http.StatusOK},
		{"api unauthorized", http.MethodGet, "/api/v1/meta", "", http.StatusUnauthorized},
		{"api boss", http.MethodGet, "/api/v1/meta", env.boss, http.StatusOK},
		{"mcp unauthorized", http.MethodPost, "/mcp", "", http.StatusUnauthorized},
		{"sse unauthorized", http.MethodGet, "/api/v1/events", "", http.StatusUnauthorized},
	} {
		var body *strings.Reader
		if tc.method == http.MethodPost {
			body = strings.NewReader(`{}`)
		} else {
			body = strings.NewReader("")
		}
		req := httptest.NewRequest(tc.method, tc.path, body)
		req.Host = "127.0.0.1:4517"
		if tc.method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		if tc.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: status = %d, want %d body=%s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
		assertSecurityHeaders(t, tc.name, rec.Header())
	}
}

// SEC-4: headers must not break the SSE stream (no buffering wrapper, frames
// still arrive after the security middleware).
func TestSecurityHeadersDoNotBreakSSE(t *testing.T) {
	env := newTestEnv(t)
	resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events?after=0", nil)
	defer func() {
		_ = resp.Body.Close()
		cancel()
	}()
	assertSecurityHeaders(t, "sse", resp.Header)
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("SSE content-type = %q", ct)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("SSE X-Accel-Buffering = %q, want no", got)
	}

	// Give the handler a moment to subscribe, then publish a live event.
	time.Sleep(60 * time.Millisecond)
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "sec4-sse"})
	if !t7ReadMarker(t, br, 2*time.Second, "sec4-sse") {
		t.Fatalf("SSE stream did not deliver a live event with security headers enabled")
	}
}
