package adapterutil

import (
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// macOS git credential hardening for agent/runtime child processes.
//
// On macOS the system gitconfig shipped with Xcode sets
// `credential.helper = osxkeychain`. Agent processes run with an isolated HOME
// and inherit a GitHub token (GH_TOKEN / GITHUB_TOKEN) in their environment.
// For https://github.com remotes Git may select the inherited osxkeychain
// helper; on push/store the helper cannot find a usable keychain for the
// synthetic `x-access-token` username and macOS pops "A keychain cannot be
// found to store 'x-access-token'". Adding a helper with
// `-c credential.helper=...` alone does not remove the earlier one.
//
// EnsureGitAuthEnv fixes only GitHub.com HTTPS credentials, for the child
// environment only:
//   - GIT_TERMINAL_PROMPT=0 keeps git non-interactive,
//   - URL-scoped GIT_CONFIG_COUNT entries first reset
//     credential.https://github.com.helper with an empty value, then register
//     `!gh auth git-credential` as the only effective helper for
//     https://github.com.
//
// The URL-scoped reset clears accumulated helpers only for github.com over
// HTTPS. System/global/local git config and credential helpers for other hosts
// stay effective; GIT_CONFIG_NOSYSTEM is never set or modified by this helper.
// GitHub Enterprise, non-GitHub hosts, plain-HTTP GitHub URLs and SSH remotes
// are out of scope and keep their existing auth behavior.
//
// The token is never copied into any config entry; it stays in the inherited
// environment (GH_TOKEN / GITHUB_TOKEN) where `gh auth git-credential` reads
// it. The transformation is a no-op on non-macOS and on macOS without a
// non-empty GH_TOKEN or GITHUB_TOKEN (whitespace-only values count as empty).
const (
	gitConfigCountKey    = "GIT_CONFIG_COUNT"
	gitConfigKeyPrefix   = "GIT_CONFIG_KEY_"
	gitConfigValPrefix   = "GIT_CONFIG_VALUE_"
	gitTerminalPromptKey = "GIT_TERMINAL_PROMPT"

	gitHubCredentialHelperKey = "credential.https://github.com.helper"
	gitCredentialResetVal     = ""
	gitGitHubHelperValue      = "!gh auth git-credential"
)

// EnsureGitAuthEnvForRuntime applies EnsureGitAuthEnv using the host GOOS.
func EnsureGitAuthEnvForRuntime(env []string) []string {
	return EnsureGitAuthEnv(env, runtime.GOOS)
}

// EnsureGitAuthEnv returns env with macOS agent git auth hardening applied when
// goos == "darwin" and the effective child environment contains a non-empty
// GH_TOKEN or GITHUB_TOKEN. Otherwise env is returned unchanged.
//
// Existing GIT_CONFIG_COUNT/KEY_i/VALUE_i entries are preserved and renumbered
// before the GitHub URL-scoped reset + gh helper pair is appended, so both
// existing env config and the new auth entries take effect in order. Existing
// GIT_CONFIG_NOSYSTEM (or any other GIT_CONFIG_* variable) is left untouched.
// Well-formed env config is never dropped. Malformed env config is normalized
// deterministically:
//   - a missing, non-integer, negative or out-of-range GIT_CONFIG_COUNT drops
//     all existing indexed entries,
//   - a pair with an empty key or missing either KEY_i or VALUE_i is dropped,
//   - entries with i >= COUNT (orphans) are dropped.
//
// The output is canonical and idempotent: applying it again returns an equal
// slice. Input slices are never mutated, and no token value is written into
// any added entry.
func EnsureGitAuthEnv(env []string, goos string) []string {
	if goos != "darwin" || !hasGitHubTokenEnv(env) {
		return env
	}

	pairs := existingGitConfigPairs(env)
	if !hasTrailingGitCredentialReset(pairs) {
		pairs = append(pairs,
			gitConfigPair{key: gitHubCredentialHelperKey, value: gitCredentialResetVal},
			gitConfigPair{key: gitHubCredentialHelperKey, value: gitGitHubHelperValue},
		)
	}

	out := make([]string, 0, len(env)+3+2*len(pairs))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && isManagedGitConfigEnvKey(key) {
			continue
		}
		out = append(out, entry)
	}
	out = append(out,
		gitTerminalPromptKey+"=0",
		gitConfigCountKey+"="+strconv.Itoa(len(pairs)),
	)
	for i, pair := range pairs {
		index := strconv.Itoa(i)
		out = append(out,
			gitConfigKeyPrefix+index+"="+pair.key,
			gitConfigValPrefix+index+"="+pair.value,
		)
	}
	return out
}

