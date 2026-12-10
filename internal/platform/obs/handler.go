package obs

import (
	"context"
	"log/slog"
	"strings"
)

// Context keys for log correlation (B5 traces may fill trace/span ids).
type ctxKey int

const (
	ctxKeyAgent ctxKey = iota
	ctxKeyTrace
	ctxKeySpan
)

// WithAgent attaches the agent id to log records written with ctx.
func WithAgent(ctx context.Context, agentID string) context.Context {
	return context.WithValue(ctx, ctxKeyAgent, agentID)
}

// WithTrace attaches trace/span ids to log records written with ctx.
func WithTrace(ctx context.Context, traceID, spanID string) context.Context {
	ctx = context.WithValue(ctx, ctxKeyTrace, traceID)
	return context.WithValue(ctx, ctxKeySpan, spanID)
}

// AgentFrom returns the agent id attached to ctx.
func AgentFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyAgent).(string); ok {
		return v
	}
	return ""
}

// TraceFrom returns (traceID, spanID) attached to ctx.
func TraceFrom(ctx context.Context) (string, string) {
	traceID, _ := ctx.Value(ctxKeyTrace).(string)
	spanID, _ := ctx.Value(ctxKeySpan).(string)
	return traceID, spanID
}

// Handler wraps a slog.Handler: injects the fixed obs-shape fields
// (component/agent_id/trace_id/span_id) and redacts sensitive attributes.
type Handler struct {
	next      slog.Handler
	component string
}

// NewHandler wraps next with the given component name ("hub"/"app"/...).
func NewHandler(next slog.Handler, component string) *Handler {
	if component == "" {
		component = "hub"
	}
	return &Handler{next: next, component: component}
}

// Enabled implements slog.Handler.
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle implements slog.Handler.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	r2 := r.Clone()
	r2.AddAttrs(slog.String("component", h.component))
	if agentID := AgentFrom(ctx); agentID != "" {
		r2.AddAttrs(slog.String("agent_id", agentID))
	}
	if traceID, spanID := TraceFrom(ctx); traceID != "" {
		r2.AddAttrs(slog.String("trace_id", traceID))
		if spanID != "" {
			r2.AddAttrs(slog.String("span_id", spanID))
		}
	}
	// Redact sensitive attributes (token/keys/headers/body) per obs-shape §2.
	r2.Attrs(func(a slog.Attr) bool {
		return true
	})
	redacted := redactRecord(r2)
	return h.next.Handle(ctx, redacted)
}

// WithAttrs implements slog.Handler.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{next: h.next.WithAttrs(attrs), component: h.component}
}

// WithGroup implements slog.Handler.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{next: h.next.WithGroup(name), component: h.component}
}

// redactRecord rebuilds a record with sensitive attr values replaced by "***".
func redactRecord(r slog.Record) slog.Record {
	out := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redactAttr(a))
		return true
	})
	return out
}

func redactAttr(a slog.Attr) slog.Attr {
	// Resolve nested groups first.
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		out := make([]slog.Attr, 0, len(group))
		for _, g := range group {
			out = append(out, redactAttr(g))
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(out...)}
	}
	if isSensitiveKey(a.Key) {
		return slog.String(a.Key, "***")
	}
	if a.Value.Kind() == slog.KindString && strings.Contains(strings.ToLower(a.Value.String()), "bearer ") {
		return slog.String(a.Key, "***")
	}
	return a
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	for _, needle := range []string{"token", "secret", "api_key", "apikey", "authorization", "password", "cookie", "credential"} {
		if strings.Contains(k, needle) {
			return true
		}
	}
	return false
}

var _ slog.Handler = (*Handler)(nil)
