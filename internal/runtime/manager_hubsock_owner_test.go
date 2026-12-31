package runtime

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shortenHubSocketRetry(t *testing.T, window, interval time.Duration) {
	t.Helper()
	oldWindow, oldInterval := hubSocketRetryWindow, hubSocketRetryInterval
	hubSocketRetryWindow, hubSocketRetryInterval = window, interval
	t.Cleanup(func() {
		hubSocketRetryWindow, hubSocketRetryInterval = oldWindow, oldInterval
	})
}

// shortTempDataDir returns a data dir short enough that hub.sock lives under
// the data dir (not the short temp-dir fallback), so tests can predict the
// socket path before the manager starts.
func shortTempDataDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ag-n1-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if sock := filepath.Join(dir, "hub.sock"); len(sock) > 100 {
		t.Fatalf("test socket path too long (%d): %s", len(sock), sock)
	}
	return dir
}

func testHubsockManager(dataDir string) *Manager {
	return NewManager(ManagerDeps{
		DataDir:        dataDir,
		Version:        "test",
		Logger:         testLogger(),
		DSHBin:         fakeDSHBin,
		SkipDSHInstall: true,
	})
}

func writeTestHubSocketOwner(t *testing.T, sock string, meta hubSocketOwnerMeta) {
	t.Helper()
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal owner meta: %v", err)
	}
	if err := os.WriteFile(hubSocketOwnerPath(sock), raw, 0o600); err != nil {
		t.Fatalf("write owner meta: %v", err)
	}
}

func TestStartListenerWritesAndRemovesHubSocketOwner(t *testing.T) {
	dataDir := shortTempDataDir(t)
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	m := testHubsockManager(dataDir)
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sock := m.SocketPath()
	metaPath := hubSocketOwnerPath(sock)
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("owner meta missing after listen: %v", err)
	}
	var meta hubSocketOwnerMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("decode owner meta: %v (%s)", err, raw)
	}
	if meta.PID != os.Getpid() {
		t.Fatalf("owner pid = %d, want %d", meta.PID, os.Getpid())
	}
	if meta.StartedAt == "" {
		t.Fatal("owner startedAt is empty")
	}
	if meta.DataDir != abs {
		t.Fatalf("owner dataDir = %q, want %q", meta.DataDir, abs)
	}

	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("owner meta not removed on Close: %v", err)
	}
}

// A leftover instance of the same node (same data dir) that releases the
// socket inside the retry window must not block startup.
func TestStartListenerWaitsForSelfResidualAndSucceeds(t *testing.T) {
	shortenHubSocketRetry(t, 3*time.Second, 20*time.Millisecond)
	dataDir := shortTempDataDir(t)
	abs, _ := filepath.Abs(dataDir)
	sock := filepath.Join(abs, "hub.sock")

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("occupy socket: %v", err)
	}
	writeTestHubSocketOwner(t, sock, hubSocketOwnerMeta{
		PID: 424242, StartedAt: "2026-12-30T04:00:00Z", DataDir: abs, Version: "old",
	})
	go func() {
		time.Sleep(80 * time.Millisecond)
		_ = ln.Close()
	}()

	m := testHubsockManager(dataDir)
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager should succeed after the self-residual exits: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if m.SocketPath() != sock {
		t.Fatalf("socket = %q, want %q", m.SocketPath(), sock)
	}
	// The owner meta now belongs to this process.
	raw, err := os.ReadFile(hubSocketOwnerPath(sock))
	if err != nil {
		t.Fatalf("owner meta after takeover: %v", err)
	}
	var meta hubSocketOwnerMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("decode owner meta: %v", err)
	}
	if meta.PID != os.Getpid() {
		t.Fatalf("owner pid after takeover = %d, want %d", meta.PID, os.Getpid())
	}
}

// A self-residual that never releases the socket must fail after the bounded
// window with an actionable, single-line error naming the occupant.
func TestStartListenerSelfResidualTimeoutReportsOccupantAndActions(t *testing.T) {
	shortenHubSocketRetry(t, 150*time.Millisecond, 20*time.Millisecond)
	dataDir := shortTempDataDir(t)
	abs, _ := filepath.Abs(dataDir)
	sock := filepath.Join(abs, "hub.sock")

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("occupy socket: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	writeTestHubSocketOwner(t, sock, hubSocketOwnerMeta{
		PID: 424242, StartedAt: "2026-12-30T04:00:00Z", DataDir: abs, Version: "old",
	})

	start := time.Now()
	m := testHubsockManager(dataDir)
	err = m.Err()
	if err == nil {
		_ = m.Close()
		t.Fatal("NewManager = nil error, want bounded-wait timeout")
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("did not wait the retry window: %v", elapsed)
	}
	msg := err.Error()
	if strings.ContainsAny(msg, "\r\n") {
		t.Fatalf("error must be single-line: %q", msg)
	}
	for _, want := range []string{"424242", "2026-12-30T04:00:00Z", sock, "kill 424242", "data-dir", "restart"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want substring %q", msg, want)
		}
	}
}

// A different hub (different data dir) genuinely holding the socket must fail
// fast with the same actionable diagnostics — never wait on it.
func TestStartListenerForeignOccupantFailsFast(t *testing.T) {
	shortenHubSocketRetry(t, 5*time.Second, 20*time.Millisecond)
	dataDir := shortTempDataDir(t)
	abs, _ := filepath.Abs(dataDir)
	sock := filepath.Join(abs, "hub.sock")

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("occupy socket: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	writeTestHubSocketOwner(t, sock, hubSocketOwnerMeta{
		PID: 515151, StartedAt: "2026-12-30T04:05:00Z", DataDir: "/some/other/data-dir", Version: "other",
	})

	start := time.Now()
	m := testHubsockManager(dataDir)
	err = m.Err()
	if err == nil {
		_ = m.Close()
		t.Fatal("NewManager = nil error, want fast failure for a foreign occupant")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("foreign occupant should fail fast, took %v", elapsed)
	}
	msg := err.Error()
	for _, want := range []string{"515151", sock, "kill 515151", "data-dir"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want substring %q", msg, want)
		}
	}
}

func TestStartListenerUnknownOccupantFailsWithUnknownHint(t *testing.T) {
	dataDir := shortTempDataDir(t)
	abs, _ := filepath.Abs(dataDir)
	sock := filepath.Join(abs, "hub.sock")

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("occupy socket: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	// No owner metadata at all.

	m := testHubsockManager(dataDir)
	err = m.Err()
	if err == nil {
		_ = m.Close()
		t.Fatal("NewManager = nil error, want unknown-occupant failure")
	}
	msg := err.Error()
	for _, want := range []string{"unknown", sock, "data-dir"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want substring %q", msg, want)
		}
	}
}

// Stale socket cleanup behavior is unchanged (no listener, no owner meta).
func TestStartListenerReclaimsStaleSocket(t *testing.T) {
	dataDir := shortTempDataDir(t)
	abs, _ := filepath.Abs(dataDir)
	sock := filepath.Join(abs, "hub.sock")
	if err := os.WriteFile(sock, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale socket: %v", err)
	}

	m := testHubsockManager(dataDir)
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager with stale socket: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if info, err := os.Stat(m.SocketPath()); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("hub socket not created: %v", err)
	}
}
