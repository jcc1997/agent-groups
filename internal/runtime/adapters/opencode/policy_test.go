package opencode

import (
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapterproto"
)

func TestClassifyProviderError(t *testing.T) {
	cases := []struct {
		name      string
		err       opencodeError
		wantCode  string
		retryable bool
	}{
		{"free-limit", opencodeError{Type: "provider.free-limit", Message: "Free usage limit reached", Status: 429}, "TURN_FAILED", true},
		{"quota", opencodeError{Type: "provider.quota", Message: "quota exhausted", Status: 429}, "TURN_FAILED", true},
		{"rate", opencodeError{Type: "provider.rate-limit", Message: "rate limit", Status: 429}, "TURN_FAILED", true},
		{"auth", opencodeError{Type: "provider.auth", Message: "This API key has expired", Status: 401}, "AUTH_REQUIRED", false},
		{"forbidden", opencodeError{Type: "provider.error", Message: "forbidden", Status: 403}, "AUTH_REQUIRED", false},
		{"model", opencodeError{Type: "provider.model-not-found", Message: "Model unavailable", Status: 404}, "RUNTIME_VERSION_UNSUPPORTED", false},
		{"unknown", opencodeError{Type: "provider.error", Message: "boom", Status: 500}, "TURN_FAILED", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, retryable := classifyProviderError(&tc.err)
			if code != tc.wantCode || retryable != tc.retryable {
				t.Fatalf("classifyProviderError(%+v) = (%q,%v), want (%q,%v)", tc.err, code, retryable, tc.wantCode, tc.retryable)
			}
		})
	}
	if code, retryable := classifyProviderError(nil); code != "TURN_FAILED" || retryable {
		t.Fatalf("nil error = (%q,%v)", code, retryable)
	}
}

func TestBuildPermissionRules(t *testing.T) {
	cwd := "/tmp/agent/work"
	rules := buildPermissionRules("workspace-write", cwd)
	has := func(action, resource, effect string) bool {
		for _, r := range rules {
			if r.Action == action && r.Resource == resource && r.Effect == effect {
				return true
			}
		}
		return false
	}
	if !has("*", "*", "allow") {
		t.Fatalf("ruleset missing baseline allow: %+v", rules)
	}
	for _, want := range [][3]string{
		{"read", "*hub.log*", "deny"},
		{"read", "*hub-data*", "deny"},
		{"read", "*/.agent-groups*", "deny"},
		{"read", "*auth.json*", "deny"},
		{"read", "*opencode.db*", "deny"},
		{"read", "*.env", "ask"},
		{"bash", "*", "ask"},
		{"edit", "*", "ask"},
		{"platform_*", "*", "allow"},
	} {
		if !has(want[0], want[1], want[2]) {
			t.Fatalf("workspace-write ruleset missing %v: %+v", want, rules)
		}
	}
	for _, action := range []string{"edit", "write", "bash", "shell"} {
		if has(action, "*", "ask") {
			continue
		}
		t.Fatalf("read-only ruleset should not route %s through ask", action)
	}
	readonly := buildPermissionRules("read-only", cwd)
	for _, action := range []string{"edit", "write", "bash", "shell"} {
		found := false
		for _, r := range readonly {
			if r.Action == action && r.Effect == "deny" {
				found = true
			}
		}
		if !found {
			t.Fatalf("read-only ruleset missing deny for %s: %+v", action, readonly)
		}
	}
	full := buildPermissionRules("danger-full-access", cwd)
	for _, r := range full {
		if r.Effect == "ask" && r.Action != "read" {
			t.Fatalf("danger-full-access ruleset should not ask for %q: %+v", r.Action, full)
		}
	}
	for _, r := range readonly {
		_ = r
	}
}

