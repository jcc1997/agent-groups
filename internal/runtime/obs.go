package runtime

import (
	"context"
	"log/slog"
)

// Runtime-side observability hooks, part of the D5 obs contract (obs-shape §3/§7).
//
// The runtime layer does not own the OTel SDK or exporter (hub-backend does).
// Instead the manager accepts a Tracer implementation and creates the
// `runtime.send` sub-span around each delivery; the hub's implementation wires
// it to the local OTel file exporter. A nil Tracer is a no-op so tests and
// non-observed deployments pay nothing.
//
// Span ownership for the other D5 spans:
//   - `agent.turn`  : app layer (it owns room.id/delivery.id/turn outcome);
//   - `runtime.send`: runtime layer (this file);
//   - `tool.call`/`http.request`/`delivery.flush`/`autogit.commit`: hub/app.
//
// Trace propagation: the delivery layer puts a W3C traceparent on the context
// (ManagerDeps.TraceparentFromContext); the manager forwards it in the driver /
// DSH `deliver` frame and tags the resulting runtime events with it so the app
// can write one trace id in turn records. Vendor CLIs/MCP clients cannot always
// attach the header, in which case the app marks `trace.degraded=true`
// (obs-shape §3).

// traceparentContextKey carries the W3C traceparent string on a context inside
// the runtime layer (the hub-side Tracer keeps its own context keys).
type traceparentContextKey struct{}

// traceparentFromContextValue is used by the DSH/driver send paths when no
// ManagerDeps.TraceparentFromContext hook is configured.
func traceparentFromContextValue(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if value, ok := ctx.Value(traceparentContextKey{}).(string); ok {
		return value
	}
	return ""
}

// Span is one observability span handle. End must be called exactly once.
type Span interface {
	End(attributes map[string]any)
}

// Tracer creates spans for runtime-layer operations.
type Tracer interface {
	StartSpan(ctx context.Context, name string, attributes map[string]any) (context.Context, Span)
}

// noopSpan is the do-nothing span used when no Tracer is configured.
type noopSpan struct{}

func (noopSpan) End(map[string]any) {}

// startSpan creates a span through deps.Tracer (no-op when unset) and returns
// the possibly enriched context.
func (m *Manager) startSpan(ctx context.Context, name string, attributes map[string]any) (context.Context, Span) {
	if m == nil || m.deps.Tracer == nil {
		return ctx, noopSpan{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	next, span := m.deps.Tracer.StartSpan(ctx, name, attributes)
	if span == nil {
		span = noopSpan{}
	}
	return next, span
}

// traceparentFromContext returns the W3C traceparent the hub attached to ctx.
func (m *Manager) traceparentFromContext(ctx context.Context) string {
	if m == nil || m.deps.TraceparentFromContext == nil || ctx == nil {
		return ""
	}
	return m.deps.TraceparentFromContext(ctx)
}

// logComponent returns a logger scoped to one component name (D5 §4 fields are
// injected by the hub's slog handler; the runtime only sets component/agent).
func (m *Manager) logComponent(component string) *slog.Logger {
	if m == nil || m.log == nil {
		return slog.Default().With("component", component)
	}
	return m.log.With("component", component)
}
