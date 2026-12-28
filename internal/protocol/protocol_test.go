package protocol_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
	"agent-groups/internal/runtime/adapterproto"
)

// fillAgentSpec sets every protocol.AgentSpec field to a distinct non-zero
// value via reflection, so a newly added field is exercised automatically.
func fillAgentSpec(t *testing.T, spec *protocol.AgentSpec) {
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
				t.Fatalf("fillAgentSpec: unhandled slice field %s type %s", name, f.Type())
			}
			f.Set(reflect.ValueOf([]protocol.Skill{{ID: "skill-1", Title: "T", Description: "D", Content: "C"}}))
		default:
			t.Fatalf("fillAgentSpec: unhandled field %s kind %s; extend the mapping test", name, f.Kind())
		}
	}
}

// collectStructFields returns every direct field name of a struct type (not
// descending into embedded structs).
func collectStructFields(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		out[f.Name] = f.Type
	}
	return out
}

// TestSharedAgentSpecFieldsMatchAcrossBoundaries is the exhaustive mapping
// guard for AgentSpec: every protocol.AgentSpec field must be present with the
// same type on runtime.AgentSpec, nodewire.AgentSpec and adapterproto.Config,
// and each boundary may declare only its documented local fields besides the
// embedded protocol.AgentSpec.
func TestSharedAgentSpecFieldsMatchAcrossBoundaries(t *testing.T) {
	protoType := reflect.TypeOf(protocol.AgentSpec{})
	protoFields := collectStructFields(protoType)

	forbiddenShared := []string{
		"Cwd", "Env", "WorktreePath", "InstructionDigest",
		"Token", "GitAuthorName", "GitAuthorEmail", "GitCommitterName", "GitCommitterEmail",
	}
	for _, name := range forbiddenShared {
		if _, ok := protoFields[name]; ok {
			t.Errorf("protocol.AgentSpec must not carry boundary-local field %q", name)
		}
	}

	boundaries := []struct {
		name  string
		typ   reflect.Type
		local map[string]bool
	}{
		{
			name: "runtime.AgentSpec",
			typ:  reflect.TypeOf(runtime.AgentSpec{}),
			local: map[string]bool{
				"Cwd": true, "Env": true, "WorktreePath": true, "InstructionDigest": true,
			},
		},
		{
			name: "nodewire.AgentSpec",
			typ:  reflect.TypeOf(nodewire.AgentSpec{}),
			local: map[string]bool{
				"Token": true, "GitAuthorName": true, "GitAuthorEmail": true,
				"GitCommitterName": true, "GitCommitterEmail": true,
			},
		},
		{
			name: "adapterproto.Config",
			typ:  reflect.TypeOf(adapterproto.Config{}),
			local: map[string]bool{
				"Cwd": true, "Env": true, "MCP": true, "Limits": true,
				"RuntimeBin": true, "RuntimeArgs": true, "WorktreePath": true,
			},
		},
	}
	for _, b := range boundaries {
		embedded, ok := b.typ.FieldByName("AgentSpec")
		if !ok || embedded.Type != protoType || !embedded.Anonymous {
			t.Errorf("%s must embed protocol.AgentSpec anonymously (got %+v ok=%v)", b.name, embedded, ok)
		}
		for name, typ := range protoFields {
			f, ok := b.typ.FieldByName(name)
			if !ok {
				t.Errorf("%s is missing shared field %q; embed protocol.AgentSpec instead of hand-copying", b.name, name)
				continue
			}
			if f.Type != typ {
				t.Errorf("%s.%s type = %s, want %s", b.name, name, f.Type, typ)
			}
		}
		for name := range collectStructFields(b.typ) {
			if name == "AgentSpec" {
				continue
			}
			if !b.local[name] {
				t.Errorf("%s declares non-local field %q; shared fields belong in protocol.AgentSpec (or extend the reviewed local allowlist)", b.name, name)
			}
		}
		// No boundary may expose another boundary's local fields by promotion.
		for _, name := range []string{"Cwd", "Env", "WorktreePath", "InstructionDigest"} {
			if _, ok := b.typ.FieldByName(name); ok && b.name != "runtime.AgentSpec" && b.name != "adapterproto.Config" {
				t.Errorf("%s unexpectedly exposes %q", b.name, name)
			}
		}
	}

	// nodewire.AgentSpec in particular must never carry Hub/Node local state.
	for _, name := range []string{"Cwd", "Env", "WorktreePath", "InstructionDigest"} {
		if _, ok := reflect.TypeOf(nodewire.AgentSpec{}).FieldByName(name); ok {
			t.Errorf("nodewire.AgentSpec must not expose %q", name)
		}
	}
}

