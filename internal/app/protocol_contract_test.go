package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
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

// TestSpecToWireCopiesAllSharedFields verifies the Hub→wire boundary: every
// protocol.AgentSpec field reaches nodewire unchanged (no hand-copied list to
// forget), local fields never cross, and only Token/git identity are mapped
// from Env.
func TestSpecToWireCopiesAllSharedFields(t *testing.T) {
	spec := runtime.AgentSpec{
		Cwd:               "/hub/local/agents/a/work",
		WorktreePath:      "/hub/local/worktree",
		InstructionDigest: "digest-local",
		Env: map[string]string{
			"v-TokenEnv":          "tok-abc",
			"GIT_AUTHOR_NAME":     "作者",
			"GIT_AUTHOR_EMAIL":    "a1@agents.local",
			"GIT_COMMITTER_NAME":  "提交者",
			"GIT_COMMITTER_EMAIL": "c1@agents.local",
		},
	}
	fillProtocolAgentSpecForTest(t, &spec.AgentSpec)

	wire, err := specToWire(spec)
	if err != nil {
		t.Fatalf("specToWire: %v", err)
	}
	if !reflect.DeepEqual(wire.AgentSpec, spec.AgentSpec) {
		t.Fatalf("wire shared AgentSpec mismatch:\n got %+v\nwant %+v", wire.AgentSpec, spec.AgentSpec)
	}
	if wire.Token != "tok-abc" || wire.GitAuthorName != "作者" || wire.GitAuthorEmail != "a1@agents.local" ||
		wire.GitCommitterName != "提交者" || wire.GitCommitterEmail != "c1@agents.local" {
		t.Fatalf("wire token/git mapping = %q/%q/%q/%q/%q", wire.Token, wire.GitAuthorName, wire.GitAuthorEmail, wire.GitCommitterName, wire.GitCommitterEmail)
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal wire spec: %v", err)
	}
	for _, forbidden := range []string{
		`"cwd"`, `"worktreePath"`, `"env"`, `"instructionDigest"`,
		"/hub/local/agents/a/work", "/hub/local/worktree", "digest-local",
	} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("hub.agent.start spec leaked %q: %s", forbidden, raw)
		}
	}

	// Empty TokenEnv falls back to AG_AGENT_TOKEN on the wire.
	fallback := runtime.AgentSpec{Env: map[string]string{"AG_AGENT_TOKEN": "tok-fallback"}}
	fallback.AgentID, fallback.Runtime = "a2", "fake"
	wire2, err := specToWire(fallback)
	if err != nil {
		t.Fatalf("specToWire fallback token env: %v", err)
	}
	if wire2.TokenEnv != "AG_AGENT_TOKEN" || wire2.Token != "tok-fallback" {
		t.Fatalf("fallback token env mapping = %q/%q", wire2.TokenEnv, wire2.Token)
	}
}
