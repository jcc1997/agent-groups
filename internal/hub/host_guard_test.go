package hub

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"agent-groups/internal/platform/config"
)

func TestLoopbackHostGuardAllowsConfiguredPublicURL(t *testing.T) {
	s := &Server{cfg: config.Config{Server: config.Server{
		Host:      "127.0.0.1",
		PublicURL: "https://hub.example.com",
	}}}
	h := s.guardLocalHost(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	cases := []struct {
		name   string
		host   string
		origin string
		want   int
	}{
		{"loopback without origin", "127.0.0.1:4517", "", http.StatusNoContent},
		{"public host without origin", "hub.example.com", "", http.StatusNoContent},
		{"public host with port", "hub.example.com:443", "", http.StatusNoContent},
		{"public origin", "hub.example.com", "https://hub.example.com", http.StatusNoContent},
		{"unknown host", "evil.example", "", http.StatusForbidden},
		{"foreign origin on public host", "hub.example.com", "https://evil.example", http.StatusForbidden},
		{"wrong scheme on public origin", "hub.example.com", "http://hub.example.com", http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestLoopbackHostGuardRejectsPublicHostWithoutPublicURL(t *testing.T) {
	s := &Server{cfg: config.Config{Server: config.Server{Host: "127.0.0.1"}}}
	h := s.guardLocalHost(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Host = "hub.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
	}
}
