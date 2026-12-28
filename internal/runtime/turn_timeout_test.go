package runtime

import (
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapters"
	"agent-groups/internal/runtime/adapters/opencode"
)

// TestTurnTimeoutSpecClampPerRuntime verifies the manager validates explicit
// per-agent turn timeout overrides per runtime: OpenCode allows up to its 30m
// idle-timeout ceiling (so >175s values are not silently capped), while the
// hard wall-clock runtimes keep their existing 30s..175s clamp.
func TestTurnTimeoutSpecClampPerRuntime(t *testing.T) {
	m := &Manager{log: testLogger()}
	ocMax := int(opencode.MaxTurnTimeout / time.Millisecond)
	cases := []struct {
		name    string
		runtime string
		in      int
		want    int
	}{
		{"opencode below min clamps to 30s", adapters.RuntimeOpencode, 1000, 30000},
		{"opencode explicit 10m honored", adapters.RuntimeOpencode, 600000, 600000},
		{"opencode explicit at ceiling", adapters.RuntimeOpencode, ocMax, ocMax},
		{"opencode above ceiling clamps to 30m", adapters.RuntimeOpencode, 2400000, ocMax},
		{"claude legacy 175s ceiling retained", adapters.RuntimeClaude, 600000, 175000},
		{"codex legacy 175s ceiling retained", adapters.RuntimeCodex, 600000, 175000},
		{"pi legacy 175s ceiling retained", adapters.RuntimePi, 600000, 175000},
		{"claude legacy 30s min retained", adapters.RuntimeClaude, 1000, 30000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := AgentSpec{
				AgentSpec: protocol.AgentSpec{
					AgentID:       "ag-timeout",
					Runtime:       tc.runtime,
					TurnTimeoutMs: tc.in,
				},
			}
			if err := m.validateSpec(&spec); err != nil {
				t.Fatalf("validateSpec: %v", err)
			}
			if spec.TurnTimeoutMs != tc.want {
				t.Fatalf("TurnTimeoutMs = %d, want %d", spec.TurnTimeoutMs, tc.want)
			}
		})
	}
}

// TestDriverConfigTurnIdleTimeout validates the in-memory driver config the
// supervisor hands to the adapter: OpenCode gets its own 10m idle-timeout
// default, overrides pass through, and the other drivers keep their 170s
// default unchanged.
func TestDriverConfigTurnIdleTimeout(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name        string
		runtime     string
		specTimeout int
		want        int
	}{
		{"opencode default idle budget", adapters.RuntimeOpencode, 0, int(opencode.DefaultTurnTimeout / time.Millisecond)},
		{"opencode explicit override", adapters.RuntimeOpencode, 900000, 900000},
		{"claude default unchanged", adapters.RuntimeClaude, 0, 170000},
		{"claude explicit override unchanged", adapters.RuntimeClaude, 45000, 45000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sup := &agentSupervisor{
				spec: AgentSpec{
					AgentSpec: protocol.AgentSpec{
						AgentID:       "ag-timeout",
						Runtime:       tc.runtime,
						TurnTimeoutMs: tc.specTimeout,
					},
				},
				dir:     dir,
				workDir: dir,
			}
			cfg := sup.driverConfig()
			if cfg.Limits.TurnIdleTimeoutMs != tc.want {
				t.Fatalf("Limits.TurnIdleTimeoutMs = %d, want %d", cfg.Limits.TurnIdleTimeoutMs, tc.want)
			}
		})
	}
}
