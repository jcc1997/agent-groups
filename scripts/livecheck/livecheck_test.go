package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type patchRecord struct {
	id   string
	keys []string
	body string
}

type fakeHub struct {
	mu       sync.Mutex
	token    string
	version  string
	projects []projectRef
	skills   map[string]liveSkill
	playbook string
	patches  []patchRecord
}

func (h *fakeHub) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+h.token {
			writeTestJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": map[string]any{"code": "UNAUTHORIZED", "message": "bad token"}})
			return
		}
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/api/v1/health":
			writeTestJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"status": "ok", "version": h.version}})
		case r.Method == http.MethodGet && p == "/api/v1/skills":
			h.mu.Lock()
			list := make([]liveSkill, 0, len(h.skills))
			for _, s := range h.skills {
				list = append(list, s)
			}
			h.mu.Unlock()
			writeTestJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"skills": list}})
		case r.Method == http.MethodPatch && strings.HasPrefix(p, "/api/v1/skills/"):
			id := strings.TrimPrefix(p, "/api/v1/skills/")
			raw, _ := io.ReadAll(r.Body)
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(raw, &payload); err != nil {
				writeTestJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": map[string]any{"code": "BAD_ARG", "message": "bad json"}})
				return
			}
			keys := make([]string, 0, len(payload))
			for k := range payload {
				keys = append(keys, k)
			}
			var body string
			_ = json.Unmarshal(payload["body"], &body)
			h.mu.Lock()
			s, ok := h.skills[id]
			if ok {
				s.Body = body
				s.UpdatedAt = "2026-12-19T12:00:00Z"
				h.skills[id] = s
			}
			h.patches = append(h.patches, patchRecord{id: id, keys: keys, body: body})
			h.mu.Unlock()
			if !ok {
				writeTestJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": map[string]any{"code": "NOT_FOUND", "message": "skill not found"}})
				return
			}
			writeTestJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"skill": s}})
		case r.Method == http.MethodGet && p == "/api/v1/projects":
			writeTestJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"projects": h.projects}})
		case r.Method == http.MethodGet && p == "/api/v1/projects/proj_test/knowledge/file":
			if r.URL.Query().Get("path") != knowledgePath {
				writeTestJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": map[string]any{"code": "NOT_FOUND", "message": "unknown path"}})
				return
			}
			h.mu.Lock()
			content := h.playbook
			h.mu.Unlock()
			writeTestJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"path": knowledgePath, "content": content, "bytes": len(content)}})
		default:
			writeTestJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": map[string]any{"code": "NOT_FOUND", "message": "no route " + p}})
		}
	})
}

func writeTestJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *fakeHub) setSkillBody(id, body string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.skills[id]
	s.Body = body
	h.skills[id] = s
}

func (h *fakeHub) patchCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.patches)
}

// newFakeHub builds a fake Hub whose state matches the repo (all skills and the
// Playbook+provenance are clean). The release version is taken from the release
// anchors themselves so the test does not pin a production version forever.
func newFakeHub(t *testing.T) (*fakeHub, string) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs repo root: %v", err)
	}
	repoSkills, err := loadRepoSkills(root)
	if err != nil {
		t.Fatalf("load repo skills: %v", err)
	}
	anchors := evaluateAnchorSpecs(root, releaseAnchorSpecs, "")
	version := ""
	for _, a := range anchors {
		if a.Got == "" {
			t.Fatalf("release anchor %q did not match", a.Name)
		}
		if version == "" {
			version = a.Got
		} else if a.Got != version {
			t.Fatalf("release anchors disagree: %q has %q, want %q", a.Name, a.Got, version)
		}
	}
	h := &fakeHub{
		token:    "test-token",
		version:  version,
		projects: []projectRef{{ID: "proj_test", Name: "Agent Groups", Status: "active"}},
		skills:   map[string]liveSkill{},
	}
	for _, rs := range repoSkills {
		h.skills[rs.ID] = liveSkill{ID: rs.ID, Name: rs.Title, Body: rs.Body, Enabled: true, CreatedByKind: "platform", UpdatedAt: "2026-12-19T00:00:00Z"}
	}
	// The Hub project Playbook is the single authoritative source; the fake
	// Hub serves a real Playbook body (not the repo pointer page).
	h.playbook = sampleLivePlaybook
	return h, root
}