func TestEventTypeAndSkillAreSharedAliases(t *testing.T) {
	if reflect.TypeOf(protocol.Event{}) != reflect.TypeOf(runtime.Event{}) ||
		reflect.TypeOf(protocol.Event{}) != reflect.TypeOf(nodewire.AgentEvent{}) {
		t.Fatalf("protocol.Event, runtime.Event and nodewire.AgentEvent must be the same type")
	}
	if reflect.TypeOf(protocol.Skill{}) != reflect.TypeOf(runtime.Skill{}) ||
		reflect.TypeOf(protocol.Skill{}) != reflect.TypeOf(nodewire.Skill{}) ||
		reflect.TypeOf(protocol.Skill{}) != reflect.TypeOf(adapterproto.Skill{}) {
		t.Fatalf("protocol.Skill must be aliased by runtime/nodewire/adapterproto")
	}
	if reflect.TypeOf(protocol.EventReady) != reflect.TypeOf(runtime.EventReady) ||
		reflect.TypeOf(protocol.EventReady) != reflect.TypeOf(nodewire.EventReady) {
		t.Fatalf("event constants must share one type")
	}
	if runtime.EventReady != nodewire.EventReady || runtime.EventTurnFinished != nodewire.EventTurnFinished {
		t.Fatalf("event constant values drifted")
	}
}

func jsonKeySet(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode JSON object: %v\n%s", err, raw)
	}
	return m
}

func expectedJSONKeys(t *testing.T, typ reflect.Type, extra ...string) []string {
	t.Helper()
	var keys []string
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			t.Errorf("protocol.%s field %s has no JSON tag", typ.Name(), typ.Field(i).Name)
			continue
		}
		keys = append(keys, strings.Split(tag, ",")[0])
	}
	return append(keys, extra...)
}

