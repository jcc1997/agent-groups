package opencode

import (
	"os"
	"path/filepath"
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
	// Node-local tool tmp: the agent's own workspace tmp gets a read allow
	// appended after the generic .agent-groups deny, while every other
	// sensitive rule stays in place.
	tmpRoot := filepath.ToSlash(filepath.Join(cwd, ".agent-groups", "tmp"))
	denyIdx, allowIdx := -1, -1
	for i, r := range rules {
		if r.Action == "read" && r.Resource == "*/.agent-groups*" && r.Effect == "deny" {
			denyIdx = i
		}
		if r.Action == "read" && r.Resource == tmpRoot+"/*" && r.Effect == "allow" {
			allowIdx = i
		}
	}
	if denyIdx < 0 || allowIdx < 0 || allowIdx < denyIdx {
		t.Fatalf("own-tool-tmp read allow must follow the generic .agent-groups deny (deny=%d allow=%d): %+v", denyIdx, allowIdx, rules)
	}
	for _, resource := range []string{tmpRoot, tmpRoot + "/*", tmpRoot + "/**", tmpRoot + "/**/*"} {
		if !has("read", resource, "allow") {
			t.Fatalf("ruleset missing own-tool-tmp read allow for %q: %+v", resource, rules)
		}
	}
	for _, resource := range []string{".agent-groups/tmp", ".agent-groups/tmp/*", ".agent-groups/tmp/**"} {
		if !has("read", resource, "allow") {
			t.Fatalf("ruleset missing relative own-tool-tmp read allow for %q: %+v", resource, rules)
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

func TestOwnToolTmpPermissionDecision(t *testing.T) {
	cwd := t.TempDir()
	tmpDir := filepath.Join(cwd, ".agent-groups", "tmp")
	runDir := filepath.Join(tmpDir, "kb_read-20261218-000000-deadbeef")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("mkdir own tmp: %v", err)
	}
	output := filepath.Join(runDir, "output.txt")
	if err := os.WriteFile(output, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatalf("write own tmp output: %v", err)
	}
	newAdapter := func(mode string) *Adapter {
		return &Adapter{cfg: Config{Config: adapterproto.Config{PermissionMode: mode}}, cwd: cwd}
	}
	decide := func(a *Adapter, action, resource string) string {
		t.Helper()
		got, reason := a.permissionDecision(permissionAskedData{Action: action, Resources: []string{resource}})
		if got == "" {
			t.Fatalf("permissionDecision(%s, %s) = empty (reason=%q)", action, resource, reason)
		}
		return got
	}

	// Own node-local tool tmp is readable (the generic .agent-groups read
	// deny must not block the agent from reading oversized results).
	a := newAdapter("workspace-write")
	if got := decide(a, "read", output); got != "once" {
		t.Fatalf("read own tool tmp output = %s, want once (was denied by .agent-groups rule)", got)
	}
	if got := decide(a, "read", tmpDir); got != "once" {
		t.Fatalf("read own tool tmp dir = %s, want once", got)
	}
	rel, err := filepath.Rel(cwd, output)
	if err != nil {
		t.Fatalf("relative path: %v", err)
	}
	if got := decide(a, "read", rel); got != "once" {
		t.Fatalf("read relative own tool tmp output = %s, want once", got)
	}
	if got := decide(newAdapter("read-only"), "read", output); got != "once" {
		t.Fatalf("read-only mode own tool tmp output = %s, want once", got)
	}

	// Only read access to the own tmp is exempted; mutations keep the
	// existing sensitive-resource reject and other .agent-groups paths stay
	// denied.
	if got := decide(a, "edit", output); got != "reject" {
		t.Fatalf("edit own tool tmp output = %s, want reject in workspace-write", got)
	}
	if got := decide(a, "read", filepath.Join(cwd, ".agent-groups", "other", "secret.txt")); got != "reject" {
		t.Fatalf("read sibling .agent-groups path = %s, want reject", got)
	}
	if got := decide(a, "read", "/Users/x/.agent-groups/hub-data/x.db"); got != "reject" {
		t.Fatalf("read external .agent-groups path = %s, want reject", got)
	}

	// A symlink created inside the agent's own tmp cannot redirect the read
	// exemption outside the tmp root.
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}
	link := filepath.Join(runDir, "leak.txt")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatalf("symlink leak: %v", err)
	}
	if got := decide(a, "read", link); got != "reject" {
		t.Fatalf("symlink escape inside own tmp = %s, want reject", got)
	}

	// Replacing .agent-groups/tmp with a symlink to a sensitive dir does not
	// extend the exemption: the resolved tmp root must stay the own workspace.
	badCwd := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write tmp-root target: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(badCwd, ".agent-groups"), 0o700); err != nil {
		t.Fatalf("mkdir bad cwd .agent-groups: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(badCwd, ".agent-groups", "tmp")); err != nil {
		t.Fatalf("symlink tmp root: %v", err)
	}
	if got := decide(&Adapter{cfg: Config{Config: adapterproto.Config{PermissionMode: "workspace-write"}}, cwd: badCwd}, "read", outsideFile); got != "reject" {
		t.Fatalf("read through symlinked tmp root = %s, want reject", got)
	}

	// Another agent's workspace tmp is not this agent's own tmp.
	otherCwd := t.TempDir()
	otherRun := filepath.Join(otherCwd, ".agent-groups", "tmp", "kb_read-20261218-000000-aaaaaaaa")
	if err := os.MkdirAll(otherRun, 0o700); err != nil {
		t.Fatalf("mkdir other tmp: %v", err)
	}
	otherFile := filepath.Join(otherRun, "output.txt")
	if err := os.WriteFile(otherFile, []byte(`{"other":true}`), 0o600); err != nil {
		t.Fatalf("write other tmp: %v", err)
	}
	if got := decide(a, "read", otherFile); got != "reject" {
		t.Fatalf("read another workspace's tool tmp = %s, want reject", got)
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
