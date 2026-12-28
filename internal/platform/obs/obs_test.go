package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/platform/config"
)

func TestRotatingWriterRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.log")
	w, err := NewRotatingWriter(path, 256, 3, 0, 0)
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	defer func() { _ = w.Close() }()
	line := strings.Repeat("x", 100) + "\n"
	for i := 0; i < 10; i++ {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("active log missing: %v", err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotated backup missing: %v", err)
	}
	info, _ := os.Stat(path)
	if info.Size() > 300 {
		t.Fatalf("active file size = %d, expected rotation", info.Size())
	}
}

func TestHandlerInjectsFieldsAndRedacts(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewHandler(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}), "app"))
	ctx := WithAgent(context.Background(), "ag_test")
	ctx = WithTrace(ctx, "trace_1", "span_1")
	logger.InfoContext(ctx, "tool call", slog.String("token", "secret-value"), slog.String("tool", "room_say"))
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("decode log: %v (%q)", err, buf.String())
	}
	if rec["component"] != "app" || rec["agent_id"] != "ag_test" || rec["trace_id"] != "trace_1" || rec["span_id"] != "span_1" {
		t.Fatalf("injected fields = %v", rec)
	}
	if rec["token"] != "***" || rec["tool"] != "room_say" {
		t.Fatalf("redaction = %v", rec)
	}
}

func TestSetupWritesHubLog(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	rt, err := Setup(cfg, dir)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	rt.Logger.Info("hello hub", "component", "test")
	if err := rt.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "logs", "hub.log"))
	if err != nil {
		t.Fatalf("hub.log: %v", err)
	}
	if !strings.Contains(string(raw), "hello hub") || !strings.Contains(string(raw), `"component":"test"`) {
		t.Fatalf("hub.log content = %q", string(raw))
	}
	info, _ := os.Stat(filepath.Join(dir, "logs", "hub.log"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("hub.log mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestSetupDisabledWritesNoHubLog(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Obs.Enabled = false
	rt, err := Setup(cfg, dir)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	rt.Logger.Info("quiet instance")
	if err := rt.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "logs", "hub.log")); !os.IsNotExist(err) {
		t.Fatalf("hub.log created with obs.enabled=false: %v", err)
	}
}

func TestMetricsWriterRotatesBySizeWithBackupCap(t *testing.T) {
	dir := t.TempDir()
	rot := LogRotation{MaxFileBytes: 700, MaxBackups: 2, Retention: time.Hour, MaxTotalMB: 1}
	m := NewMetricsWriterWithRotation(dir, rot)
	pad := strings.Repeat("m", 200)
	for i := 0; i < 12; i++ {
		if err := m.Append(map[string]any{"ts": i, "pad": pad}); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	base := filepath.Join(dir, "obs", "metrics.jsonl")
	info, err := os.Stat(base)
	if err != nil {
		t.Fatalf("active metrics missing: %v", err)
	}
	if info.Size() == 0 || info.Size() > rot.MaxFileBytes {
		t.Fatalf("active metrics size = %d, want 0 < size <= %d", info.Size(), rot.MaxFileBytes)
	}
	for i := 1; i <= rot.MaxBackups; i++ {
		if _, err := os.Stat(base + "." + strconv.Itoa(i)); err != nil {
			t.Fatalf("backup %d missing: %v", i, err)
		}
	}
	if _, err := os.Stat(base + "." + strconv.Itoa(rot.MaxBackups+1)); !os.IsNotExist(err) {
		t.Fatalf("backup beyond cap exists: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "obs"))
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, "obs", e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("invalid metrics line in %s: %v (%q)", e.Name(), err, line)
			}
		}
	}
}

func TestTurnRecorderRotatesAndIsConcurrentSafe(t *testing.T) {
	dir := t.TempDir()
	rot := LogRotation{MaxFileBytes: 700, MaxBackups: 2, Retention: time.Hour, MaxTotalMB: 1}
	rec := NewTurnRecorderWithRotation(filepath.Join(dir, "logs"), rot)
	pad := strings.Repeat("t", 200)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if err := rec.Append("ag_1", map[string]any{"agentId": "ag_1", "phase": "start", "g": g, "i": i, "pad": pad}); err != nil {
					t.Errorf("append: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	if err := rec.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	agentDir := filepath.Join(dir, "logs", "turns", "ag_1")
	entries, err := os.ReadDir(agentDir)
	if err != nil {
		t.Fatalf("readdir turns: %v", err)
	}
	if len(entries) == 0 || len(entries) > 1+rot.MaxBackups {
		t.Fatalf("turns file count = %d, want 1..%d", len(entries), 1+rot.MaxBackups)
	}
	for _, e := range entries {
		path := filepath.Join(agentDir, e.Name())
		info, err := e.Info()
		if err != nil {
			t.Fatalf("info: %v", err)
		}
		if info.Size() > rot.MaxFileBytes {
			t.Fatalf("%s size = %d, want <= %d", e.Name(), info.Size(), rot.MaxFileBytes)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("invalid turn line in %s: %v (%q)", e.Name(), err, line)
			}
		}
	}
}
