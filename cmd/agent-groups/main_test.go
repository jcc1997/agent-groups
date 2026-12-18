package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMCPEndpointURLPrefersPublicURL(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		host      string
		port      int
		want      string
	}{
		{name: "public url", publicURL: "https://hub.example.com", host: "127.0.0.1", port: 4517, want: "https://hub.example.com/mcp"},
		{name: "public url trailing slash", publicURL: "https://hub.example.com/", host: "127.0.0.1", port: 4517, want: "https://hub.example.com/mcp"},
		{name: "loopback fallback", publicURL: "", host: "127.0.0.1", port: 4517, want: "http://127.0.0.1:4517/mcp"},
		{name: "wildcard host fallback", publicURL: "", host: "0.0.0.0", port: 4517, want: "http://127.0.0.1:4517/mcp"},
		{name: "malformed public url fallback", publicURL: "ftp://hub.example.com", host: "127.0.0.1", port: 4517, want: "http://127.0.0.1:4517/mcp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mcpEndpointURL(tt.publicURL, tt.host, tt.port); got != tt.want {
				t.Fatalf("mcpEndpointURL(%q, %q, %d) = %q, want %q", tt.publicURL, tt.host, tt.port, got, tt.want)
			}
		})
	}
}

func TestOpenAccessURLUsesPublicOriginWhenConfigured(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		addr      string
		token     string
		want      string
	}{
		{name: "public url", publicURL: "https://hub.example.com", addr: "127.0.0.1:4517", token: "tok_abc-123", want: "https://hub.example.com/?token=tok_abc-123"},
		{name: "public url trailing path", publicURL: "https://hub.example.com/", addr: "127.0.0.1:4517", token: "tok_abc", want: "https://hub.example.com/?token=tok_abc"},
		{name: "no public url", publicURL: "", addr: "127.0.0.1:4517", token: "tok_abc", want: "http://127.0.0.1:4517/?token=tok_abc"},
		{name: "malformed public url", publicURL: "hub.example.com", addr: "127.0.0.1:4517", token: "tok_abc", want: "http://127.0.0.1:4517/?token=tok_abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := openAccessURL(tt.publicURL, tt.addr, tt.token); got != tt.want {
				t.Fatalf("openAccessURL(%q, %q, %q) = %q, want %q", tt.publicURL, tt.addr, tt.token, got, tt.want)
			}
		})
	}
}

func TestResolveWebDir(t *testing.T) {
	built := t.TempDir()
	if err := os.WriteFile(filepath.Join(built, "index.html"), []byte("<html></html>"), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	empty := t.TempDir()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "unset keeps embedded build", input: ""},
		{name: "built dist accepted", input: built, want: built},
		{name: "missing dir rejected", input: filepath.Join(built, "nope"), wantErr: true},
		{name: "dir without index rejected", input: empty, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveWebDir(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("resolveWebDir(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if tt.want == "" {
				if got != "" {
					t.Fatalf("resolveWebDir(%q) = %q, want empty", tt.input, got)
				}
				return
			}
			if got != tt.want {
				t.Fatalf("resolveWebDir(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
