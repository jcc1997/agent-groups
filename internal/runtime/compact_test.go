package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Compact on an unknown agent is a not-found error (not a silent success).
func TestManagerCompactUnknownAgent(t *testing.T) {
	m := newTestManager(t, nil)
	err := m.Compact(context.Background(), "ag-does-not-exist")
	if err == nil {
		t.Fatalf("Compact unknown agent = nil, want error")
	}
	if got := CodeOf(err); got != CodeAgentNotFound {
		t.Fatalf("Compact unknown agent code = %q, want %s", got, CodeAgentNotFound)
	}
}

// Non-codex adapters (claude/opencode/pi/dsh) report ErrUnsupported for the
// Compact capability (#54 C1).
func TestManagerCompactUnsupportedForNonCodexRuntime(t *testing.T) {
	installFakeCLI(t, fakeClaudeBin, "claude")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const id = "ag-compact-claude"
	if err := m.Spawn(ctx, specFor("claude", id)); err != nil {
		t.Fatalf("Spawn(claude): %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == id })
	if err := m.Compact(ctx, id); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Compact(claude) = %v, want ErrUnsupported", err)
	}
}

// The fake runtime exposes a controllable Compact capability for C2 tests:
// default success, "fail" -> explicit error, "unsupported" -> ErrUnsupported.
func TestManagerCompactFakeRuntimeModes(t *testing.T) {
	cases := []struct {
		name      string
		knob      string
		wantUnsup bool
		wantErr   bool
	}{
		{name: "success"},
		{name: "fail", knob: "fail", wantErr: true},
		{name: "unsupported", knob: "unsupported", wantUnsup: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t, nil)
			sink := newEventSink(m)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			spec := specFor("fake", "ag-compact-fake-"+tc.name)
			if tc.knob != "" {
				spec.Env["AG_FAKE_COMPACT"] = tc.knob
			}
			if err := m.Spawn(ctx, spec); err != nil {
				t.Fatalf("Spawn(fake): %v", err)
			}
			sink.waitFor(t, 5*time.Second, func(ev Event) bool {
				return ev.Type == EventReady && ev.AgentID == spec.AgentID
			})
			err := m.Compact(ctx, spec.AgentID)
			switch {
			case tc.wantUnsup:
				if !errors.Is(err, ErrUnsupported) {
					t.Fatalf("Compact = %v, want ErrUnsupported", err)
				}
			case tc.wantErr:
				if err == nil {
					t.Fatalf("Compact = nil, want error")
				}
			default:
				if err != nil {
					t.Fatalf("Compact = %v, want nil", err)
				}
			}
		})
	}
}

// The codex adapter is the first runtime with a real Compact capability: a
// Manager Compact drives thread/compact/start -> thread/compacted end to end.
func TestManagerCompactCodex(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const id = "ag-compact-codex"
	if err := m.Spawn(ctx, specFor("codex", id)); err != nil {
		t.Fatalf("Spawn(codex): %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == id })
	if err := m.Compact(ctx, id); err != nil {
		t.Fatalf("Compact(codex) = %v, want nil", err)
	}
}
