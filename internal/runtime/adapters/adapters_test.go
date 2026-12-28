package adapters_test

import (
	"testing"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters"
)

// TestNewDriver checks the in-process driver factory used by the manager
// (D2 v0.3 §1.1): codex/claude/pi/opencode construct drivers, dsh/fake/unknown do not.
func TestNewDriver(t *testing.T) {
	for _, runtimeName := range []string{adapters.RuntimeCodex, adapters.RuntimeClaude, adapters.RuntimePi, adapters.RuntimeOpencode} {
		driver, err := adapters.NewDriver(runtimeName, adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID: "ag-test",
				Runtime: runtimeName,
			},
			Cwd: t.TempDir(),
		})
		if err != nil || driver == nil {
			t.Fatalf("NewDriver(%q) = %v, %v; want a driver", runtimeName, driver, err)
		}
	}
	for _, runtimeName := range []string{adapters.RuntimeDSH, "fake", "bogus", ""} {
		if driver, err := adapters.NewDriver(runtimeName, adapterproto.Config{}); err == nil || driver != nil {
			t.Fatalf("NewDriver(%q) should not construct a driver, got %v, %v", runtimeName, driver, err)
		}
	}
}
