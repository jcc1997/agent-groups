package runtime

import (
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"agent-groups/internal/protocol"
)

const testDSHGitToken = "gho_dummy_runtime_env_token_not_real"

func envValuesRuntimeTest(env []string, key string) []string {
	var values []string
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && name == key {
			values = append(values, value)
		}
	}
	return values
}

func singleRuntimeEnvValue(t *testing.T, env []string, key string) string {
	t.Helper()
	values := envValuesRuntimeTest(env, key)
	if len(values) != 1 {
		t.Fatalf("env %s occurrences = %d (%q), want exactly 1", key, len(values), values)
	}
	return values[0]
}

func isolateRuntimeGitEnvForTest(t *testing.T) {
	t.Helper()
	keys := map[string]bool{
		"GH_TOKEN": true, "GITHUB_TOKEN": true,
		"GIT_CONFIG_COUNT": true, "GIT_CONFIG_NOSYSTEM": true, "GIT_TERMINAL_PROMPT": true,
	}
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if key == "GH_TOKEN" || key == "GITHUB_TOKEN" || key == "GIT_CONFIG_COUNT" ||
			key == "GIT_CONFIG_NOSYSTEM" || key == "GIT_TERMINAL_PROMPT" ||
			strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			keys[key] = true
		}
	}
	for key := range keys {
		key := key
		old, had := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func setRuntimeEnvForTest(t *testing.T, key, value string) {
	t.Helper()
	old, had := os.LookupEnv(key)
	if err := os.Setenv(key, value); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func assertRuntimeGitAuthShaped(t *testing.T, env []string, wantToken bool) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		if values := envValuesRuntimeTest(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("non-macOS env unexpectedly shaped: GIT_CONFIG_NOSYSTEM=%q", values)
		}
		if values := envValuesRuntimeTest(env, "GIT_CONFIG_COUNT"); len(values) != 0 {
			t.Fatalf("non-macOS env unexpectedly shaped: GIT_CONFIG_COUNT=%q", values)
		}
		return
	}
	if values := envValuesRuntimeTest(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
		t.Fatalf("GIT_CONFIG_NOSYSTEM must not be injected, got %q", values)
	}
	if v := singleRuntimeEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0", v)
	}
	if v := singleRuntimeEnvValue(t, env, "GIT_CONFIG_COUNT"); v != "2" {
		t.Fatalf("GIT_CONFIG_COUNT = %q, want 2", v)
	}
	if v := singleRuntimeEnvValue(t, env, "GIT_CONFIG_KEY_0"); v != "credential.https://github.com.helper" {
		t.Fatalf("GIT_CONFIG_KEY_0 = %q, want credential.https://github.com.helper", v)
	}
	if v := singleRuntimeEnvValue(t, env, "GIT_CONFIG_VALUE_0"); v != "" {
		t.Fatalf("GIT_CONFIG_VALUE_0 = %q, want empty reset", v)
	}
	if v := singleRuntimeEnvValue(t, env, "GIT_CONFIG_KEY_1"); v != "credential.https://github.com.helper" {
		t.Fatalf("GIT_CONFIG_KEY_1 = %q, want credential.https://github.com.helper", v)
	}
	if v := singleRuntimeEnvValue(t, env, "GIT_CONFIG_VALUE_1"); v != "!gh auth git-credential" {
		t.Fatalf("GIT_CONFIG_VALUE_1 = %q, want !gh auth git-credential", v)
	}
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "GH_TOKEN" || key == "GITHUB_TOKEN" {
			continue
		}
		if strings.Contains(entry, testDSHGitToken) {
			t.Fatalf("token leaked into non-token env entry %q", key)
		}
	}
	if wantToken {
		found := false
		for _, entry := range env {
			if entry == "GH_TOKEN="+testDSHGitToken {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("GH_TOKEN was not preserved in env")
		}
	}
}

func TestSanitizedEnvAppliesGitAuthShape(t *testing.T) {
	isolateRuntimeGitEnvForTest(t)
	// Token arrives through the per-agent Env (the same path dshEnv copies
	// non-AG_/non-DSH_ entries from spec.Env into extra).
	env := sanitizedEnv(map[string]string{
		"DSH_HOME":        "/tmp/test-dsh-home",
		"DSH_AGENTS_HOME": "/tmp/test-dsh-home/agents-home",
		"GH_TOKEN":        testDSHGitToken,
		"AG_AGENT_ID":     "agent-1",
	})
	assertRuntimeGitAuthShaped(t, env, true)
	for _, want := range []string{
		"DSH_HOME=/tmp/test-dsh-home",
		"DSH_AGENTS_HOME=/tmp/test-dsh-home/agents-home",
		"AG_AGENT_ID=agent-1",
	} {
		found := false
		for _, entry := range env {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("sanitizedEnv missing %q", want)
		}
	}
}

