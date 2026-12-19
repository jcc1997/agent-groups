package adapterutil

import (
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const testGitHubToken = "gho_dummy_test_token_not_real"

func envValuesForKey(env []string, key string) []string {
	var values []string
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && name == key {
			values = append(values, value)
		}
	}
	return values
}

func singleEnvValue(t *testing.T, env []string, key string) string {
	t.Helper()
	values := envValuesForKey(env, key)
	if len(values) != 1 {
		t.Fatalf("env %s occurrences = %d (%q), want exactly 1", key, len(values), values)
	}
	return values[0]
}

func hasEnvEntry(env []string, want string) bool {
	for _, entry := range env {
		if entry == want {
			return true
		}
	}
	return false
}

// readShapedGitConfig independently validates the canonical GIT_CONFIG_* shape
// emitted by EnsureGitAuthEnv and returns the decoded key/value pairs.
func readShapedGitConfig(t *testing.T, env []string) (int, []gitConfigPair) {
	t.Helper()
	singleEnvValue(t, env, "GIT_CONFIG_COUNT")
	singleEnvValue(t, env, "GIT_TERMINAL_PROMPT")
	count, err := strconv.Atoi(singleEnvValue(t, env, "GIT_CONFIG_COUNT"))
	if err != nil || count < 0 {
		t.Fatalf("GIT_CONFIG_COUNT = %q, want non-negative integer", singleEnvValue(t, env, "GIT_CONFIG_COUNT"))
	}
	pairs := make([]gitConfigPair, 0, count)
	for i := 0; i < count; i++ {
		index := strconv.Itoa(i)
		pairs = append(pairs, gitConfigPair{
			key:   singleEnvValue(t, env, "GIT_CONFIG_KEY_"+index),
			value: singleEnvValue(t, env, "GIT_CONFIG_VALUE_"+index),
		})
	}
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		for _, prefix := range []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"} {
			if !isIndexedGitConfigEnvKey(name, prefix) {
				continue
			}
			if index, ok := parseIndexedGitConfigKey(name, prefix); !ok || index >= count {
				t.Fatalf("stray env config entry %s (count=%d)", name, count)
			}
		}
	}
	return count, pairs
}

func assertNoTokenInEnv(t *testing.T, env []string, token string) {
	t.Helper()
	if token == "" {
		return
	}
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "GH_TOKEN" || key == "GITHUB_TOKEN" {
			continue
		}
		if strings.Contains(entry, token) {
			t.Fatalf("token leaked into env entry %q", key)
		}
	}
}

func resetAndGitHubHelperPairs() []gitConfigPair {
	return []gitConfigPair{
		{key: "credential.https://github.com.helper", value: ""},
		{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
	}
}

func TestEnsureGitAuthEnvDarwinWithToken(t *testing.T) {
	tests := []struct {
		name  string
		token string
		input []string
	}{
		{
			name:  "GH_TOKEN",
			token: testGitHubToken,
			input: []string{"HOME=/tmp/agent-home", "PATH=/usr/bin:/bin", "GH_TOKEN=" + testGitHubToken},
		},
		{
			name:  "GITHUB_TOKEN",
			token: testGitHubToken,
			input: []string{"HOME=/tmp/agent-home", "PATH=/usr/bin:/bin", "GITHUB_TOKEN=" + testGitHubToken},
		},
		{
			name:  "both tokens",
			token: testGitHubToken,
			input: []string{"GH_TOKEN=" + testGitHubToken, "GITHUB_TOKEN=github_pat_" + testGitHubToken},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := append([]string(nil), tc.input...)
			got := EnsureGitAuthEnv(input, "darwin")

			if !reflect.DeepEqual(input, tc.input) {
				t.Fatalf("input slice was mutated: got %v want %v", input, tc.input)
			}
			for _, entry := range tc.input {
				if !hasEnvEntry(got, entry) {
					t.Fatalf("existing env entry %q was not preserved", entry)
				}
			}
			if values := envValuesForKey(got, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
				t.Fatalf("GIT_CONFIG_NOSYSTEM must not be injected, got %q", values)
			}
			if v := singleEnvValue(t, got, "GIT_TERMINAL_PROMPT"); v != "0" {
				t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0", v)
			}
			count, pairs := readShapedGitConfig(t, got)
			if count != 2 || !reflect.DeepEqual(pairs, resetAndGitHubHelperPairs()) {
				t.Fatalf("git config count=%d pairs=%+v, want count=2 scoped reset+gh helper %+v", count, pairs, resetAndGitHubHelperPairs())
			}
			if len(got) != len(tc.input)+6 {
				t.Fatalf("shaped env has %d entries, want %d (GIT_TERMINAL_PROMPT + GIT_CONFIG_COUNT + 2 config pairs)", len(got), len(tc.input)+6)
			}
			assertNoTokenInEnv(t, got, tc.token)
		})
	}
}

