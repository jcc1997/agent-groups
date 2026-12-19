package adapterutil

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// These tests exercise real `git credential` behaviour with fake credential
// helpers only: an isolated HOME, temp GIT_CONFIG_SYSTEM/GIT_CONFIG_GLOBAL
// containing fake helpers and a dummy token. They never read the user's
// gitconfig, never touch a real keychain and never use a real token or
// network. The shaping is GitHub.com HTTPS scoped, so non-GitHub hosts keep
// using the inherited (fake) helper.
const integrationGitHubToken = "gho_dummy_integration_token_not_real"

type gitAuthFixture struct {
	git         string
	dir         string
	bin         string
	home        string
	systemCfg   string
	globalCfg   string
	osxMarker   string
	ghMarker    string
	otherMarker string
}

const fakeOSXKeychainHelper = `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_OSX_MARKER"
protocol=https
host=github.com
while IFS='=' read -r key value; do
  case "$key" in
    protocol) protocol=$value ;;
    host) host=$value ;;
  esac
done
case "$1" in
  get)
    printf 'protocol=%s\nhost=%s\nusername=from-osxkeychain\npassword=from-osxkeychain\n\n' "$protocol" "$host"
    ;;
  store|erase) ;;
  *) exit 2 ;;
esac
exit 0
`

const fakeGHHelper = `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_GH_MARKER"
protocol=https
host=github.com
while IFS='=' read -r key value; do
  case "$key" in
    protocol) protocol=$value ;;
    host) host=$value ;;
  esac
done
case "$1 $2 $3" in
  "auth git-credential get")
    printf 'protocol=%s\nhost=%s\nusername=x-access-token\npassword=dummy-gh-password\n\n' "$protocol" "$host"
    ;;
  "auth git-credential store"|"auth git-credential erase") ;;
  *) echo "unexpected fake gh args: $*" >&2; exit 2 ;;
esac
exit 0
`

const fakeOtherHelper = `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_OTHER_MARKER"
protocol=https
host=github.com
while IFS='=' read -r key value; do
  case "$key" in
    protocol) protocol=$value ;;
    host) host=$value ;;
  esac
done
case "$1" in
  get)
    printf 'protocol=%s\nhost=%s\nusername=from-other\npassword=from-other\n\n' "$protocol" "$host"
    ;;
  store|erase) ;;
  *) exit 2 ;;
esac
exit 0
`

const fakeGitCredentialConfig = "[credential]\n\thelper = !fake-osxkeychain\n[safe]\n\tdirectory = *\n"

func newGitAuthFixture(t *testing.T, gitPath string) *gitAuthFixture {
	t.Helper()
	dir := t.TempDir()
	f := &gitAuthFixture{
		git:         gitPath,
		dir:         dir,
		bin:         filepath.Join(dir, "bin"),
		home:        filepath.Join(dir, "home"),
		osxMarker:   filepath.Join(dir, "osx.marker"),
		ghMarker:    filepath.Join(dir, "gh.marker"),
		otherMarker: filepath.Join(dir, "other.marker"),
	}
	f.systemCfg = filepath.Join(dir, "system.gitconfig")
	f.globalCfg = filepath.Join(dir, "global.gitconfig")
	for _, sub := range []string{f.bin, f.home} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	writeTestFile(t, filepath.Join(f.bin, "fake-osxkeychain"), fakeOSXKeychainHelper, 0o755)
	writeTestFile(t, filepath.Join(f.bin, "gh"), fakeGHHelper, 0o755)
	writeTestFile(t, filepath.Join(f.bin, "fake-other"), fakeOtherHelper, 0o755)
	writeTestFile(t, f.systemCfg, fakeGitCredentialConfig, 0o600)
	writeTestFile(t, f.globalCfg, fakeGitCredentialConfig, 0o600)
	return f
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
}

