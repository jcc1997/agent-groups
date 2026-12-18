package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOpenCodeV26RealRuleLayer is an opt-in integration test against a real
// installed OpenCode v2.6.x binary:
//
//	OPENCODE_REAL_TEST=1 go test ./internal/runtime/adapters/opencode -run TestOpenCodeV26RealRuleLayer -count=1 -v
//
// It starts an isolated `opencode serve --stdio` (temp HOME/XDG/config, no
// global state), creates sessions carrying the rules produced by
// buildPermissionRules, and asks the real permission service
// (POST /api/session/{id}/permission) to evaluate the resource shapes that
// OpenCode v2.6.0 FileAccess.resolve emits: workspace files are workspace
// relative (".agent-groups/tmp/<run>/output.txt") while outside-workspace files
// are absolute. This exercises the real rule engine (last-match-wins + glob),
// not our Go predicate. The driver-side symlink guard is covered by
// TestOwnTmpAskFlowsThroughPermissionDecision / TestOwnToolTmpPermissionDecision.
func TestOpenCodeV26RealRuleLayer(t *testing.T) {
	if os.Getenv("OPENCODE_REAL_TEST") != "1" {
		t.Skip("set OPENCODE_REAL_TEST=1 to run against an installed OpenCode v2.6.x binary")
	}
	bin, err := exec.LookPath("opencode")
	if err != nil {
		t.Skipf("opencode not installed: %v", err)
	}
	versionOut, err := exec.Command(bin, "--version").Output()
	if err != nil {
		t.Skipf("opencode --version failed: %v", err)
	}
	version := strings.TrimSpace(string(versionOut))
	if !strings.HasPrefix(version, "opencode v2.6.") {
		t.Skipf("real rule-layer test targets OpenCode v2.6.x, got %q", version)
	}

	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	cwd := filepath.Join(tmp, "project")
	for _, dir := range []string{
		filepath.Join(home, ".config"), filepath.Join(home, ".local", "share"),
		filepath.Join(home, ".local", "state"), filepath.Join(home, ".cache"),
		cfgDir, cwd,
		filepath.Join(cwd, ".agent-groups", "tmp", "run"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	configPath := filepath.Join(tmp, "opencode.json")
	if err := os.WriteFile(configPath, []byte(`{"model":"opencode/deepseek-v4.1-flash-free"}`+"\n"), 0o600); err != nil {
		t.Fatalf("write opencode config: %v", err)
	}
	password := fmt.Sprintf("ag-v26-test-%d", time.Now().UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "serve", "--stdio", "--port", "0", "--hostname", "127.0.0.1")
	cmd.Dir = cwd
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"TMPDIR=" + tmp,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"OPENCODE_CONFIG=" + configPath,
		"OPENCODE_CONFIG_DIR=" + cfgDir,
		"OPENCODE_DISABLE_PROJECT_CONFIG=1",
		"OPENCODE_DISABLE_AUTOUPDATE=1",
		"OPENCODE_PASSWORD=" + password,
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start opencode: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	urlCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			var info struct {
				URL string `json:"url"`
			}
			if json.Unmarshal([]byte(line), &info) == nil && strings.HasPrefix(info.URL, "http://127.0.0.1:") {
				select {
				case urlCh <- info.URL:
				default:
				}
				return
			}
		}
	}()
	var baseURL string
	select {
	case baseURL = <-urlCh:
	case <-time.After(15 * time.Second):
		t.Fatalf("opencode server did not print its URL; stderr=%s", stderr.String())
	}
	client := &http.Client{Timeout: 8 * time.Second}
	doJSON := func(method, path string, body, out any) error {
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				return err
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
		if err != nil {
			return err
		}
		req.SetBasicAuth("opencode", password)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		if out != nil {
			return json.Unmarshal(raw, out)
		}
		return nil
	}
	// Wait until the API accepts requests.
	ready := false
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		if err := doJSON(http.MethodGet, "/api/session", nil, nil); err == nil {
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("opencode API not ready; stderr=%s", stderr.String())
	}

	ownAbs := filepath.ToSlash(filepath.Join(cwd, ".agent-groups", "tmp", "run", "output.txt"))
	cases := []struct {
		name     string
		resource string
		want     string
	}{
		// FileAccess.resolve reports workspace files relative to cwd, so even
		// an absolute input becomes ".agent-groups/tmp/...".
		{"own tmp output", ".agent-groups/tmp/run/output.txt", "ask"},
		{"own tmp symlink name", ".agent-groups/tmp/run/link.txt", "ask"},
		{"own tmp dir", ".agent-groups/tmp", "ask"},
		// Other .agent-groups paths: relative and absolute must be denied at
		// the rule layer (never allowed by the baseline `*` allow).
		{"relative other .agent-groups", ".agent-groups/other/secret.txt", "deny"},
		{"relative .agent-groups root", ".agent-groups", "deny"},
		{"another agent tmp (absolute)", "/tmp/other-agent/.agent-groups/tmp/run/output.txt", "deny"},
		// Direct absolute own-tmp input still asks.
		{"own tmp absolute input", ownAbs, "ask"},
		{"normal workspace read", "src/main.go", "allow"},
		{"ssh key read", "/Users/x/.ssh/id_rsa", "deny"},
	}
	for _, mode := range []string{"workspace-write", "danger-full-access", "read-only"} {
		var session struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := doJSON(http.MethodPost, "/api/session", map[string]any{
			"title":       "ag-v26-real-" + mode,
			"model":       map[string]any{"providerID": "opencode", "id": "deepseek-v4.1-flash-free"},
			"location":    map[string]any{"directory": cwd},
			"permissions": buildPermissionRules(mode, cwd),
		}, &session); err != nil {
			t.Fatalf("create session (%s): %v", mode, err)
		}
		if session.Data.ID == "" {
			t.Fatalf("create session (%s): empty id", mode)
		}
		for _, tc := range cases {
			var result struct {
				Data struct {
					Effect string `json:"effect"`
				} `json:"data"`
			}
			if err := doJSON(http.MethodPost, "/api/session/"+session.Data.ID+"/permission", map[string]any{
				"action": "read", "resources": []string{tc.resource},
			}, &result); err != nil {
				t.Fatalf("mode=%s %s: %v", mode, tc.name, err)
			}
			if result.Data.Effect != tc.want {
				t.Errorf("mode=%s %s (%q) = %s, want %s", mode, tc.name, tc.resource, result.Data.Effect, tc.want)
			}
		}
	}
}