func TestEnsureGitAuthEnvNoop(t *testing.T) {
	tests := []struct {
		name  string
		goos  string
		input []string
	}{
		{name: "darwin no tokens", goos: "darwin", input: []string{"HOME=/tmp/h", "PATH=/usr/bin:/bin"}},
		{name: "darwin empty GH_TOKEN", goos: "darwin", input: []string{"GH_TOKEN="}},
		{name: "darwin empty GITHUB_TOKEN", goos: "darwin", input: []string{"GITHUB_TOKEN="}},
		{name: "darwin whitespace token only", goos: "darwin", input: []string{"GH_TOKEN=   \t"}},
		{name: "darwin empty tokens with config", goos: "darwin", input: []string{"GH_TOKEN=", "GITHUB_TOKEN=", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"}},
		{name: "darwin last token empty overrides earlier", goos: "darwin", input: []string{"GH_TOKEN=" + testGitHubToken, "GH_TOKEN="}},
		{name: "darwin last token empty overrides GITHUB_TOKEN", goos: "darwin", input: []string{"GITHUB_TOKEN=" + testGitHubToken, "GITHUB_TOKEN="}},
		{name: "linux with GH_TOKEN", goos: "linux", input: []string{"GH_TOKEN=" + testGitHubToken}},
		{name: "freebsd with GITHUB_TOKEN", goos: "freebsd", input: []string{"GITHUB_TOKEN=" + testGitHubToken}},
		{name: "windows with GH_TOKEN", goos: "windows", input: []string{"GH_TOKEN=" + testGitHubToken}},
		{name: "linux with existing config and token", goos: "linux", input: []string{"GH_TOKEN=" + testGitHubToken, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy", "GIT_CONFIG_NOSYSTEM=0"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := append([]string(nil), tc.input...)
			got := EnsureGitAuthEnv(input, tc.goos)
			if !reflect.DeepEqual(got, tc.input) {
				t.Fatalf("EnsureGitAuthEnv(%q, %q) changed env: got %v want %v", tc.goos, tc.input, got, tc.input)
			}
			if !reflect.DeepEqual(input, tc.input) {
				t.Fatalf("input was mutated: got %v want %v", input, tc.input)
			}
		})
	}

	// A token present after an earlier empty duplicate must still trigger.
	got := EnsureGitAuthEnv([]string{"GH_TOKEN=", "GH_TOKEN=" + testGitHubToken}, "darwin")
	if v := singleEnvValue(t, got, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0 when last token is non-empty", v)
	}
	if values := envValuesForKey(got, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
		t.Fatalf("GIT_CONFIG_NOSYSTEM must not be injected, got %q", values)
	}
}

func TestEnsureGitAuthEnvPreservesExistingConfig(t *testing.T) {
	input := []string{
		"HOME=/tmp/agent-home",
		"GIT_CONFIG_NOSYSTEM=0",
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=user.email",
		"GIT_CONFIG_VALUE_0=agent@example.invalid",
		"GIT_TERMINAL_PROMPT=1",
		"GIT_CONFIG_KEY_2=http.sslVerify",
		"GIT_CONFIG_VALUE_2=false",
		"GIT_CONFIG_KEY_4=orphan.ignored",
		"GIT_CONFIG_VALUE_4=1",
		"GIT_CONFIG_KEY_1=incomplete.onlykey",
		"GH_TOKEN=" + testGitHubToken,
	}
	original := append([]string(nil), input...)
	got := EnsureGitAuthEnv(input, "darwin")

	if !reflect.DeepEqual(input, original) {
		t.Fatalf("input slice was mutated: got %v want %v", input, original)
	}
	if v := singleEnvValue(t, got, "GIT_CONFIG_NOSYSTEM"); v != "0" {
		t.Fatalf("GIT_CONFIG_NOSYSTEM = %q, want existing 0 preserved (system config stays enabled)", v)
	}
	if v := singleEnvValue(t, got, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0", v)
	}
	count, pairs := readShapedGitConfig(t, got)
	want := []gitConfigPair{
		{key: "user.email", value: "agent@example.invalid"},
		{key: "http.sslVerify", value: "false"},
		{key: "credential.https://github.com.helper", value: ""},
		{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
	}
	if count != len(want) || !reflect.DeepEqual(pairs, want) {
		t.Fatalf("git config count=%d pairs=%+v, want count=%d pairs=%+v", count, pairs, len(want), want)
	}
	if !hasEnvEntry(got, "HOME=/tmp/agent-home") || !hasEnvEntry(got, "GH_TOKEN="+testGitHubToken) {
		t.Fatalf("unrelated/token env entries were not preserved: %v", got)
	}
	assertNoTokenInEnv(t, got, testGitHubToken)
}

func TestEnsureGitAuthEnvDoesNotSetOrModifyGitConfigNoSystem(t *testing.T) {
	got := EnsureGitAuthEnv([]string{"HOME=/tmp/agent-home", "GH_TOKEN=" + testGitHubToken}, "darwin")
	if values := envValuesForKey(got, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
		t.Fatalf("GIT_CONFIG_NOSYSTEM injected for absent input: %q", values)
	}
	for _, existing := range []string{"0", "1"} {
		input := []string{"GH_TOKEN=" + testGitHubToken, "GIT_CONFIG_NOSYSTEM=" + existing}
		got := EnsureGitAuthEnv(input, "darwin")
		if values := envValuesForKey(got, "GIT_CONFIG_NOSYSTEM"); !reflect.DeepEqual(values, []string{existing}) {
			t.Fatalf("GIT_CONFIG_NOSYSTEM = %q, want existing value %q preserved unchanged", values, existing)
		}
		if !hasEnvEntry(got, "GIT_CONFIG_NOSYSTEM="+existing) {
			t.Fatalf("existing GIT_CONFIG_NOSYSTEM=%s entry was dropped", existing)
		}
	}
}

func TestEnsureGitAuthEnvAlreadyHasTrailingResetAndHelper(t *testing.T) {
	input := []string{
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=user.name",
		"GIT_CONFIG_VALUE_0=Dummy Agent",
		"GIT_CONFIG_KEY_1=credential.https://github.com.helper",
		"GIT_CONFIG_VALUE_1=",
		"GIT_CONFIG_KEY_2=credential.https://github.com.helper",
		"GIT_CONFIG_VALUE_2=!gh auth git-credential",
		"GIT_CONFIG_NOSYSTEM=0",
		"GIT_TERMINAL_PROMPT=1",
		"GH_TOKEN=" + testGitHubToken,
	}
	got := EnsureGitAuthEnv(input, "darwin")
	if v := singleEnvValue(t, got, "GIT_CONFIG_NOSYSTEM"); v != "0" {
		t.Fatalf("GIT_CONFIG_NOSYSTEM = %q, want existing 0 preserved", v)
	}
	if v := singleEnvValue(t, got, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0", v)
	}
	count, pairs := readShapedGitConfig(t, got)
	want := []gitConfigPair{
		{key: "user.name", value: "Dummy Agent"},
		{key: "credential.https://github.com.helper", value: ""},
		{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
	}
	if count != len(want) || !reflect.DeepEqual(pairs, want) {
		t.Fatalf("git config count=%d pairs=%+v, want count=%d pairs=%+v (no duplicate reset+helper)", count, pairs, len(want), want)
	}
	assertNoTokenInEnv(t, got, testGitHubToken)
}

func TestEnsureGitAuthEnvIdempotent(t *testing.T) {
	inputs := map[string][]string{
		"fresh":              {"HOME=/tmp/h", "GH_TOKEN=" + testGitHubToken},
		"existing config":    {"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy", "GIT_CONFIG_KEY_1=http.sslVerify", "GIT_CONFIG_VALUE_1=false", "GH_TOKEN=" + testGitHubToken},
		"trailing reset+gh":  {"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=credential.https://github.com.helper", "GIT_CONFIG_VALUE_0=", "GIT_CONFIG_KEY_1=credential.https://github.com.helper", "GIT_CONFIG_VALUE_1=!gh auth git-credential", "GITHUB_TOKEN=" + testGitHubToken, "GIT_CONFIG_NOSYSTEM=0"},
		"gh helper only":     {"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=credential.https://github.com.helper", "GIT_CONFIG_VALUE_0=!gh auth git-credential", "GH_TOKEN=" + testGitHubToken},
		"malformed config":   {"GIT_CONFIG_COUNT=nope", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy", "GH_TOKEN=" + testGitHubToken},
		"incomplete entries": {"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_KEY_1=user.email", "GIT_CONFIG_VALUE_1=a@b", "GH_TOKEN=" + testGitHubToken},
	}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			once := EnsureGitAuthEnv(input, "darwin")
			twice := EnsureGitAuthEnv(once, "darwin")
			if !reflect.DeepEqual(once, twice) {
				t.Fatalf("EnsureGitAuthEnv is not idempotent:\nonce:  %v\ntwice: %v", once, twice)
			}
			if _, pairs := readShapedGitConfig(t, once); len(pairs) < 2 || pairs[len(pairs)-2] != (gitConfigPair{key: "credential.https://github.com.helper", value: ""}) || pairs[len(pairs)-1] != (gitConfigPair{key: "credential.https://github.com.helper", value: "!gh auth git-credential"}) {
				t.Fatalf("effective config does not end with reset + gh helper: %+v", pairs)
			}
		})
	}
}

func TestEnsureGitAuthEnvMalformedConfig(t *testing.T) {
	tests := []struct {
		name  string
		input []string
		want  []gitConfigPair
	}{
		{
			name:  "non-numeric count resets all indexed entries",
			input: []string{"GIT_CONFIG_COUNT=abc", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"},
			want:  resetAndGitHubHelperPairs(),
		},
		{
			name:  "empty count resets all indexed entries",
			input: []string{"GIT_CONFIG_COUNT=", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"},
			want:  resetAndGitHubHelperPairs(),
		},
		{
			name:  "negative count resets all indexed entries",
			input: []string{"GIT_CONFIG_COUNT=-1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"},
			want:  resetAndGitHubHelperPairs(),
		},
		{
			name:  "overflow count resets all indexed entries",
			input: []string{"GIT_CONFIG_COUNT=999999999999999999999999999", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"},
			want:  resetAndGitHubHelperPairs(),
		},
		{
			name:  "missing count drops orphan indexed entries",
			input: []string{"GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"},
			want:  resetAndGitHubHelperPairs(),
		},
		{
			name:  "zero count drops orphan indexed entries",
			input: []string{"GIT_CONFIG_COUNT=0", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Dummy"},
			want:  resetAndGitHubHelperPairs(),
		},
		{
			name: "incomplete pairs are dropped and valid entries preserved in order",
			input: []string{
				"GIT_CONFIG_COUNT=3",
				"GIT_CONFIG_KEY_0=user.name",
				"GIT_CONFIG_VALUE_0=Dummy",
				"GIT_CONFIG_KEY_1=only.key",
				"GIT_CONFIG_VALUE_2=only.value",
			},
			want: []gitConfigPair{
				{key: "user.name", value: "Dummy"},
				{key: "credential.https://github.com.helper", value: ""},
				{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
			},
		},
		{
			name: "entries at or beyond count are dropped and remaining renumbered",
			input: []string{
				"GIT_CONFIG_COUNT=1",
				"GIT_CONFIG_KEY_0=user.name",
				"GIT_CONFIG_VALUE_0=Dummy",
				"GIT_CONFIG_KEY_1=user.email",
				"GIT_CONFIG_VALUE_1=agent@example.invalid",
			},
			want: []gitConfigPair{
				{key: "user.name", value: "Dummy"},
				{key: "credential.https://github.com.helper", value: ""},
				{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
			},
		},
		{
			name: "valid entries with non-contiguous indices are renumbered",
			input: []string{
				"GIT_CONFIG_COUNT=5",
				"GIT_CONFIG_KEY_4=user.email",
				"GIT_CONFIG_VALUE_4=agent@example.invalid",
				"GIT_CONFIG_KEY_2=user.name",
				"GIT_CONFIG_VALUE_2=Dummy",
			},
			want: []gitConfigPair{
				{key: "user.name", value: "Dummy"},
				{key: "user.email", value: "agent@example.invalid"},
				{key: "credential.https://github.com.helper", value: ""},
				{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
			},
		},
		{
			name: "empty key pair is dropped while valid pairs are kept",
			input: []string{
				"GIT_CONFIG_COUNT=2",
				"GIT_CONFIG_KEY_0=",
				"GIT_CONFIG_VALUE_0=legacy",
				"GIT_CONFIG_KEY_1=user.name",
				"GIT_CONFIG_VALUE_1=Dummy",
			},
			want: []gitConfigPair{
				{key: "user.name", value: "Dummy"},
				{key: "credential.https://github.com.helper", value: ""},
				{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
			},
		},
		{
			name: "overflowing indexed entries are dropped",
			input: []string{
				"GIT_CONFIG_COUNT=1",
				"GIT_CONFIG_KEY_0=user.name",
				"GIT_CONFIG_VALUE_0=Dummy",
				"GIT_CONFIG_KEY_999999999999999999999999=overflow.key",
				"GIT_CONFIG_VALUE_999999999999999999999999=overflow.value",
			},
			want: []gitConfigPair{
				{key: "user.name", value: "Dummy"},
				{key: "credential.https://github.com.helper", value: ""},
				{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := append([]string{"HOME=/tmp/agent-home", "GH_TOKEN=" + testGitHubToken}, tc.input...)
			got := EnsureGitAuthEnv(input, "darwin")
			if values := envValuesForKey(got, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
				t.Fatalf("GIT_CONFIG_NOSYSTEM must not be injected, got %q", values)
			}
			if v := singleEnvValue(t, got, "GIT_TERMINAL_PROMPT"); v != "0" {
				t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0", v)
			}
			count, pairs := readShapedGitConfig(t, got)
			if count != len(tc.want) || !reflect.DeepEqual(pairs, tc.want) {
				t.Fatalf("git config count=%d pairs=%+v, want count=%d pairs=%+v", count, pairs, len(tc.want), tc.want)
			}
			if again := EnsureGitAuthEnv(got, "darwin"); !reflect.DeepEqual(got, again) {
				t.Fatalf("malformed normalization is not idempotent: once=%v twice=%v", got, again)
			}
			assertNoTokenInEnv(t, got, testGitHubToken)
		})
	}
}

// --- ProcessEnv integration (uses runtime.GOOS, unlike the pure helper) ---

func isolateGitRuntimeEnvForTest(t *testing.T) {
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

func setProcessEnvForTest(t *testing.T, key, value string) {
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

func TestProcessEnvShapesGitAuthFromMergedEnv(t *testing.T) {
	isolateGitRuntimeEnvForTest(t)
	base := map[string]string{
		"AG_AGENT_TOKEN":      "dummy-agent-token",
		"GIT_CONFIG_COUNT":    "1",
		"GIT_CONFIG_KEY_0":    "user.name",
		"GIT_CONFIG_VALUE_0":  "Dummy Agent",
		"GIT_CONFIG_NOSYSTEM": "0",
		"GIT_TERMINAL_PROMPT": "1",
	}
	overrides := map[string]string{
		"HOME":     "/tmp/isolated-agent-home",
		"GH_TOKEN": "gho_dummy_process_env_token",
	}
	env := ProcessEnv(base, overrides)

	for _, want := range []string{
		"HOME=/tmp/isolated-agent-home",
		"GH_TOKEN=gho_dummy_process_env_token",
		"AG_AGENT_TOKEN=dummy-agent-token",
		"GIT_CONFIG_KEY_0=user.name",
		"GIT_CONFIG_VALUE_0=Dummy Agent",
	} {
		if !hasEnvEntry(env, want) {
			t.Fatalf("ProcessEnv missing preserved entry %q", want)
		}
	}
	assertNoTokenInEnv(t, env, "gho_dummy_process_env_token")

	if runtime.GOOS != "darwin" {
		if v := singleEnvValue(t, env, "GIT_CONFIG_NOSYSTEM"); v != "0" {
			t.Fatalf("non-macOS GIT_CONFIG_NOSYSTEM = %q, want unchanged 0", v)
		}
		if v := singleEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "1" {
			t.Fatalf("non-macOS GIT_TERMINAL_PROMPT = %q, want unchanged 1", v)
		}
		count, pairs := readShapedGitConfig(t, env)
		want := []gitConfigPair{{key: "user.name", value: "Dummy Agent"}}
		if count != 1 || !reflect.DeepEqual(pairs, want) {
			t.Fatalf("non-macOS ProcessEnv git config = count %d pairs %+v, want unchanged %+v", count, pairs, want)
		}
		return
	}

	if v := singleEnvValue(t, env, "GIT_CONFIG_NOSYSTEM"); v != "0" {
		t.Fatalf("darwin GIT_CONFIG_NOSYSTEM = %q, want existing 0 preserved", v)
	}
	if v := singleEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("darwin GIT_TERMINAL_PROMPT = %q, want 0", v)
	}
	count, pairs := readShapedGitConfig(t, env)
	want := []gitConfigPair{
		{key: "user.name", value: "Dummy Agent"},
		{key: "credential.https://github.com.helper", value: ""},
		{key: "credential.https://github.com.helper", value: "!gh auth git-credential"},
	}
	if count != len(want) || !reflect.DeepEqual(pairs, want) {
		t.Fatalf("darwin ProcessEnv git config = count %d pairs %+v, want %+v", count, pairs, want)
	}
}

func TestProcessEnvGitAuthUsesEffectiveToken(t *testing.T) {
	t.Run("empty override suppresses inherited token shaping", func(t *testing.T) {
		isolateGitRuntimeEnvForTest(t)
		setProcessEnvForTest(t, "GH_TOKEN", "gho_dummy_inherited_token")
		env := ProcessEnv(
			map[string]string{"GH_TOKEN": "gho_dummy_base_token"},
			map[string]string{"HOME": "/tmp/isolated-agent-home", "GH_TOKEN": ""},
		)
		if values := envValuesForKey(env, "GH_TOKEN"); len(values) != 1 || values[0] != "" {
			t.Fatalf("effective GH_TOKEN = %q, want single empty override", values)
		}
		if values := envValuesForKey(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("effective empty token must not trigger shaping, got GIT_CONFIG_NOSYSTEM=%q", values)
		}
		if values := envValuesForKey(env, "GIT_CONFIG_COUNT"); len(values) != 0 {
			t.Fatalf("effective empty token must not add env config, got GIT_CONFIG_COUNT=%q", values)
		}
	})

	t.Run("inherited GITHUB_TOKEN triggers shaping on darwin", func(t *testing.T) {
		isolateGitRuntimeEnvForTest(t)
		setProcessEnvForTest(t, "GITHUB_TOKEN", "gho_dummy_inherited_github_token")
		env := ProcessEnv(nil, map[string]string{"HOME": "/tmp/isolated-agent-home"})
		if !hasEnvEntry(env, "GITHUB_TOKEN=gho_dummy_inherited_github_token") {
			t.Fatalf("inherited GITHUB_TOKEN missing from child env")
		}
		assertNoTokenInEnv(t, env, "gho_dummy_inherited_github_token")
		if runtime.GOOS != "darwin" {
			if values := envValuesForKey(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
				t.Fatalf("non-macOS ProcessEnv unexpectedly shaped env: GIT_CONFIG_NOSYSTEM=%q", values)
			}
			return
		}
		if values := envValuesForKey(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("darwin GIT_CONFIG_NOSYSTEM must not be injected, got %q", values)
		}
		if v := singleEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "0" {
			t.Fatalf("darwin GIT_TERMINAL_PROMPT = %q, want 0", v)
		}
		count, pairs := readShapedGitConfig(t, env)
		if count != 2 || !reflect.DeepEqual(pairs, resetAndGitHubHelperPairs()) {
			t.Fatalf("darwin inherited-token git config = count %d pairs %+v, want reset+gh helper", count, pairs)
		}
	})
}
