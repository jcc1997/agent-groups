package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