// TestWireAgentSpecJSONContract pins the v1 wire JSON: every protocol field is
// present with its v1 name when set, Token and the four git identity fields are
// additive, and Hub/Node-local fields (cwd/worktreePath/env/instructionDigest)
// never appear.
func TestWireAgentSpecJSONContract(t *testing.T) {
	var shared protocol.AgentSpec
	fillAgentSpec(t, &shared)
	wire := nodewire.AgentSpec{
		AgentSpec:         shared,
		Token:             "tok-123",
		GitAuthorName:     "AI",
		GitAuthorEmail:    "ai@agents.local",
		GitCommitterName:  "AI",
		GitCommitterEmail: "ai@agents.local",
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal wire AgentSpec: %v", err)
	}
	got := jsonKeySet(t, raw)
	wantKeys := expectedJSONKeys(t, reflect.TypeOf(protocol.AgentSpec{}),
		"token", "gitAuthorName", "gitAuthorEmail", "gitCommitterName", "gitCommitterEmail")
	want := map[string]bool{}
	for _, k := range wantKeys {
		want[k] = true
		if _, ok := got[k]; !ok {
			t.Errorf("wire AgentSpec JSON missing field %q: %s", k, raw)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("wire AgentSpec JSON has unexpected field %q: %s", k, raw)
		}
	}
	for _, forbidden := range []string{`"cwd"`, `"worktreePath"`, `"env"`, `"instructionDigest"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("wire AgentSpec JSON leaked local field %s: %s", forbidden, raw)
		}
	}
	// The wire round-trips into the neutral DTO unchanged.
	var back nodewire.AgentSpec
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal wire AgentSpec: %v", err)
	}
	if !reflect.DeepEqual(back, wire) {
		t.Fatalf("wire AgentSpec roundtrip mismatch:\n got %+v\nwant %+v", back, wire)
	}
}

// TestRuntimeAgentSpecJSONNeverLeaksLocalFields proves runtime.AgentSpec's
// local fields (Cwd/Env/WorktreePath/InstructionDigest) are json:"-" and that
// shared fields serialize with the same v1 names.
func TestRuntimeAgentSpecJSONNeverLeaksLocalFields(t *testing.T) {
	spec := runtime.AgentSpec{
		Cwd:               "/hub/local/work",
		Env:               map[string]string{"AG_AGENT_TOKEN": "secret-token-value"},
		WorktreePath:      "/hub/local/worktree",
		InstructionDigest: "digest-secret",
	}
	fillAgentSpec(t, &spec.AgentSpec)
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal runtime AgentSpec: %v", err)
	}
	got := jsonKeySet(t, raw)
	wantKeys := expectedJSONKeys(t, reflect.TypeOf(protocol.AgentSpec{}))
	if len(got) != len(wantKeys) {
		t.Fatalf("runtime AgentSpec JSON keys = %v, want exactly %v: %s", got, wantKeys, raw)
	}
	for _, k := range wantKeys {
		if _, ok := got[k]; !ok {
			t.Errorf("runtime AgentSpec JSON missing shared field %q", k)
		}
	}
	for _, leaked := range []string{
		`"cwd"`, `"env"`, `"worktreePath"`, `"instructionDigest"`,
		"/hub/local/work", "/hub/local/worktree", "secret-token-value", "digest-secret",
	} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("runtime AgentSpec JSON leaked %q: %s", leaked, raw)
		}
	}
}

// TestAdapterConfigJSONDiskShape pins the D2 §4 adapter-config.json shape and
// proves prompts, skills and Env secrets never reach the file.
func TestAdapterConfigJSONDiskShape(t *testing.T) {
	cfg := adapterproto.Config{
		Cwd:          "/data/agents/a1/work",
		MCP:          adapterproto.MCP{URL: "http://127.0.0.1:4517/mcp", TokenEnv: "AG_AGENT_TOKEN"},
		Limits:       adapterproto.Limits{TurnIdleTimeoutMs: 170000, FollowupQueueMax: 20},
		RuntimeBin:   "/usr/bin/codex",
		RuntimeArgs:  []string{"--flag"},
		WorktreePath: "/data/worktrees/a1",
		Env:          map[string]string{"AG_AGENT_TOKEN": "super-secret-token", "PROVIDER_KEY": "provider-key-secret"},
	}
	fillAgentSpec(t, &cfg.AgentSpec)
	// Local fields override the fill values for a realistic config document.
	cfg.AgentSpec.TokenEnv = "AG_AGENT_TOKEN"
	cfg.AgentSpec.SystemPrompt = "SECRET-SYSTEM-PROMPT"
	cfg.AgentSpec.Guidance = "SECRET-GUIDANCE"
	cfg.AgentSpec.Skills = []protocol.Skill{{ID: "s1", Title: "T", Description: "D", Content: "SECRET-SKILL-CONTENT"}}

	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal adapter config: %v", err)
	}
	got := jsonKeySet(t, raw)
	wantKeys := []string{
		"agentId", "runtime", "model", "provider", "cwd", "sessionId", "permissionMode",
		"mcp", "limits", "tokenEnv", "runtimeBin", "runtimeArgs", "role", "leaderId",
		"roleTemplate", "projectId", "worktreePath", "branch", "maxNiuma",
	}
	want := map[string]bool{}
	for _, k := range wantKeys {
		want[k] = true
		if _, ok := got[k]; !ok {
			t.Errorf("adapter-config.json missing field %q: %s", k, raw)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("adapter-config.json has unexpected field %q: %s", k, raw)
		}
	}
	for _, leaked := range []string{
		"env", "systemPrompt", "guidance", "skills", "mcpUrl", "skillMode",
		"instructionDigest",
		"super-secret-token", "provider-key-secret", "SECRET-SYSTEM-PROMPT", "SECRET-GUIDANCE", "SECRET-SKILL-CONTENT",
	} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("adapter-config.json leaked %q: %s", leaked, raw)
		}
	}

	// The old disk shape still decodes into Config (promoted shared fields +
	// local nested MCP/Limits), and the in-memory-only fields stay empty.
	legacy := `{"agentId":"a1","runtime":"codex","model":"m1","provider":"p1","cwd":"/w",` +
		`"sessionId":"s1","permissionMode":"workspace-write","mcp":{"url":"http://u/mcp","tokenEnv":"T"},` +
		`"limits":{"turnIdleTimeoutMs":170000,"followupQueueMax":20},"tokenEnv":"T","role":"leader",` +
		`"leaderId":"l1","roleTemplate":"leader","projectId":"p1","worktreePath":"/wt","branch":"b1","maxNiuma":3}`
	var decoded adapterproto.Config
	if err := json.Unmarshal([]byte(legacy), &decoded); err != nil {
		t.Fatalf("decode legacy adapter-config.json: %v", err)
	}
	if decoded.AgentID != "a1" || decoded.Runtime != "codex" || decoded.Model != "m1" ||
		decoded.Provider != "p1" || decoded.Cwd != "/w" || decoded.SessionID != "s1" ||
		decoded.PermissionMode != "workspace-write" || decoded.TokenEnv != "T" ||
		decoded.Role != "leader" || decoded.LeaderID != "l1" || decoded.RoleTemplate != "leader" ||
		decoded.ProjectID != "p1" || decoded.WorktreePath != "/wt" || decoded.Branch != "b1" ||
		decoded.MaxNiuma != 3 || decoded.MCP.URL != "http://u/mcp" || decoded.MCP.TokenEnv != "T" ||
		decoded.Limits.TurnIdleTimeoutMs != 170000 || decoded.Limits.FollowupQueueMax != 20 {
		t.Fatalf("decoded legacy adapter config mismatch: %+v", decoded)
	}
	if decoded.Env != nil || decoded.SystemPrompt != "" || decoded.Guidance != "" || len(decoded.Skills) != 0 {
		t.Fatalf("legacy adapter config unexpectedly populated in-memory-only fields: %+v", decoded)
	}
}