const sampleLivePlaybook = "# Agent Groups Playbook\n\n## Track\n\n- 前端与设计系统\n- 产品与工作流\n\n## Frame\n\n示例正文。\n"

func TestPlaybookPointerAndLiveAuthority(t *testing.T) {
	pointer := []byte("# Agent Groups Playbook（指针页）\n\n> 本项目的 Playbook 以 **Hub 项目 Playbook** 为唯一权威源；本页只是指针，不再保留仓库正文。\n")
	live := sampleLivePlaybook
	// Pointer page in repo + non-empty live Hub Playbook → OK.
	if res := evaluatePlaybook(pointer, live); !res.OK || !res.RepoIsPointer {
		t.Fatalf("pointer page + live playbook should pass: %+v", res)
	}
	// A full Playbook body back in the repo must fail (Hub Playbook is the single source).
	fullRepo := []byte("# Agent Groups Playbook（v5.0）\n\n## Track\n\n- 旧 Track\n")
	if res := evaluatePlaybook(fullRepo, live); res.OK || res.RepoIsPointer {
		t.Fatalf("full repo Playbook body should be rejected, got %+v", res)
	}
	// Empty pointer text in repo must fail.
	if res := evaluatePlaybook([]byte(""), live); res.OK {
		t.Fatalf("empty repo page should fail")
	}
	// Empty live Hub Playbook must fail.
	if res := evaluatePlaybook(pointer, ""); res.OK {
		t.Fatalf("empty live playbook should fail")
	}
	// Optional provenance block on the live copy is syntax-checked, not required.
	prov := provenancePrefix + "\nsource_path: docs/project/playbook.md\nsource_commit: " + strings.Repeat("b", 40) + "\nsource_sha256: " + strings.Repeat("c", 64) + "\nplaybook_version: v6.0\nsynced_at: 2026-12-29T00:00:00Z\n-->\n\n" + live
	if res := evaluatePlaybook(pointer, prov); !res.OK || !res.HasProvenance || res.Version != "v6.0" {
		t.Fatalf("valid optional provenance should pass: %+v", res)
	}
	badTime := strings.Replace(prov, "synced_at: 2026-12-29T00:00:00Z", "synced_at: not-a-time", 1)
	if res := evaluatePlaybook(pointer, badTime); res.OK {
		t.Fatalf("malformed provenance timestamp should fail")
	}
}

func TestCheckAgainstFakeHub(t *testing.T) {
	h, root := newFakeHub(t)
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	t.Setenv("AG_BOSS_TOKEN", h.token)
	args := []string{"--hub-url", srv.URL, "--repo-root", root}

	if code := runCheck(args); code != 0 {
		t.Fatalf("baseline check code = %d, want 0", code)
	}

	// Skill body drift → exit 1.
	h.setSkillBody("chat-requirements", "stale body")
	if code := runCheck(args); code != 1 {
		t.Fatalf("skill drift check code = %d, want 1", code)
	}
	h.setSkillBody("chat-requirements", h.skills["chat-requirements"].Body) // restore below from repo
	rs, _ := loadRepoSkills(root)
	for _, r := range rs {
		h.setSkillBody(r.ID, r.Body)
	}

	// Empty live Hub project Playbook → exit 1 (repo playbook is only a pointer page).
	h.mu.Lock()
	orig := h.playbook
	h.playbook = ""
	h.mu.Unlock()
	if code := runCheck(args); code != 1 {
		t.Fatalf("empty live playbook check code = %d, want 1", code)
	}
	h.mu.Lock()
	h.playbook = orig
	h.mu.Unlock()
	if code := runCheck(args); code != 0 {
		t.Fatalf("restored baseline code = %d, want 0", code)
	}
}