// baseEnv is the raw inherited child environment before git-auth shaping: both
// system and global configs install the fake osxkeychain helper, and
// GIT_TERMINAL_PROMPT=0 is set so a misconfigured test can never hang on a
// prompt. Neither GIT_CONFIG_NOSYSTEM nor any GIT_CONFIG_COUNT is set.
func (f *gitAuthFixture) baseEnv(tokenEnv string) []string {
	return []string{
		"HOME=" + f.home,
		"PATH=" + f.bin + string(os.PathListSeparator) + "/usr/bin:/bin",
		"LANG=C",
		"GIT_CONFIG_SYSTEM=" + f.systemCfg,
		"GIT_CONFIG_GLOBAL=" + f.globalCfg,
		"GIT_TERMINAL_PROMPT=0",
		tokenEnv + "=" + integrationGitHubToken,
		"FAKE_OSX_MARKER=" + f.osxMarker,
		"FAKE_GH_MARKER=" + f.ghMarker,
		"FAKE_OTHER_MARKER=" + f.otherMarker,
	}
}

// credentialEnv is used by all fill/approve tests. It adds a TEST-ONLY
// GIT_CONFIG_NOSYSTEM=1 because Apple Git 2.50.1 also reads its bundled
// /Applications/Xcode.app/.../usr/share/git-core/gitconfig, which unconditionally
// registers the real `osxkeychain` helper in addition to GIT_CONFIG_SYSTEM.
// Skipping the system config for these tests ensures the real
// git-credential-osxkeychain can never run; the fake inherited helper is
// supplied through the temp GIT_CONFIG_GLOBAL instead. Production
// EnsureGitAuthEnv neither sets nor modifies GIT_CONFIG_NOSYSTEM.
func (f *gitAuthFixture) credentialEnv(tokenEnv string) []string {
	return append(f.baseEnv(tokenEnv), "GIT_CONFIG_NOSYSTEM=1")
}

func (f *gitAuthFixture) runGit(t *testing.T, env []string, stdin string, args ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.git, args...)
	cmd.Dir = f.dir // not inside a repository: no local gitconfig can interfere
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (f *gitAuthFixture) mustRunGit(t *testing.T, env []string, stdin string, args ...string) string {
	t.Helper()
	out, errOut, err := f.runGit(t, env, stdin, args...)
	if err != nil {
		t.Fatalf("git %s failed: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errOut)
	}
	return out
}

func readMarker(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read marker %s: %v", path, err)
	}
	return string(data)
}

