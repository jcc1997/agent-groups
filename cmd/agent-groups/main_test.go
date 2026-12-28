package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/infra/sqlite"
)

func TestNewHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer("127.0.0.1:0", http.NewServeMux())
	if srv.ReadHeaderTimeout != hubReadHeaderTimeout || srv.ReadHeaderTimeout <= 0 {
		t.Fatalf("ReadHeaderTimeout = %s, want %s", srv.ReadHeaderTimeout, hubReadHeaderTimeout)
	}
	if srv.ReadTimeout != hubReadTimeout || srv.ReadTimeout < time.Minute {
		t.Fatalf("ReadTimeout = %s, want %s", srv.ReadTimeout, hubReadTimeout)
	}
	if srv.IdleTimeout != hubIdleTimeout || srv.IdleTimeout < time.Minute {
		t.Fatalf("IdleTimeout = %s, want %s", srv.IdleTimeout, hubIdleTimeout)
	}
	// No global WriteTimeout: SSE streams / WebSockets / downloads are bounded
	// per route in internal/hub, never cut mid-stream by the server config.
	if srv.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout = %s, want 0 (per-route write bounds instead)", srv.WriteTimeout)
	}
}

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

func TestRunHubRefusesOldDataDirBeforeTouchingIt(t *testing.T) {
	parent := t.TempDir()
	dataDir := filepath.Join(parent, "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dataDir, "hub.db"))
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE old_data (id TEXT PRIMARY KEY); PRAGMA user_version = 1;`); err != nil {
		raw.Close()
		t.Fatalf("create old db: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close old db: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatalf("write keep: %v", err)
	}
	before := snapshotTree(t, dataDir)

	err = runHub([]string{"--data-dir", dataDir})
	var refusal *sqlite.RefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("runHub error = %v, want *sqlite.RefusalError", err)
	}
	for _, want := range []string{"这是旧版数据，新版不能用", "请先备份", "--data-dir", dataDir, "未改动"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("runHub refusal %q missing %q", err.Error(), want)
		}
	}
	after := snapshotTree(t, dataDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("runHub changed data dir:\nbefore=%v\nafter=%v", before, after)
	}
	for _, unwanted := range []string{"config.toml", ".lock", "logs", "obs", ".git", "hub.db-wal", "hub.db-shm", "workspace"} {
		if _, statErr := os.Stat(filepath.Join(dataDir, unwanted)); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("runHub created %s: %v", unwanted, statErr)
		}
	}
	if _, statErr := os.Stat(dataDir + "-node"); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("runHub touched sibling -node dir: %v", statErr)
	}
}

type treeEntry struct {
	Mode bool
	Size int64
	Hash string
}

func snapshotTree(t *testing.T, dir string) map[string]treeEntry {
	t.Helper()
	out := map[string]treeEntry{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		entry := treeEntry{Mode: info.Mode().IsDir(), Size: info.Size()}
		if info.Mode().IsRegular() {
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			sum := sha256.Sum256(raw)
			entry.Hash = hex.EncodeToString(sum[:])
		}
		out[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot tree %s: %v", dir, err)
	}
	return out
}
