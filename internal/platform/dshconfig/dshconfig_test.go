package dshconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadHostDefaultsAndCopyCredentials(t *testing.T) {
	home := t.TempDir()
	profileDir := filepath.Join(home, "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	patch := `# user patch
- id: llm-pi-ai
  name: "@deepseek-ai/dsh-llm-pi-ai"
  config:
    providers:
      opencode-go:
        apiKeyEnv: OPENCODE_GO_API_KEY
- id: agent-default-model
  name: "@deepseek-ai/dsh-agent-default-model"
  config:
    provider: opencode-go
    model: deepseek-v4.1-flash
    reasoningEffort: max
`
	if err := os.WriteFile(filepath.Join(profileDir, "cordis.patch.yml"), []byte(patch), 0o600); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(home, ".credentials.yaml")
	if err := os.WriteFile(creds, []byte("version: 1\nrefs:\n  OPENCODE_GO_API_KEY: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AG_DSH_HOST_HOME", home)
	t.Setenv("AG_DSH_PROFILE", "web")

	got := Read()
	if got.Model != "deepseek-v4.1-flash" || got.Provider != "opencode-go" {
		t.Fatalf("defaults = %+v", got)
	}
	if got.Profile != "web" || !got.CredentialsAvailable {
		t.Fatalf("profile/credentials = %+v", got)
	}
	if got.Source != filepath.Join(profileDir, "cordis.patch.yml") {
		t.Fatalf("source = %q", got.Source)
	}

	dst := filepath.Join(t.TempDir(), "agent-dsh-home")
	if err := CopyCredentials(dst); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(dst, ".credentials.yaml")
	info, err := os.Stat(copied)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode = %o", info.Mode().Perm())
	}
}

func TestReadWithoutHostFilesIsSafe(t *testing.T) {
	t.Setenv("AG_DSH_HOST_HOME", t.TempDir())
	t.Setenv("AG_DSH_PROFILE", "web")
	got := Read()
	if got.Model != "" || got.Provider != "" || got.CredentialsAvailable {
		t.Fatalf("empty host defaults = %+v", got)
	}
	if err := CopyCredentials(filepath.Join(t.TempDir(), "home")); err != nil {
		t.Fatalf("missing credentials must not fail: %v", err)
	}
}

func TestReadScansOtherProfiles(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "profiles", "custom")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	patch := "- id: agent-default-model\n  config:\n    provider: deepseek\n    model: deepseek-chat\n"
	if err := os.WriteFile(filepath.Join(dir, "cordis.patch.yml"), []byte(patch), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AG_DSH_HOST_HOME", home)
	t.Setenv("AG_DSH_PROFILE", "web")
	got := Read()
	if got.Provider != "deepseek" || got.Model != "deepseek-chat" || got.Profile != "custom" {
		t.Fatalf("scanned defaults = %+v", got)
	}
}
