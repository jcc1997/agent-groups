package opencode

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapterproto"
)

func isolateOpenCodeGitEnvForTest(t *testing.T) {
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

func openCodeEnvValues(env []string, key string) []string {
	var values []string
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && name == key {
			values = append(values, value)
		}
	}
	return values
}

func singleOpenCodeEnvValue(t *testing.T, env []string, key string) string {
	t.Helper()
	values := openCodeEnvValues(env, key)
	if len(values) != 1 {
		t.Fatalf("child env %s occurrences = %d (%q), want exactly 1", key, len(values), values)
	}
	return values[0]
}

// TestChildEnvShapesGitAuthWithToken verifies the OpenCode server child
// environment (which OpenCode's shell tools inherit per opencode.go) gets the
// macOS git-auth shaping through adapterutil.ProcessEnv when a GitHub token is
// present.
func TestChildEnvShapesGitAuthWithToken(t *testing.T) {
	isolateOpenCodeGitEnvForTest(t)
	const token = "gho_dummy_opencode_child_token_not_real"
	home := "/tmp/test-opencode-home"
	cwd := "/tmp/test-opencode-cwd"
	a := &Adapter{
		homeDir:    home,
		cwd:        cwd,
		configDir:  home + "/opencode",
		configPath: home + "/opencode/opencode.json",
		cfg: Config{Config: adapterproto.Config{
			Env: map[string]string{"GH_TOKEN": token},
		}},
	}
	env := a.childEnv()
	for _, want := range []string{
		"HOME=" + home,
		"PWD=" + cwd,
		"GH_TOKEN=" + token,
	} {
		found := false
		for _, entry := range env {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("OpenCode child env missing %q", want)
		}
	}
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && key != "GH_TOKEN" && strings.Contains(entry, token) {
			t.Fatalf("OpenCode token leaked into child env entry %q", key)
		}
	}
	if runtime.GOOS != "darwin" {
		if values := openCodeEnvValues(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("non-macOS OpenCode child env unexpectedly shaped: GIT_CONFIG_NOSYSTEM=%q", values)
		}
		return
	}
	if values := openCodeEnvValues(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
		t.Fatalf("OpenCode child must not disable system git config: GIT_CONFIG_NOSYSTEM=%q", values)
	}
	if v := singleOpenCodeEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("OpenCode child GIT_TERMINAL_PROMPT = %q, want 0", v)
	}
	if v := singleOpenCodeEnvValue(t, env, "GIT_CONFIG_COUNT"); v != "2" {
		t.Fatalf("OpenCode child GIT_CONFIG_COUNT = %q, want 2", v)
	}
	if v := singleOpenCodeEnvValue(t, env, "GIT_CONFIG_KEY_0"); v != "credential.https://github.com.helper" {
		t.Fatalf("OpenCode child GIT_CONFIG_KEY_0 = %q, want credential.https://github.com.helper", v)
	}
	if v := singleOpenCodeEnvValue(t, env, "GIT_CONFIG_VALUE_0"); v != "" {
		t.Fatalf("OpenCode child GIT_CONFIG_VALUE_0 = %q, want empty reset", v)
	}
	if v := singleOpenCodeEnvValue(t, env, "GIT_CONFIG_KEY_1"); v != "credential.https://github.com.helper" {
		t.Fatalf("OpenCode child GIT_CONFIG_KEY_1 = %q, want credential.https://github.com.helper", v)
	}
	if v := singleOpenCodeEnvValue(t, env, "GIT_CONFIG_VALUE_1"); v != "!gh auth git-credential" {
		t.Fatalf("OpenCode child GIT_CONFIG_VALUE_1 = %q, want !gh auth git-credential", v)
	}
}