func TestDshEnvAppliesGitAuthShape(t *testing.T) {
	isolateRuntimeGitEnvForTest(t)
	sup := &agentSupervisor{
		spec: AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: "agent-dsh",
			},
			Env: map[string]string{"GH_TOKEN": testDSHGitToken},
		},
		dir:     "/tmp/test-agent-dir",
		workDir: "/tmp/test-agent-work",
		dshHome: "/tmp/test-dsh-home",
		m:       &Manager{socketPath: "/tmp/test-hub.sock"},
	}
	env := sup.dshEnv()
	assertRuntimeGitAuthShaped(t, env, true)
	for _, want := range []string{
		"DSH_HOME=/tmp/test-dsh-home",
		"AG_AGENT_ID=agent-dsh",
		"AG_CWD=/tmp/test-agent-work",
	} {
		found := false
		for _, entry := range env {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("dshEnv missing %q", want)
		}
	}

	// Host-side DSH CLI env (profile init/plugin commands) uses the same
	// sanitizedEnv entry point and inherits the same shaping from the host
	// (node) process environment.
	setRuntimeEnvForTest(t, "GH_TOKEN", testDSHGitToken)
	cliEnv := sup.dshCLIEnv()
	assertRuntimeGitAuthShaped(t, cliEnv, true)
	if v := singleRuntimeEnvValue(t, cliEnv, "DSH_HOME"); v != "/tmp/test-dsh-home" {
		t.Fatalf("dshCLIEnv DSH_HOME = %q, want /tmp/test-dsh-home", v)
	}
}

func TestDSHEnvGitIdentityOverridesHost(t *testing.T) {
	isolateRuntimeGitEnvForTest(t)
	for key, value := range map[string]string{
		"GIT_AUTHOR_NAME":     "Host Author",
		"GIT_AUTHOR_EMAIL":    "host-author@example.com",
		"GIT_COMMITTER_NAME":  "Host Committer",
		"GIT_COMMITTER_EMAIL": "host-committer@example.com",
	} {
		setRuntimeEnvForTest(t, key, value)
	}
	wantGitEnv := map[string]string{
		"GIT_AUTHOR_NAME":     "小周",
		"GIT_AUTHOR_EMAIL":    "agent-dsh@agents.local",
		"GIT_COMMITTER_NAME":  "小周",
		"GIT_COMMITTER_EMAIL": "agent-dsh@agents.local",
	}
	assertIdentity := func(t *testing.T, env []string) {
		t.Helper()
		for key, want := range wantGitEnv {
			values := envValuesRuntimeTest(env, key)
			if len(values) != 1 || values[0] != want {
				t.Fatalf("env %s = %q, want exactly one %q", key, values, want)
			}
		}
	}

	t.Run("sanitizedEnv", func(t *testing.T) {
		extra := map[string]string{"DSH_HOME": "/tmp/test-dsh-home"}
		for key, value := range wantGitEnv {
			extra[key] = value
		}
		assertIdentity(t, sanitizedEnv(extra))
	})

	t.Run("dshEnv", func(t *testing.T) {
		specEnv := make(map[string]string, len(wantGitEnv))
		for key, value := range wantGitEnv {
			specEnv[key] = value
		}
		sup := &agentSupervisor{
			spec: AgentSpec{
				AgentSpec: protocol.AgentSpec{
					AgentID: "agent-dsh-identity",
				},
				Env: specEnv,
			},
			dir:     "/tmp/test-agent-dir",
			workDir: "/tmp/test-agent-work",
			dshHome: "/tmp/test-dsh-home",
			m:       &Manager{socketPath: "/tmp/test-hub.sock"},
		}
		assertIdentity(t, sup.dshEnv())
	})
}

func TestSanitizedEnvWithoutTokenUnchanged(t *testing.T) {
	isolateRuntimeGitEnvForTest(t)
	env := sanitizedEnv(map[string]string{"DSH_HOME": "/tmp/test-dsh-home"})
	if values := envValuesRuntimeTest(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
		t.Fatalf("no token must not add GIT_CONFIG_NOSYSTEM: %q", values)
	}
	if values := envValuesRuntimeTest(env, "GIT_TERMINAL_PROMPT"); len(values) != 0 {
		t.Fatalf("no token must not add GIT_TERMINAL_PROMPT: %q", values)
	}

	// Inherited host token also works (dshEnv reads sanitizedEnv's os.Environ
	// inheritance), and the per-agent token is not duplicated or altered.
	setRuntimeEnvForTest(t, "GITHUB_TOKEN", testDSHGitToken)
	env = sanitizedEnv(map[string]string{"DSH_HOME": "/tmp/test-dsh-home"})
	if runtime.GOOS == "darwin" {
		if values := envValuesRuntimeTest(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("darwin inherited-token GIT_CONFIG_NOSYSTEM must not be injected, got %q", values)
		}
		if v := singleRuntimeEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "0" {
			t.Fatalf("darwin inherited-token GIT_TERMINAL_PROMPT = %q, want 0", v)
		}
		if v := singleRuntimeEnvValue(t, env, "GIT_CONFIG_COUNT"); v != "2" {
			t.Fatalf("darwin inherited-token GIT_CONFIG_COUNT = %q, want 2", v)
		}
		if got := envValuesRuntimeTest(env, "GITHUB_TOKEN"); !reflect.DeepEqual(got, []string{testDSHGitToken}) {
			t.Fatalf("inherited GITHUB_TOKEN = %q, want preserved", got)
		}
	} else {
		if values := envValuesRuntimeTest(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("non-macOS env unexpectedly shaped: %q", values)
		}
	}
}
