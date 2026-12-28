package obs

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTracerExportsJSONLAndPropagatesTraceparent(t *testing.T) {
	dir := t.TempDir()
	tracer, err := NewTracer(dir)
	if err != nil {
		t.Fatalf("tracer: %v", err)
	}
	ctx, span := tracer.Start(context.Background(), "http.request", map[string]any{"method": "GET", "path": "/x"})
	span.End(map[string]any{"status": 200, "duration_ms": 1})
	if got := tracer.TraceIDFrom(ctx); got == "" {
		t.Fatalf("trace id missing")
	}
	traceparent := tracer.TraceparentFromContext(ctx)
	if !strings.HasPrefix(traceparent, "00-") {
		t.Fatalf("traceparent = %q", traceparent)
	}
	// W3C extraction: same trace id from an incoming header.
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("traceparent", traceparent)
	extracted := tracer.Extract(context.Background(), req)
	if got := tracer.TraceIDFrom(extracted); got != tracer.TraceIDFrom(ctx) {
		t.Fatalf("extracted trace id = %q, want %q", got, tracer.TraceIDFrom(ctx))
	}
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "obs", "traces.jsonl"))
	if err != nil {
		t.Fatalf("traces file: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(string(raw)), "\n")[0]), &rec); err != nil {
		t.Fatalf("decode span: %v (%q)", err, raw)
	}
	for _, key := range []string{"trace_id", "span_id", "name", "start", "end", "attributes", "status"} {
		if _, ok := rec[key]; !ok {
			t.Fatalf("span record missing %q: %v", key, rec)
		}
	}
	if rec["name"] != "http.request" {
		t.Fatalf("span name = %v", rec["name"])
	}
	attrs := rec["attributes"].(map[string]any)
	if attrs["method"] != "GET" || attrs["status"].(float64) != 200 {
		t.Fatalf("attrs = %v", attrs)
	}
	info, _ := os.Stat(filepath.Join(dir, "obs", "traces.jsonl"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("traces mode = %v", info.Mode().Perm())
	}
}

func TestTracerRotatesBySizeWithBackupCap(t *testing.T) {
	dir := t.TempDir()
	rot := LogRotation{MaxFileBytes: 700, MaxBackups: 2, Retention: time.Hour, MaxTotalMB: 1}
	tracer, err := NewTracerWithRotation(dir, rot)
	if err != nil {
		t.Fatalf("tracer: %v", err)
	}
	pad := strings.Repeat("p", 200)
	for i := 0; i < 12; i++ {
		_, span := tracer.Start(context.Background(), "http.request", map[string]any{"pad": pad})
		span.End(map[string]any{"status": 200})
	}
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	base := filepath.Join(dir, "obs", "traces.jsonl")
	info, err := os.Stat(base)
	if err != nil {
		t.Fatalf("active traces missing: %v", err)
	}
	if info.Size() == 0 || info.Size() > rot.MaxFileBytes {
		t.Fatalf("active traces size = %d, want 0 < size <= %d", info.Size(), rot.MaxFileBytes)
	}
	for i := 1; i <= rot.MaxBackups; i++ {
		if _, err := os.Stat(base + "." + strconv.Itoa(i)); err != nil {
			t.Fatalf("backup %d missing: %v", i, err)
		}
	}
	if _, err := os.Stat(base + "." + strconv.Itoa(rot.MaxBackups+1)); !os.IsNotExist(err) {
		t.Fatalf("backup beyond cap exists: %v", err)
	}
	for _, path := range traceFiles(t, base) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("invalid JSON line in %s: %v (%q)", path, err, line)
			}
			if rec["name"] != "http.request" {
				t.Fatalf("unexpected span record in %s: %v", path, rec)
			}
		}
	}
}

func TestTracerConcurrentExportWithRotation(t *testing.T) {
	dir := t.TempDir()
	rot := LogRotation{MaxFileBytes: 512, MaxBackups: 3, Retention: time.Hour, MaxTotalMB: 1}
	tracer, err := NewTracerWithRotation(dir, rot)
	if err != nil {
		t.Fatalf("tracer: %v", err)
	}
	pad := strings.Repeat("c", 80)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				_, span := tracer.Start(context.Background(), "tool.call", map[string]any{"g": g, "i": i, "pad": pad})
				span.End(nil)
			}
		}(g)
	}
	wg.Wait()
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	base := filepath.Join(dir, "obs", "traces.jsonl")
	for _, path := range traceFiles(t, base) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("invalid JSON line in %s after concurrent rotation: %v (%q)", path, err, line)
			}
		}
	}
}

func traceFiles(t *testing.T, base string) []string {
	t.Helper()
	out := []string{}
	entries, err := os.ReadDir(filepath.Dir(base))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), filepath.Base(base)) {
			continue
		}
		out = append(out, filepath.Join(filepath.Dir(base), e.Name()))
	}
	return out
}