// envValue returns the last value for key in env (later entries win, matching
// how duplicates behave when the slice is passed to a child process).
func envValue(env []string, key string) (string, bool) {
	var value string
	found := false
	for _, entry := range env {
		name, val, ok := strings.Cut(entry, "=")
		if ok && name == key {
			value = val
			found = true
		}
	}
	return value, found
}

func hasGitHubTokenEnv(env []string) bool {
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if value, ok := envValue(env, key); ok && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

type gitConfigPair struct {
	key   string
	value string
}

// parseIndexedGitConfigKey parses KEY_<n>/VALUE_<n> pairs. Only decimal digit
// suffixes are managed; any other GIT_CONFIG_* variable is left untouched.
func parseIndexedGitConfigKey(key, prefix string) (int, bool) {
	if !isIndexedGitConfigEnvKey(key, prefix) {
		return 0, false
	}
	index, err := strconv.Atoi(key[len(prefix):])
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

// isIndexedGitConfigEnvKey reports whether key is PREFIX followed by decimal
// digits (including values that overflow int; those are still managed and get
// dropped/normalized rather than left behind as stray GIT_CONFIG_* entries).
func isIndexedGitConfigEnvKey(key, prefix string) bool {
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	suffix := key[len(prefix):]
	if suffix == "" {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return false
		}
	}
	return true
}

func isManagedGitConfigEnvKey(key string) bool {
	switch key {
	case gitConfigCountKey, gitTerminalPromptKey:
		return true
	}
	if isIndexedGitConfigEnvKey(key, gitConfigKeyPrefix) {
		return true
	}
	if isIndexedGitConfigEnvKey(key, gitConfigValPrefix) {
		return true
	}
	return false
}

// existingGitConfigPairs reads the effective GIT_CONFIG_COUNT env config in
// index order, dropping malformed/orphan entries as documented on
// EnsureGitAuthEnv.
func existingGitConfigPairs(env []string) []gitConfigPair {
	countRaw, ok := envValue(env, gitConfigCountKey)
	if !ok {
		return nil
	}
	count, err := strconv.Atoi(countRaw)
	if err != nil || count < 0 {
		return nil
	}

	keys := make(map[int]string)
	values := make(map[int]string)
	seenKeys := make(map[int]bool)
	seenValues := make(map[int]bool)
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if index, ok := parseIndexedGitConfigKey(name, gitConfigKeyPrefix); ok {
			keys[index] = value
			seenKeys[index] = true
		} else if index, ok := parseIndexedGitConfigKey(name, gitConfigValPrefix); ok {
			values[index] = value
			seenValues[index] = true
		}
	}

	indices := make([]int, 0, len(seenKeys)+len(seenValues))
	for index := range seenKeys {
		indices = append(indices, index)
	}
	for index := range seenValues {
		if !seenKeys[index] {
			indices = append(indices, index)
		}
	}
	sort.Ints(indices)

	pairs := make([]gitConfigPair, 0, len(indices))
	for _, index := range indices {
		if index >= count || !seenKeys[index] || !seenValues[index] || keys[index] == "" {
			continue
		}
		pairs = append(pairs, gitConfigPair{key: keys[index], value: values[index]})
	}
	return pairs
}

func hasTrailingGitCredentialReset(pairs []gitConfigPair) bool {
	n := len(pairs)
	if n < 2 {
		return false
	}
	return pairs[n-2].key == gitHubCredentialHelperKey && pairs[n-2].value == gitCredentialResetVal &&
		pairs[n-1].key == gitHubCredentialHelperKey && pairs[n-1].value == gitGitHubHelperValue
}
