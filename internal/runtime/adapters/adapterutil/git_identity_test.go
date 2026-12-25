package adapterutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessEnvGitIdentityOverridesHost(t *testing.T) {
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		setProcessEnvForTest(t, key, "Host Value")
	}
	overrides := map[string]string{
		"HOME":            "/tmp/agent-home",
		"PWD":             "/tmp/agent-work",
		"XDG_CONFIG_HOME": "/tmp/agent-xdg-config",
	}
	env := ProcessEnv(map[string]string{
		"GIT_AUTHOR_NAME":     "小周",
		"GIT_AUTHOR_EMAIL":    "ag-123@agents.local",
		"GIT_COMMITTER_NAME":  "小周",
		"GIT_COMMITTER_EMAIL": "ag-123@agents.local",
	}, overrides)
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "小周",
		"GIT_AUTHOR_EMAIL":    "ag-123@agents.local",
		"GIT_COMMITTER_NAME":  "小周",
		"GIT_COMMITTER_EMAIL": "ag-123@agents.local",
	} {
		if got := singleEnvValue(t, env, key); got != want {
			t.Fatalf("ProcessEnv %s = %q, want exactly one %q", key, got, want)
		}
	}
	for key, want := range overrides {
		if got := singleEnvValue(t, env, key); got != want {
			t.Fatalf("ProcessEnv %s = %q, want exactly one %q", key, got, want)
		}
	}
}

func TestProcessEnvGitIdentityRealCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalCfg := filepath.Join(t.TempDir(), "gitconfig")
	const originalCfg = "[user]\n\tname = Host User\n\temail = host@example.com\n"
	if err := os.WriteFile(globalCfg, []byte(originalCfg), 0o600); err != nil {
		t.Fatalf("write global config fixture: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", globalCfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for key, value := range map[string]string{
		"GIT_AUTHOR_NAME": "Someone", "GIT_AUTHOR_EMAIL": "other@x",
		"GIT_COMMITTER_NAME": "Someone", "GIT_COMMITTER_EMAIL": "other@x",
	} {
		setProcessEnvForTest(t, key, value)
	}

	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	childEnv := ProcessEnv(map[string]string{
		"GIT_AUTHOR_NAME":     "小周",
		"GIT_AUTHOR_EMAIL":    "agent-123@agents.local",
		"GIT_COMMITTER_NAME":  "小周",
		"GIT_COMMITTER_EMAIL": "agent-123@agents.local",
	}, nil)
	cmd := exec.Command("git", "-C", repo, "commit", "--allow-empty", "-q", "-m", "agent commit")
	cmd.Env = childEnv
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
	logCmd := exec.Command("git", "-C", repo, "log", "-1", "--format=%an <%ae>|%cn <%ce>")
	logCmd.Env = childEnv
	out, err := logCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git log: %v: %s", err, out)
	}
	const want = "小周 <agent-123@agents.local>|小周 <agent-123@agents.local>"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("commit identity = %q, want %q", got, want)
	}
	after, err := os.ReadFile(globalCfg)
	if err != nil {
		t.Fatalf("read global config after commit: %v", err)
	}
	if string(after) != originalCfg {
		t.Fatalf("global config changed:\n%s", after)
	}
}
