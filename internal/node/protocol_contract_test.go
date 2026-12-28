package node

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/nodewire"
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

// TestRuntimeSpecCopiesAllSharedFields verifies the wire→Node→runtime boundary:
// every protocol.AgentSpec field reaches runtime.AgentSpec unchanged, and only
// the Node-local fields (workspace Cwd, token/git Env, empty WorktreePath) are
// added.
func TestRuntimeSpecCopiesAllSharedFields(t *testing.T) {
	exec, root := newExecutorForTest(t)
	wire := nodewire.AgentSpec{
		Token:             "tok-node",
		GitAuthorName:     "作者",
		GitAuthorEmail:    "a1@agents.local",
		GitCommitterName:  "提交者",
		GitCommitterEmail: "c1@agents.local",
	}
	fillProtocolAgentSpecForTest(t, &wire.AgentSpec)
	wire.TokenEnv = "MY_TOKEN_ENV"
	wire.Runtime = "fake"

	rspec, code, err := exec.runtimeSpec(wire)
	if err != nil || code != "" {
		t.Fatalf("runtimeSpec: code=%q err=%v", code, err)
	}
	if !reflect.DeepEqual(rspec.AgentSpec, wire.AgentSpec) {
		t.Fatalf("runtime shared AgentSpec mismatch:\n got %+v\nwant %+v", rspec.AgentSpec, wire.AgentSpec)
	}
	if rspec.Cwd != filepath.Join(root, "v-AgentID") {
		t.Fatalf("Cwd = %q, want node workspace dir", rspec.Cwd)
	}
	if rspec.WorktreePath != "" {
		t.Fatalf("WorktreePath = %q, want empty (Hub worktree never crosses the wire)", rspec.WorktreePath)
	}
	wantEnv := map[string]string{
		"MY_TOKEN_ENV":        "tok-node",
		"GIT_AUTHOR_NAME":     "作者",
		"GIT_AUTHOR_EMAIL":    "a1@agents.local",
		"GIT_COMMITTER_NAME":  "提交者",
		"GIT_COMMITTER_EMAIL": "c1@agents.local",
	}
	if !reflect.DeepEqual(rspec.Env, wantEnv) {
		t.Fatalf("Env = %v, want %v", rspec.Env, wantEnv)
	}
	raw, err := json.Marshal(rspec)
	if err != nil {
		t.Fatalf("marshal runtime spec: %v", err)
	}
	for _, forbidden := range []string{`"cwd"`, `"env"`, `"worktreePath"`, `"instructionDigest"`, "tok-node"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("runtime spec JSON leaked %q: %s", forbidden, raw)
		}
	}
}
