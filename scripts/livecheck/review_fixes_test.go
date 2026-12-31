package main

import (
	"io"
	"net/http/httptest"
	"os"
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
	delete(h.skills, "advance-issue")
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
	s := h.skills["advance-issue"]
	s.CreatedByKind = "leader"
	s.Body = "stale non-platform body"
	h.skills["advance-issue"] = s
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

func TestPlaybookPayloadRetired(t *testing.T) {
	// Since 2026-12-29 the Hub project Playbook is the single authoritative
	// source and repo docs/project/playbook.md is a pointer page; the old
	// repo-to-Hub payload exporter is retired and must exit 2.
	code := runPlaybookPayload([]string{"--repo-root", "."})
	if code != 2 {
		t.Fatalf("retired playbook-payload code = %d, want 2", code)
	}
}
