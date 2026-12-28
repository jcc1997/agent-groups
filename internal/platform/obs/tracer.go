package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// Tracer wraps the OTel SDK with a local JSONL file exporter (obs-shape §3):
// full sampling, no collector, no network exporter. It also provides W3C
// traceparent extract/inject helpers for HTTP/MCP and runtime propagation.
type Tracer struct {
	tp     *sdktrace.TracerProvider
	tracer oteltrace.Tracer
	prop   propagation.TextMapPropagator
	path   string
}

// Span is a thin span handle with map-based attributes (runtime-layer contract).
type Span struct {
	s oteltrace.Span
}

// Valid reports whether the handle wraps a real span.
func (s Span) Valid() bool { return s.s != nil }

// End sets final attributes and ends the span (must be called once).
func (s Span) End(attrs map[string]any) {
	if s.s == nil {
		return
	}
	s.s.SetAttributes(attrsToKeyValues(attrs)...)
	s.s.End()
}

// NewTracer builds a tracer exporting spans to <data>/obs/traces.jsonl (0600)
// with the default obs-shape rotation bounds.
func NewTracer(dataDir string) (*Tracer, error) {
	return NewTracerWithRotation(dataDir, LogRotation{})
}

// NewTracerWithRotation builds a tracer whose JSONL file rotates by size and
// is bounded by LogRotation (zero fields pick defaults).
func NewTracerWithRotation(dataDir string, rot LogRotation) (*Tracer, error) {
	path := filepath.Join(dataDir, "obs", "traces.jsonl")
	writer, err := NewRotatingWriterWithRotation(path, rot)
	if err != nil {
		return nil, err
	}
	exporter := &jsonLineExporter{path: path, writer: writer}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exporter)),
	)
	t := &Tracer{
		tp:     tp,
		tracer: tp.Tracer("agent-groups/hub"),
		prop:   propagation.TraceContext{},
		path:   path,
	}
	return t, nil
}

// Path returns the traces.jsonl path.
func (t *Tracer) Path() string { return t.path }

// Shutdown flushes and shuts down the exporter (hub shutdown path).
func (t *Tracer) Shutdown(ctx context.Context) error {
	if t == nil || t.tp == nil {
		return nil
	}
	return t.tp.Shutdown(ctx)
}

// Start creates a child span with attributes and returns the enriched context.
func (t *Tracer) Start(ctx context.Context, name string, attrs map[string]any) (context.Context, Span) {
	if t == nil || t.tracer == nil {
		return ctx, Span{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	next, span := t.tracer.Start(ctx, name, oteltrace.WithAttributes(attrsToKeyValues(attrs)...))
	return next, Span{s: span}
}

// StartSpan is the runtime-layer Tracer-compatible alias.
func (t *Tracer) StartSpan(ctx context.Context, name string, attrs map[string]any) (context.Context, Span) {
	return t.Start(ctx, name, attrs)
}

// Extract reads the W3C traceparent from incoming HTTP headers.
func (t *Tracer) Extract(ctx context.Context, r *http.Request) context.Context {
	if t == nil || r == nil {
		return ctx
	}
	return t.prop.Extract(ctx, propagation.HeaderCarrier(r.Header))
}

// Inject writes the W3C traceparent for ctx into the outgoing header.
func (t *Tracer) Inject(ctx context.Context, h http.Header) {
	if t == nil || h == nil {
		return
	}
	t.prop.Inject(ctx, propagation.HeaderCarrier(h))
}

// TraceparentFromContext returns the W3C traceparent string for ctx ("" if none).
func (t *Tracer) TraceparentFromContext(ctx context.Context) string {
	if t == nil || ctx == nil {
		return ""
	}
	if !oteltrace.SpanContextFromContext(ctx).IsValid() {
		return ""
	}
	header := http.Header{}
	t.prop.Inject(ctx, propagation.HeaderCarrier(header))
	return header.Get("traceparent")
}

// TraceIDFrom returns the hex trace id in ctx ("" if none).
func (t *Tracer) TraceIDFrom(ctx context.Context) string {
	if t == nil || ctx == nil {
		return ""
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.TraceID().String()
}

// SpanIDFrom returns the hex span id in ctx ("" if none).
func (t *Tracer) SpanIDFrom(ctx context.Context) string {
	if t == nil || ctx == nil {
		return ""
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.SpanID().String()
}

// ErrorStatus records err as the span error status.
func (s Span) ErrorStatus(err error) {
	if s.s == nil || err == nil {
		return
	}
	s.s.RecordError(err)
	s.s.SetAttributes(attribute.String("error.code", err.Error()))
}

// jsonLineExporter appends one JSON line per span to traces.jsonl through a
// persistent rotating writer (no per-export open/close).
type jsonLineExporter struct {
	mu     sync.Mutex
	path   string
	writer *RotatingWriter
}

// ExportSpans implements sdktrace.SpanExporter.
func (e *jsonLineExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	var buf bytes.Buffer
	for _, span := range spans {
		line := map[string]any{
			"trace_id":       span.SpanContext().TraceID().String(),
			"span_id":        span.SpanContext().SpanID().String(),
			"parent_span_id": span.Parent().SpanID().String(),
			"name":           span.Name(),
			"start":          span.StartTime().UTC().Format(time.RFC3339Nano),
			"end":            span.EndTime().UTC().Format(time.RFC3339Nano),
			"attributes":     attributesMap(span.Attributes()),
			"status":         spanStatus(span),
		}
		if span.Parent().SpanID().String() == "0000000000000000" {
			line["parent_span_id"] = ""
		}
		raw, err := json.Marshal(line)
		if err != nil {
			continue
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	if buf.Len() == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.writer == nil {
		return nil
	}
	_, err := e.writer.Write(buf.Bytes())
	return err
}

// Shutdown implements sdktrace.SpanExporter and closes the rotating writer.
func (e *jsonLineExporter) Shutdown(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.writer == nil {
		return nil
	}
	err := e.writer.Close()
	e.writer = nil
	return err
}

func spanStatus(span sdktrace.ReadOnlySpan) map[string]any {
	st := span.Status()
	code := "unset"
	switch st.Code {
	case 1:
		code = "error"
	case 2:
		code = "error"
	}
	if st.Code.String() == "Error" {
		code = "error"
	}
	out := map[string]any{"code": code}
	if st.Description != "" {
		out["message"] = st.Description
	}
	return out
}

func attributesMap(attrs []attribute.KeyValue) map[string]any {
	out := map[string]any{}
	for _, kv := range attrs {
		switch kv.Value.Type() {
		case attribute.STRING:
			out[string(kv.Key)] = kv.Value.AsString()
		case attribute.INT64:
			out[string(kv.Key)] = kv.Value.AsInt64()
		case attribute.FLOAT64:
			out[string(kv.Key)] = kv.Value.AsFloat64()
		case attribute.BOOL:
			out[string(kv.Key)] = kv.Value.AsBool()
		default:
			out[string(kv.Key)] = kv.Value.AsString()
		}
	}
	return out
}

func attrsToKeyValues(attrs map[string]any) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(attrs))
	for k, v := range attrs {
		switch val := v.(type) {
		case string:
			out = append(out, attribute.String(k, val))
		case int:
			out = append(out, attribute.Int(k, val))
		case int64:
			out = append(out, attribute.Int64(k, val))
		case float64:
			out = append(out, attribute.Float64(k, val))
		case bool:
			out = append(out, attribute.Bool(k, val))
		default:
			out = append(out, attribute.String(k, ""))
		}
	}
	return out
}

var _ = errors.New