func TestSyncSkillsDryRunApplyAndVerify(t *testing.T) {
	h, root := newFakeHub(t)
	srv := httptest.NewServer(h.handler())
	defer srv.Close()
	t.Setenv("AG_BOSS_TOKEN", h.token)
	args := []string{"--hub-url", srv.URL, "--repo-root", root}

	// no drift → no PATCH
	if code := runSyncSkills(args); code != 0 {
		t.Fatalf("clean sync code = %d, want 0", code)
	}
	if got := h.patchCount(); got != 0 {
		t.Fatalf("clean sync sent %d PATCHes, want 0", got)
	}

	// Introduce two drifts.
	h.setSkillBody("chat-requirements", "stale platform body")
	h.setSkillBody("write-frame", "stale framing body")

	// default is dry-run: exit 0, no write.
	if code := runSyncSkills(args); code != 0 {
		t.Fatalf("dry-run sync code = %d, want 0", code)
	}
	if got := h.patchCount(); got != 0 {
		t.Fatalf("dry-run sent %d PATCHes, want 0", got)
	}

	// --apply PATCHes both drifted skills.
	if code := runSyncSkills(append(args, "--apply")); code != 0 {
		t.Fatalf("apply sync code = %d, want 0", code)
	}
	if got := h.patchCount(); got != 2 {
		t.Fatalf("apply sent %d PATCHes, want 2", got)
	}
	rs, _ := loadRepoSkills(root)
	want := map[string]string{}
	for _, r := range rs {
		want[r.ID] = r.Body
	}
	h.mu.Lock()
	for _, p := range h.patches {
		if len(p.keys) != 1 || p.keys[0] != "body" {
			t.Errorf("PATCH %s keys = %v, want only [body]", p.id, p.keys)
		}
		if p.body != want[p.id] {
			t.Errorf("PATCH %s body does not match repo body", p.id)
		}
	}
	for id, body := range want {
		if h.skills[id].Body != body {
			t.Errorf("after apply live skill %s body != repo body", id)
		}
	}
	h.mu.Unlock()

	// Idempotent: a second --apply sends no new PATCH.
	if code := runSyncSkills(append(args, "--apply")); code != 0 {
		t.Fatalf("second apply sync code = %d, want 0", code)
	}
	if got := h.patchCount(); got != 2 {
		t.Fatalf("second apply sent extra PATCHes: total %d, want 2", got)
	}
}

func TestMissingTokenIsConfigError(t *testing.T) {
	// A missing token must be a usage/config error (exit 2), never a silent pass.
	t.Setenv("AG_BOSS_TOKEN", "")
	code := runCheck([]string{"--hub-url", "http://127.0.0.1:1", "--repo-root", "../.."})
	if code != 2 {
		t.Fatalf("missing token code = %d, want 2", code)
	}
}

func TestRepoDocsAnchorsAgree(t *testing.T) {
	root, _ := filepath.Abs("../..")
	wantPrompt, err := sourcePromptVersion(root)
	if err != nil {
		t.Fatalf("sourcePromptVersion: %v", err)
	}
	for _, r := range evaluateAnchorSpecs(root, promptAnchorSpecs, wantPrompt) {
		if !r.OK {
			t.Errorf("prompt anchor %q: got=%q want=%q err=%q", r.Name, r.Got, r.Want, r.Err)
		}
	}
	// The release anchors must at least agree with each other (the live check
	// compares them to GET /api/v1/health's version). While the guide docs are
	// removed there are no release anchors.
	if len(releaseAnchorSpecs) == 0 {
		return
	}
	first := ""
	for _, r := range evaluateAnchorSpecs(root, releaseAnchorSpecs, "") {
		if r.Got == "" {
			t.Errorf("release anchor %q not found: %q", r.Name, r.Err)
			continue
		}
		if first == "" {
			first = r.Got
		} else if r.Got != first {
			t.Errorf("release anchor %q=%q disagrees with %q", r.Name, r.Got, first)
		}
	}
	if first == "" {
		t.Fatalf("no release anchor captured")
	}
}

func TestEvaluateAnchorSpecsDetectsDrift(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("当前 PromptVersion = prompt-v8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	specs := []anchorSpec{{Name: "a", File: "a.md", Pattern: `PromptVersion = (prompt-v[0-9]+)`}}
	if res := evaluateAnchorSpecs(dir, specs, "prompt-v8"); !res[0].OK {
		t.Fatalf("matching anchor should be OK: %+v", res[0])
	}
	if res := evaluateAnchorSpecs(dir, specs, "prompt-v9"); res[0].OK || res[0].Got != "prompt-v8" {
		t.Fatalf("drifted anchor should be flagged: %+v", res[0])
	}
	if res := evaluateAnchorSpecs(dir, []anchorSpec{{Name: "missing", File: "a.md", Pattern: `nope-([0-9]+)`}}, "x"); res[0].OK || res[0].Err == "" {
		t.Fatalf("missing anchor should carry an error: %+v", res[0])
	}
}
