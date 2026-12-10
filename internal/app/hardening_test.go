package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestMCPQPSLimit(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.MCPQPS = 2 })
	leaderID, _, _ := env.createLeader("周")
	if _, toolErr := env.callTool(leaderID, "whoami", map[string]any{}); toolErr != nil {
		t.Fatalf("call 1: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "whoami", map[string]any{}); toolErr != nil {
		t.Fatalf("call 2: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "whoami", map[string]any{}); toolErr == nil || toolErr.Code != shared.CodeRateLimited {
		t.Fatalf("call 3: want RATE_LIMITED, got %v", toolErr)
	}
}

func TestMCPToolTimeout(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.MCPToolTimeout = 20 * time.Millisecond })
	leaderID, _, _ := env.createLeader("周")
	registerTool("test_sleep", "test-only slow tool", `{"type":"object","properties":{}}`,
		func(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
	defer delete(toolRegistry, "test_sleep")
	if _, toolErr := env.callTool(leaderID, "test_sleep", map[string]any{}); toolErr == nil || toolErr.Code != shared.CodeToolFailed || !toolErr.Retryable {
		t.Fatalf("slow tool: want retryable TOOL_FAILED, got %v", toolErr)
	}
}