func TestGitCredentialFlowWithFakeOSXKeychainAndGH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake credential helpers are POSIX shell scripts")
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skipf("/bin/sh unavailable for fake helpers: %v", err)
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git not available: %v", err)
	}

	const (
		gitHubQuery         = "protocol=https\nhost=github.com\n\n"
		gitLabQuery         = "protocol=https\nhost=gitlab.example.invalid\n\n"
		gitLabApproveInput  = "protocol=https\nhost=gitlab.example.invalid\nusername=from-osxkeychain\npassword=from-osxkeychain\n\n"
		gitHubApproveInput  = "protocol=https\nhost=github.com\nusername=x-access-token\npassword=dummy-gh-password\n\n"
		fakeGitLabHostLine  = "host=gitlab.example.invalid\n"
		ghGetMarkerLine     = "auth git-credential get"
		ghStoreMarkerLine   = "auth git-credential store"
		fakeOSXUserLine     = "username=from-osxkeychain\n"
		fakeGHUserLine      = "username=x-access-token\n"
		fakeGHPasswordLine  = "password=dummy-gh-password\n"
		fakeOtherUserLine   = "username=from-other\n"
		fakeOSXEmptyMessage = ""
	)

	t.Run("raw env without shaping reaches fake osxkeychain for github.com", func(t *testing.T) {
		f := newGitAuthFixture(t, gitPath)
		// No EnsureGitAuthEnv: reproduces the inherited macOS helper path
		// without involving the real keychain (test-only NOSYSTEM skips
		// Apple's bundled helper; fake helper comes from temp global config).
		out := f.mustRunGit(t, f.credentialEnv("GH_TOKEN"), gitHubQuery, "credential", "fill")
		if !strings.Contains(out, fakeOSXUserLine) {
			t.Fatalf("raw git credential fill did not use fake osxkeychain helper:\n%s", out)
		}
		if osx := readMarker(t, f.osxMarker); !strings.Contains(osx, "get") {
			t.Fatalf("fake osxkeychain marker = %q, want recorded get invocation", osx)
		}
		if gh := readMarker(t, f.ghMarker); gh != fakeOSXEmptyMessage {
			t.Fatalf("raw fill unexpectedly invoked fake gh: %q", gh)
		}
	})

	for _, tokenEnv := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		t.Run("shaped env routes github.com to fake gh without fake osxkeychain/"+tokenEnv, func(t *testing.T) {
			f := newGitAuthFixture(t, gitPath)
			base := f.credentialEnv(tokenEnv)
			env := EnsureGitAuthEnv(base, "darwin")
			if v := singleEnvValue(t, env, "GIT_CONFIG_NOSYSTEM"); v != "1" {
				t.Fatalf("shaped env must preserve the existing GIT_CONFIG_NOSYSTEM value: got %q, want 1", v)
			}
			if v := singleEnvValue(t, env, "GIT_TERMINAL_PROMPT"); v != "0" {
				t.Fatalf("shaped GIT_TERMINAL_PROMPT = %q, want 0", v)
			}
			if v := singleEnvValue(t, env, "GIT_CONFIG_KEY_0"); v != "credential.https://github.com.helper" {
				t.Fatalf("shaped GIT_CONFIG_KEY_0 = %q, want credential.https://github.com.helper", v)
			}
			assertNoTokenInEnv(t, env, integrationGitHubToken)

			out := f.mustRunGit(t, env, gitHubQuery, "credential", "fill")
			if !strings.Contains(out, fakeGHUserLine) || !strings.Contains(out, fakeGHPasswordLine) {
				t.Fatalf("shaped git credential fill did not return gh credentials:\n%s", out)
			}
			if strings.Contains(out, "from-osxkeychain") {
				t.Fatalf("shaped fill returned osxkeychain credentials:\n%s", out)
			}
			if osx := readMarker(t, f.osxMarker); osx != "" {
				t.Fatalf("shaped fill invoked fake osxkeychain: %q", osx)
			}
			if gh := readMarker(t, f.ghMarker); !strings.Contains(gh, ghGetMarkerLine) {
				t.Fatalf("shaped fill fake gh marker = %q, want %s", gh, ghGetMarkerLine)
			}

			approveOut, approveErr, err := f.runGit(t, env, gitHubApproveInput, "credential", "approve")
			if err != nil {
				t.Fatalf("shaped git credential approve failed: %v\nstdout: %s\nstderr: %s", err, approveOut, approveErr)
			}
			if osx := readMarker(t, f.osxMarker); osx != "" {
				t.Fatalf("shaped approve invoked fake osxkeychain: %q", osx)
			}
			if gh := readMarker(t, f.ghMarker); !strings.Contains(gh, ghStoreMarkerLine) {
				t.Fatalf("shaped approve fake gh marker = %q, want %s", gh, ghStoreMarkerLine)
			}
		})
	}

	t.Run("shaped env preserves inherited fake osxkeychain helper for non-GitHub hosts and does not force gh", func(t *testing.T) {
		f := newGitAuthFixture(t, gitPath)
		env := EnsureGitAuthEnv(f.credentialEnv("GH_TOKEN"), "darwin")

		out := f.mustRunGit(t, env, gitLabQuery, "credential", "fill")
		if !strings.Contains(out, fakeOSXUserLine) || !strings.Contains(out, fakeGitLabHostLine) {
			t.Fatalf("non-GitHub fill did not use the inherited fake helper for gitlab.example.invalid:\n%s", out)
		}
		if strings.Contains(out, "x-access-token") {
			t.Fatalf("non-GitHub fill was wrongly routed to gh:\n%s", out)
		}
		if osx := readMarker(t, f.osxMarker); !strings.Contains(osx, "get") {
			t.Fatalf("non-GitHub fill fake osxkeychain marker = %q, want get", osx)
		}
		if gh := readMarker(t, f.ghMarker); gh != "" {
			t.Fatalf("non-GitHub fill unexpectedly invoked fake gh: %q", gh)
		}

		// The inherited helper's store still applies to non-GitHub hosts.
		approveOut, approveErr, err := f.runGit(t, env, gitLabApproveInput, "credential", "approve")
		if err != nil {
			t.Fatalf("non-GitHub git credential approve failed: %v\nstdout: %s\nstderr: %s", err, approveOut, approveErr)
		}
		if osx := readMarker(t, f.osxMarker); !strings.Contains(osx, "get") || !strings.Contains(osx, "store") {
			t.Fatalf("non-GitHub fake osxkeychain marker = %q, want get and store", osx)
		}
		if gh := readMarker(t, f.ghMarker); gh != "" {
			t.Fatalf("non-GitHub approve unexpectedly invoked fake gh: %q", gh)
		}
	})

	t.Run("shaped env keeps system gitconfig active", func(t *testing.T) {
		f := newGitAuthFixture(t, gitPath)
		env := EnsureGitAuthEnv(f.baseEnv("GH_TOKEN"), "darwin")
		if values := envValuesForKey(env, "GIT_CONFIG_NOSYSTEM"); len(values) != 0 {
			t.Fatalf("shaped env must not disable system gitconfig: GIT_CONFIG_NOSYSTEM=%q", values)
		}
		out := f.mustRunGit(t, env, "", "config", "--show-origin", "--get-all", "safe.directory")
		if !strings.Contains(out, f.systemCfg) || !strings.Contains(out, "*") {
			t.Fatalf("system gitconfig value not active under shaped env: %q", out)
		}
	})

	t.Run("explicit -c gh helper continues under shaped env", func(t *testing.T) {
		f := newGitAuthFixture(t, gitPath)
		env := EnsureGitAuthEnv(f.credentialEnv("GH_TOKEN"), "darwin")
		out := f.mustRunGit(t, env, gitHubQuery,
			"-c", "credential.helper=!gh auth git-credential", "credential", "fill")
		if !strings.Contains(out, fakeGHUserLine) {
			t.Fatalf("explicit gh helper fill did not return x-access-token:\n%s", out)
		}
		if osx := readMarker(t, f.osxMarker); osx != "" {
			t.Fatalf("explicit gh helper invoked fake osxkeychain: %q", osx)
		}
		if gh := readMarker(t, f.ghMarker); !strings.Contains(gh, ghGetMarkerLine) {
			t.Fatalf("explicit gh helper fake gh marker = %q, want get", gh)
		}
	})

	t.Run("explicit -c reset and alternate helper still take effect", func(t *testing.T) {
		f := newGitAuthFixture(t, gitPath)
		env := EnsureGitAuthEnv(f.credentialEnv("GH_TOKEN"), "darwin")
		out := f.mustRunGit(t, env, gitHubQuery,
			"-c", "credential.helper=", "-c", "credential.helper=!fake-other", "credential", "fill")
		if !strings.Contains(out, fakeOtherUserLine) {
			t.Fatalf("explicit alternate helper did not take effect:\n%s", out)
		}
		if osx := readMarker(t, f.osxMarker); osx != "" {
			t.Fatalf("explicit alternate helper invoked fake osxkeychain: %q", osx)
		}
		if gh := readMarker(t, f.ghMarker); gh != "" {
			t.Fatalf("explicit reset did not clear the env gh helper: %q", gh)
		}
		if other := readMarker(t, f.otherMarker); !strings.Contains(other, "get") {
			t.Fatalf("fake alternate helper marker = %q, want get", other)
		}
	})
}
