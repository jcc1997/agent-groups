package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// TestInstallNodeUpdateSuccess: downloads the hub-served artifact with the
// node bearer token, verifies size+sha256, fsyncs/chmods 0755 and atomically
// replaces the executable in place (no temp leftovers).
func TestInstallNodeUpdateSuccess(t *testing.T) {
	wantPlatform := platformName() + "-" + archName()
	const newBody = "new-node-binary-bytes"
	var hits atomic.Int32
	var mu sync.Mutex
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		mu.Unlock()
		if r.URL.Path != "/api/v1/node-dist/v1.0.1-m14fix3/"+wantPlatform {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, newBody)
	}))
	defer srv.Close()

	dir := t.TempDir()
	exe := filepath.Join(dir, "agent-groups")
	if err := os.WriteFile(exe, []byte("old-binary-content"), 0o755); err != nil {
		t.Fatalf("write old exe: %v", err)
	}
	target := nodewire.NodeUpdate{
		CommandID: "cmd-1",
		Version:   "v1.0.1-m14fix3",
		Platform:  wantPlatform,
		Path:      "/api/v1/node-dist/v1.0.1-m14fix3/" + wantPlatform,
		SHA256:    sha256Hex(newBody),
		Size:      int64(len(newBody)),
	}
	if err := installNodeUpdate(context.Background(), srv.Client(), srv.URL, "node-secret-token", target, exe); err != nil {
		t.Fatalf("installNodeUpdate: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("download hits = %d, want 1", hits.Load())
	}
	mu.Lock()
	auth, path := gotAuth, gotPath
	mu.Unlock()
	if auth != "Bearer node-secret-token" {
		t.Fatalf("download Authorization = %q, want node bearer token", auth)
	}
	if path != target.Path {
		t.Fatalf("download path = %q, want %q", path, target.Path)
	}
	got, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("read installed exe: %v", err)
	}
	if string(got) != newBody {
		t.Fatalf("installed exe content = %q, want %q", got, newBody)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatalf("stat installed exe: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o755 {
		t.Fatalf("installed exe mode = %o, want 755", perm)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "agent-groups" {
		t.Fatalf("leftover files after install: %v", entries)
	}
}

// TestInstallNodeUpdateFailureKeepsOldBinary: every failure mode (hash/size
// mismatch, HTTP error, platform/path/version/sha/size validation, missing
// token) leaves the old executable byte-for-byte intact and removes temp files.
func TestInstallNodeUpdateFailureKeepsOldBinary(t *testing.T) {
	wantPlatform := platformName() + "-" + archName()
	const newBody = "new-node-binary-bytes"
	const oldBody = "OLD-BINARY-CONTENT"

	cases := []struct {
		name     string
		status   int
		body     string
		token    string
		mutate   func(*nodewire.NodeUpdate)
		wantErr  string
		wantHits int32
	}{
		{
			name: "sha256 mismatch", body: "new-node-binary-byteX",
			wantErr: "sha256 mismatch", wantHits: 1,
		},
		{
			name: "size mismatch short body", body: "short",
			wantErr: "size mismatch", wantHits: 1,
		},
		{
			name: "size mismatch oversized body", body: newBody + "extra",
			wantErr: "size mismatch", wantHits: 1,
		},
		{
			name: "http 401", status: http.StatusUnauthorized,
			wantErr: "HTTP 401", wantHits: 1,
		},
		{
			name: "http 404", status: http.StatusNotFound,
			wantErr: "HTTP 404", wantHits: 1,
		},
		{
			name: "platform mismatch", mutate: func(t *nodewire.NodeUpdate) { t.Platform = "plan9-mips" },
			wantErr: "does not match this node", wantHits: 0,
		},
		{
			name: "invalid target version", mutate: func(t *nodewire.NodeUpdate) { t.Version = "not-a-version" },
			wantErr: "invalid update target version", wantHits: 0,
		},
		{
			name: "path outside node-dist", mutate: func(t *nodewire.NodeUpdate) { t.Path = "/api/v1/nodes/ws" },
			wantErr: "not a hub node-dist path", wantHits: 0,
		},
		{
			name: "invalid sha256", mutate: func(t *nodewire.NodeUpdate) { t.SHA256 = "abc" },
			wantErr: "invalid update sha256", wantHits: 0,
		},
		{
			name: "zero size", mutate: func(t *nodewire.NodeUpdate) { t.Size = 0 },
			wantErr: "invalid update size", wantHits: 0,
		},
		{
			name: "missing node token", token: "-",
			wantErr: "node token is required", wantHits: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tc.status != 0 {
					http.Error(w, "failure", tc.status)
					return
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			dir := t.TempDir()
			exe := filepath.Join(dir, "agent-groups")
			if err := os.WriteFile(exe, []byte(oldBody), 0o755); err != nil {
				t.Fatalf("write old exe: %v", err)
			}
			target := nodewire.NodeUpdate{
				CommandID: "cmd-1",
				Version:   "v1.0.1-m14fix3",
				Platform:  wantPlatform,
				Path:      "/api/v1/node-dist/v1.0.1-m14fix3/" + wantPlatform,
				SHA256:    sha256Hex(newBody),
				Size:      int64(len(newBody)),
			}
			if tc.mutate != nil {
				tc.mutate(&target)
			}
			token := "node-token"
			if tc.token == "-" {
				token = ""
			}
			err := installNodeUpdate(context.Background(), srv.Client(), srv.URL, token, target, exe)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("installNodeUpdate error = %v, want contains %q", err, tc.wantErr)
			}
			if got := hits.Load(); got != tc.wantHits {
				t.Fatalf("download hits = %d, want %d", got, tc.wantHits)
			}
			got, rerr := os.ReadFile(exe)
			if rerr != nil {
				t.Fatalf("read old exe: %v", rerr)
			}
			if string(got) != oldBody {
				t.Fatalf("failed update changed executable: %q", got)
			}
			info, serr := os.Stat(exe)
			if serr != nil {
				t.Fatalf("stat old exe: %v", serr)
			}
			if perm := info.Mode().Perm(); perm != 0o755 {
				t.Fatalf("old exe mode changed to %o, want 755", perm)
			}
			entries, derr := os.ReadDir(dir)
			if derr != nil {
				t.Fatalf("read dir: %v", derr)
			}
			if len(entries) != 1 || entries[0].Name() != "agent-groups" {
				t.Fatalf("failure left temp files behind: %v", entries)
			}
		})
	}
}

func TestResolveExecutableFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "agent-groups-real")
	if err := os.WriteFile(real, []byte("binary"), 0o755); err != nil {
		t.Fatalf("write real exe: %v", err)
	}
	link := filepath.Join(dir, "agent-groups")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	got, err := resolveExecutable(link)
	if err != nil {
		t.Fatalf("resolveExecutable(%q): %v", link, err)
	}
	want, err := filepath.Abs(real)
	if err != nil {
		t.Fatalf("abs real: %v", err)
	}
	if resolved, rerr := filepath.EvalSymlinks(want); rerr == nil {
		want = resolved
	}
	if got != want {
		t.Fatalf("resolveExecutable(symlink) = %q, want resolved real path %q", got, want)
	}
	if _, err := resolveExecutable(""); err == nil {
		t.Fatal("resolveExecutable(empty) must fail")
	}
	if _, err := resolveExecutable(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("resolveExecutable(missing) must fail")
	}
}

// TestNodeUpdateFrameFailureAck drives RunWS against a fake hub: an invalid
// node.update is rejected before any download/exec and reported via node.ack
// with UPDATE_FAILED, without killing the connection or blocking heartbeats.
func TestNodeUpdateFrameFailureAck(t *testing.T) {
	hub := newFakeHub(t, &nodewire.Welcome{
		NodeID:        "node-test",
		Protocol:      nodewire.ProtocolVersion,
		HubVersion:    "v1.0.1-m14fix3",
		NodeCompatMin: version.NodeCompatMin,
		NodeCompatMax: version.NodeCompatMax,
	})
	client := NewClient(hub.srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- client.RunWS(ctx, Config{
			HubURL: hub.srv.URL, NodeID: "node-test", Token: "node-token", Name: "node-test",
		}, nil)
	}()
	hub.waitHello(t)

	// 1) Wrong platform: rejected by validation before any HTTP download or exec.
	payload, _ := json.Marshal(nodewire.NodeUpdate{
		CommandID: "upd-1",
		Version:   "v1.0.1-m14fix3",
		Platform:  "plan9-mips",
		Path:      "/api/v1/node-dist/v1.0.1-m14fix3/plan9-mips",
		SHA256:    strings.Repeat("a", 64),
		Size:      10,
	})
	hub.send(t, nodewire.Frame{ID: "upd-1", Type: nodewire.TypeNodeUpdate, Payload: payload})
	ack := hub.waitAck(t, "upd-1")
	if ack.ErrorCode != shared.CodeUpdateFailed {
		t.Fatalf("ack errorCode = %q, want %s", ack.ErrorCode, shared.CodeUpdateFailed)
	}
	if !strings.Contains(ack.Error, "does not match this node") {
		t.Fatalf("ack error = %q, want platform mismatch", ack.Error)
	}

	// 2) Bad target version, after the first handler released the update slot:
	// the read loop is still alive and acks UPDATE_FAILED again.
	time.Sleep(30 * time.Millisecond)
	payload2, _ := json.Marshal(nodewire.NodeUpdate{
		CommandID: "upd-2",
		Version:   "not-a-version",
		Platform:  platformName() + "-" + archName(),
		Path:      "/api/v1/node-dist/not-a-version/" + platformName() + "-" + archName(),
		SHA256:    strings.Repeat("a", 64),
		Size:      10,
	})
	hub.send(t, nodewire.Frame{ID: "upd-2", Type: nodewire.TypeNodeUpdate, Payload: payload2})
	ack2 := hub.waitAck(t, "upd-2")
	if ack2.ErrorCode != shared.CodeUpdateFailed || !strings.Contains(ack2.Error, "invalid update target version") {
		t.Fatalf("second ack = %+v, want UPDATE_FAILED invalid version", ack2)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWS returned %v, want context.Canceled/nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RunWS to stop")
	}
}
