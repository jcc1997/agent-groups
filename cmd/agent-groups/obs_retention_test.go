package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/obs"
)

func TestNewObsTracerRespectsObsEnabled(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Obs.Enabled = false
	tracer, err := newObsTracer(cfg, dir)
	if err != nil {
		t.Fatalf("newObsTracer disabled: %v", err)
	}
	if tracer != nil {
		t.Fatalf("tracer created with obs.enabled=false")
	}
	if _, err := os.Stat(filepath.Join(dir, "obs")); !os.IsNotExist(err) {
		t.Fatalf("obs dir created with obs.enabled=false: %v", err)
	}

	cfg.Obs.Enabled = true
	tracer, err = newObsTracer(cfg, dir)
	if err != nil {
		t.Fatalf("newObsTracer enabled: %v", err)
	}
	if tracer == nil {
		t.Fatalf("tracer nil with obs.enabled=true")
	}
	_, span := tracer.Start(context.Background(), "http.request", map[string]any{"method": "GET"})
	span.End(map[string]any{"status": 200})
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "obs", "traces.jsonl")); err != nil {
		t.Fatalf("traces.jsonl missing with obs enabled: %v", err)
	}
}

func TestOpenLocalNodeLogRotates(t *testing.T) {
	dir := t.TempDir()
	rot := obs.LogRotation{MaxFileBytes: 512, MaxBackups: 2, Retention: time.Hour, MaxTotalMB: 1}
	w, path, err := openLocalNodeLog(dir, rot)
	if err != nil {
		t.Fatalf("open local node log: %v", err)
	}
	if path != filepath.Join(dir, "logs", "node.log") {
		t.Fatalf("log path = %q", path)
	}
	line := []byte(strings.Repeat("n", 150) + "\n")
	for i := 0; i < 12; i++ {
		if _, err := w.Write(line); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("node.log missing: %v", err)
	}
	if info.Size() == 0 || info.Size() > rot.MaxFileBytes {
		t.Fatalf("node.log size = %d, want 0 < size <= %d", info.Size(), rot.MaxFileBytes)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("node.log.1 missing: %v", err)
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatalf("node.log.3 beyond maxBackups exists: %v", err)
	}
}
