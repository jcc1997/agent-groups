package runtime

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/protocol"
)

func fillProtocolAgentSpecForTest(t *testing.T, spec *protocol.AgentSpec) {
	t.Helper()
	v := reflect.ValueOf(spec).Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		name := v.Type().Field(i).Name
		switch f.Kind() {
		case reflect.String:
			f.SetString("v-" + name)
		case reflect.Int:
			f.SetInt(int64(10 + i))
		case reflect.Slice:
			if f.Type() != reflect.TypeOf([]protocol.Skill(nil)) {
				t.Fatalf("fill: unhandled slice field %s type %s", name, f.Type())
			}
			f.Set(reflect.ValueOf([]protocol.Skill{{ID: "s1", Title: "T", Description: "D", Content: "C"}}))
		default:
			t.Fatalf("fill: unhandled field %s kind %s; extend the shared field mapping test", name, f.Kind())
		}
	}
}

// TestDriverConfigCopiesAllSharedFields verifies the runtime→adapterproto
// boundary: every protocol.AgentSpec field lands in the driver config, with
// only the localized differences applied (current session, effective prompt,
// nested MCP/Limits, Env, Cwd/WorktreePath), and the on-disk config file stays
// free of prompts and secrets.
func TestDriverConfigCopiesAllSharedFields(t *testing.T) {
	worktree := t.TempDir()
	spec := AgentSpec{
		Cwd:          t.TempDir(),
		WorktreePath: worktree,
		Env:          map[string]string{"v-TokenEnv": "super-secret-token"},
	}
	fillProtocolAgentSpecForTest(t, &spec.AgentSpec)
	s := &agentSupervisor{
		spec:    spec,
		dir:     t.TempDir(),
		workDir: spec.Cwd,
	}
	cfg := s.driverConfig()

	wantShared := spec.AgentSpec
	wantShared.SessionID = "" // no live session yet; currentSessionID() is the source
	wantShared.SystemPrompt = effectiveInstructions(spec)
	if !reflect.DeepEqual(cfg.AgentSpec, wantShared) {
		t.Fatalf("driver config shared spec mismatch:\n got %+v\nwant %+v", cfg.AgentSpec, wantShared)
	}
	if cfg.Cwd != worktree {
		t.Fatalf("cfg.Cwd = %q, want worktree %q", cfg.Cwd, worktree)
	}
	if cfg.MCP.URL != spec.MCPURL || cfg.MCP.TokenEnv != spec.TokenEnv {
		t.Fatalf("cfg.MCP = %+v, want url=%q tokenEnv=%q", cfg.MCP, spec.MCPURL, spec.TokenEnv)
	}
	if cfg.Limits.TurnIdleTimeoutMs != spec.TurnTimeoutMs || cfg.Limits.FollowupQueueMax != spec.FollowupQueueMax {
		t.Fatalf("cfg.Limits = %+v, want TurnTimeoutMs=%d FollowupQueueMax=%d", cfg.Limits, spec.TurnTimeoutMs, spec.FollowupQueueMax)
	}
	if cfg.Env["v-TokenEnv"] != "super-secret-token" {
		t.Fatalf("cfg.Env missing token: %v", cfg.Env)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal adapter config: %v", err)
	}
	for _, forbidden := range []string{
		`"env"`, `"systemPrompt"`, `"guidance"`, `"skills"`,
		"super-secret-token", "v-SystemPrompt", "v-Guidance", "v-Skill",
	} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("adapter-config.json leaked %q: %s", forbidden, raw)
		}
	}
}
