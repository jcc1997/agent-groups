package runtime

import (
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapters"
	"agent-groups/internal/runtime/adapters/opencode"
)

// TestTurnTimeoutSpecClampPerRuntime verifies the manager validates explicit
// per-agent turn timeout overrides the same way for every runtime: 30s minimum
// and OpenCode's 30m ceiling (so >175s values are preserved, not capped at the
// removed 175s non-OpenCode wall-clock limit).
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
		{"claude explicit 10m honored", adapters.RuntimeClaude, 600000, 600000},
		{"codex explicit 10m honored", adapters.RuntimeCodex, 600000, 600000},
		{"pi explicit 10m honored", adapters.RuntimePi, 600000, 600000},
		{"claude above ceiling clamps to 30m", adapters.RuntimeClaude, 2400000, ocMax},
		{"codex above ceiling clamps to 30m", adapters.RuntimeCodex, 2400000, ocMax},
		{"pi above ceiling clamps to 30m", adapters.RuntimePi, 2400000, ocMax},
		{"claude below min clamps to 30s", adapters.RuntimeClaude, 1000, 30000},
		{"codex below min clamps to 30s", adapters.RuntimeCodex, 1000, 30000},
		{"pi below min clamps to 30s", adapters.RuntimePi, 1000, 30000},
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
// default, explicit overrides pass through, and claude/codex/pi get no
// default whole-turn timeout (0 disables the timer) unless configured.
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
		{"claude default disabled", adapters.RuntimeClaude, 0, 0},
		{"codex default disabled", adapters.RuntimeCodex, 0, 0},
		{"pi default disabled", adapters.RuntimePi, 0, 0},
		{"claude explicit 45s preserved", adapters.RuntimeClaude, 45000, 45000},
		{"codex explicit 45s preserved", adapters.RuntimeCodex, 45000, 45000},
		{"pi explicit 45s preserved", adapters.RuntimePi, 45000, 45000},
		{"claude explicit 10m preserved", adapters.RuntimeClaude, 600000, 600000},
		{"codex explicit 10m preserved", adapters.RuntimeCodex, 600000, 600000},
		{"pi explicit 10m preserved", adapters.RuntimePi, 600000, 600000},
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
