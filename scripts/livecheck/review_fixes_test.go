package main

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureStdx redirects stdout+stderr for the duration of fn and returns what
// was printed (used to prove the bearer token is never echoed).
func captureStdx(t *testing.T, fn func()) string {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout, os.Stderr = w, w
	func() {
		defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
		fn()
	}()
	_ = w.Close()
	out, _ := io.ReadAll(r)
	_ = r.Close()
	return string(out)
}

func TestSyncRefusesMissingLiveSkill(t *testing.T) {
	h, root := newFakeHub(t)
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	t.Setenv("AG_BOSS_TOKEN", h.token)
	args := []string{"--hub-url", srv.URL, "--repo-root", root}

	h.mu.Lock()
	delete(h.skills, "review-practice")
	h.mu.Unlock()

	// check must report the missing live skill as drift (exit 1).
	if code := runCheck(args); code != 1 {
		t.Fatalf("check with missing live skill code = %d, want 1", code)
	}
	// dry-run reports the unsyncable plan and returns 1; no PATCH is sent.
	if code := runSyncSkills(args); code != 1 {
		t.Fatalf("dry-run with missing live skill code = %d, want 1", code)
	}
	if got := h.patchCount(); got != 0 {
		t.Fatalf("dry-run sent %d PATCHes, want 0", got)
	}
	// --apply must refuse before PATCHing (a PATCH would 404).
	if code := runSyncSkills(append(args, "--apply")); code != 1 {
		t.Fatalf("apply with missing live skill code = %d, want 1", code)
	}
	if got := h.patchCount(); got != 0 {
		t.Fatalf("apply with missing live skill sent %d PATCH(es), want 0", got)
	}
}

func TestSyncRefusesNonPlatformLiveSkill(t *testing.T) {
	h, root := newFakeHub(t)
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	t.Setenv("AG_BOSS_TOKEN", h.token)
	args := []string{"--hub-url", srv.URL, "--repo-root", root}

	h.mu.Lock()
	s := h.skills["review-practice"]
	s.CreatedByKind = "leader"
	s.Body = "stale non-platform body"
	h.skills["review-practice"] = s
	h.mu.Unlock()

	if code := runSyncSkills(args); code != 1 {
		t.Fatalf("dry-run non-platform drift code = %d, want 1", code)
	}
	if code := runSyncSkills(append(args, "--apply")); code != 1 {
		t.Fatalf("apply non-platform drift code = %d, want 1", code)
	}
	if got := h.patchCount(); got != 0 {
		t.Fatalf("non-platform drift sent %d PATCH(es), want 0", got)
	}
}

func TestSyncUnknownSkillFilterIsError(t *testing.T) {
	h, root := newFakeHub(t)
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	t.Setenv("AG_BOSS_TOKEN", h.token)
	code := runSyncSkills([]string{"--hub-url", srv.URL, "--repo-root", root, "--skill", "no-such-skill"})
	if code != 2 {
		t.Fatalf("unknown --skill code = %d, want 2", code)
	}
}

func TestTokenNeverPrinted(t *testing.T) {
	h, root := newFakeHub(t)
	const secret = "unit-secret-token-do-not-print-9f3a"
	h.token = secret
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	t.Setenv("AG_BOSS_TOKEN", secret)
	args := []string{"--hub-url", srv.URL, "--repo-root", root}

	var code int
	out := captureStdx(t, func() { code = runCheck(args) })
	if code != 0 {
		t.Fatalf("check code = %d, want 0", code)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("check output contains the bearer token")
	}

	code = -1
	out = captureStdx(t, func() { code = runSyncSkills(args) })
	if code != 0 {
		t.Fatalf("sync dry-run code = %d, want 0", code)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("sync output contains the bearer token")
	}
}

func gitTest(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := gitOutput(root, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func TestPlaybookPayloadCommitSanity(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, repoSkillDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, repoSkillDir, "x.md"), []byte("# x\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pb := "# Agent Groups 项目运行手册（v3.0）\n\nhello\n"
	pbPath := filepath.Join(root, filepath.FromSlash(repoPlaybookPath))
	if err := os.MkdirAll(filepath.Dir(pbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pbPath, []byte(pb), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "init", "-q")
	gitTest(t, root, "config", "user.email", "livecheck@example.invalid")
	gitTest(t, root, "config", "user.name", "livecheck test")
	gitTest(t, root, "add", "-A")
	gitTest(t, root, "commit", "-q", "-m", "init")
	first := gitTest(t, root, "rev-parse", "HEAD")

	out := filepath.Join(t.TempDir(), "payload.md")
	args := []string{"--repo-root", root, "--synced-at", "2026-12-19T12:00:00Z", "--output", out}
	if code := runPlaybookPayload(args); code != 0 {
		t.Fatalf("payload with HEAD commit code = %d, want 0", code)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if res := evaluatePlaybook([]byte(pb), string(raw)); !res.OK {
		t.Fatalf("payload roundtrip failed: %+v", res.Problems)
	}

	// Uncommitted Playbook change is refused unless --allow-dirty.
	if err := os.WriteFile(pbPath, []byte(pb+"changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runPlaybookPayload(args); code != 2 {
		t.Fatalf("dirty payload code = %d, want 2", code)
	}
	gitTest(t, root, "add", "-A")
	gitTest(t, root, "commit", "-q", "-m", "change")
	// Old commit no longer contains the current Playbook.
	if code := runPlaybookPayload(append(args, "--source-commit", first)); code != 2 {
		t.Fatalf("stale source commit code = %d, want 2", code)
	}
	// Non-existent source commit is refused.
	if code := runPlaybookPayload(append(args, "--source-commit", strings.Repeat("0", 40))); code != 2 {
		t.Fatalf("missing source commit code = %d, want 2", code)
	}
	// New HEAD works.
	if code := runPlaybookPayload(args); code != 0 {
		t.Fatalf("payload with new HEAD code = %d, want 0", code)
	}
}
