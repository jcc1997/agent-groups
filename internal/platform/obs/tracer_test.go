package obs

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