func TestPermissionDecision(t *testing.T) {
	cwd := "/tmp/agent/work"
	cases := []struct {
		name     string
		mode     string
		action   string
		resource string
		want     string
	}{
		{"platform tool allowed", "", "platform_room_say", "room_say", "once"},
		{"platform namespace allowed", "workspace-write", "mcp__platform__whoami", "{}", "once"},
		{"question allowed", "", "question", "which?", "once"},
		{"workspace read allowed", "", "read", cwd + "/README.md", "once"},
		{"relative read allowed", "", "read", "src/main.go", "once"},
		{"read outside workspace rejected", "", "read", "/etc/hosts", "reject"},
		{"hub.log rejected", "", "read", cwd + "/hub.log", "reject"},
		{"hub-data rejected", "", "read", "/Users/x/.agent-groups/hub-data/x.db", "reject"},
		{"auth.json rejected", "", "read", "~/.local/share/opencode/auth.json", "reject"},
		{"env rejected", "", "read", cwd + "/.env", "reject"},
		{"ssh key rejected", "", "read", "/Users/x/.ssh/id_ed25519", "reject"},
		{"workspace edit allowed", "", "edit", cwd + "/src/a.go", "once"},
		{"relative edit allowed", "", "write", "out.txt", "once"},
		{"edit outside workspace rejected", "", "edit", "/tmp/other/a.go", "reject"},
		{"bash rejected by default", "", "bash", "ls", "reject"},
		{"shell rejected by default", "workspace-write", "shell", "cat hub.log", "reject"},
		{"bash allowed in full access", "danger-full-access", "bash", "rm -rf /tmp/x", "once"},
		{"workspace edit rejected in read-only", "read-only", "edit", cwd + "/a.go", "reject"},
		{"read-only still allows platform", "read-only", "platform_room_say", "room_say", "once"},
		{"webfetch allowed", "", "webfetch", "https://example.com", "once"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &Adapter{cfg: Config{Config: adapterproto.Config{PermissionMode: tc.mode}}, cwd: cwd}
			got, _ := a.permissionDecision(permissionAskedData{Action: tc.action, Resources: []string{tc.resource}})
			if got != tc.want {
				t.Fatalf("permissionDecision(%s, %s, %s) = %s, want %s", tc.mode, tc.action, tc.resource, got, tc.want)
			}
		})
	}
}

func TestParseSSEEvent(t *testing.T) {
	ev, err := parseSSEEvent(`"{\"id\":\"e1\",\"type\":\"session.text.delta\",\"data\":{\"sessionID\":\"ses_1\",\"delta\":\"hi\"}}"`)
	if err != nil || ev.Type != "session.text.delta" {
		t.Fatalf("parse quoted payload: %+v err=%v", ev, err)
	}
	ev, err = parseSSEEvent(`{"id":"e2","type":"session.execution.succeeded","data":{"sessionID":"ses_1"}}`)
	if err != nil || ev.Type != "session.execution.succeeded" {
		t.Fatalf("parse plain payload: %+v err=%v", ev, err)
	}
	if _, err := parseSSEEvent(`{"data":{}}`); err == nil || !strings.Contains(err.Error(), "type") {
		t.Fatalf("expected missing-type error, got %v", err)
	}
	if _, err := parseSSEEvent(``); err == nil {
		t.Fatal("expected error for empty payload")
	}
}

func TestSanitizeRedactsServerPasswordAndEnvSecrets(t *testing.T) {
	a := &Adapter{
		password: "server-password-abcdef123456",
		cfg: Config{Config: adapterproto.Config{Env: map[string]string{
			"AG_AGENT_TOKEN": "tok_secret_value_123456",
			"OTHER":          "visible",
		}}},
	}
	out := a.sanitize("password=server-password-abcdef123456 token=tok_secret_value_123456 other=visible")
	if strings.Contains(out, "server-password-abcdef123456") || strings.Contains(out, "tok_secret_value_123456") {
		t.Fatalf("sanitize leaked a secret: %q", out)
	}
	if !strings.Contains(out, "visible") {
		t.Fatalf("sanitize removed non-secret content: %q", out)
	}
}
