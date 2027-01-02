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

// Runtimes without a compact capability (claude/pi/dsh) still report
// ErrUnsupported (#54 C1; opencode gained compact in #146).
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

// #146: the opencode adapter gained compact (POST /api/session/{id}/compact ->
// session.compaction.ended). Manager Compact drives it end to end instead of
// ErrUnsupported; the fake opencode server emits the compaction events.
func TestManagerCompactOpencode(t *testing.T) {
	installFakeCLI(t, fakeOpencodeBin, "opencode")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const id = "ag-compact-opencode"
	if err := m.Spawn(ctx, specFor("opencode", id)); err != nil {
		t.Fatalf("Spawn(opencode): %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == id })
	if err := m.Compact(ctx, id); err != nil {
		t.Fatalf("Compact(opencode) = %v, want nil", err)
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

// Compaction can outlive the short delivery RequestTimeout (codex allows 3m).
// Compact must wait on its own longer budget instead of timing out a healthy
// compaction that is still running.
func TestManagerCompactUsesCompactTimeoutNotRequestTimeout(t *testing.T) {
	if DefaultCompactTimeout < 4*time.Minute {
		t.Fatalf("DefaultCompactTimeout = %s, want >= 4m (codex compactTimeout is 3m)", DefaultCompactTimeout)
	}
	installFakeCLI(t, fakeCodexBin, "codex")
	t.Setenv("FAKE_CODEX_COMPACT_HOLD_MS", "400")
	m := newTestManager(t, func(d *ManagerDeps) {
		d.RequestTimeout = 100 * time.Millisecond
		d.CompactTimeout = 3 * time.Second
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const id = "ag-compact-slow"
	if err := m.Spawn(ctx, specFor("codex", id)); err != nil {
		t.Fatalf("Spawn(codex): %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == id })
	if err := m.Compact(ctx, id); err != nil {
		t.Fatalf("Compact = %v, want nil (must wait with CompactTimeout, not RequestTimeout)", err)
	}
}
