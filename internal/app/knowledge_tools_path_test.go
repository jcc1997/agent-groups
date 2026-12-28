package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
)

func kbFTSPaths(t *testing.T, env *appEnv, projectID string) []string {
	t.Helper()
	rows, err := env.db.Query(`SELECT path FROM kb_fts WHERE project_id = ? ORDER BY path`, projectID)
	if err != nil {
		t.Fatalf("query kb_fts paths: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatalf("scan kb_fts path: %v", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate kb_fts paths: %v", err)
	}
	return paths
}

func kbFTSTextFor(t *testing.T, env *appEnv, projectID, rel string) string {
	t.Helper()
	var text string
	if err := env.db.QueryRow(`SELECT text FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, rel).Scan(&text); err != nil {
		t.Fatalf("read kb_fts text for %q: %v", rel, err)
	}
	return text
}

func kbSearchPaths(t *testing.T, env *appEnv, agentID, projectID, query string) []string {
	t.Helper()
	out, serr := env.callTool(agentID, "kb_search", map[string]any{"projectId": projectID, "query": query})
	if serr != nil {
		t.Fatalf("kb_search %q: %v", query, serr)
	}
	rawHits, _ := out.(map[string]any)["hits"].([]any)
	paths := make([]string, 0, len(rawHits))
	for _, rawHit := range rawHits {
		hit, _ := rawHit.(map[string]any)
		path, _ := hit["path"].(string)
		paths = append(paths, path)
	}
	return paths
}

func kbAuditCount(t *testing.T, env *appEnv) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatalf("count audit_log: %v", err)
	}
	return n
}

func latestKBAuditTarget(t *testing.T, env *appEnv, action string) string {
	t.Helper()
	var target string
	if err := env.db.QueryRow(`SELECT COALESCE(target, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`, action).Scan(&target); err != nil {
		t.Fatalf("latest audit target for %s: %v", action, err)
	}
	return target
}

// TestKBWritePathNormalizationUnifiesDiskFTSAuditAndResponse pins that
// kb_write/kb_read/kb_delete normalize relative paths once at entry and use
// the same canonical key everywhere: disk write, FTS row, audit target and
// tool response. Non-canonical spellings must not create duplicate or stale
// FTS rows.
func TestKBWritePathNormalizationUnifiesDiskFTSAuditAndResponse(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("KB Path Leader")
	projectID := createBoardProject(t, env, leaderID, "KB Path Project")
	root := filepath.Join(env.dir, "projects", projectID, "knowledge")

	write := func(path, content string) map[string]any {
		t.Helper()
		out, serr := env.callTool(leaderID, "kb_write", map[string]any{
			"projectId": projectID, "path": path, "content": content,
		})
		if serr != nil {
			t.Fatalf("kb_write %q: %v", path, serr)
		}
		return out.(map[string]any)
	}

	out := write("./guide.md", "ALPHAOLD first version")
	if out["path"] != "guide.md" {
		t.Fatalf("kb_write ./guide.md response path = %v, want guide.md", out["path"])
	}
	if _, has := out["absPath"]; has {
		t.Fatalf("kb_write response must not expose absPath: %v", out)
	}
	if _, err := os.Stat(filepath.Join(root, "guide.md")); err != nil {
		t.Fatalf("normalized file missing at guide.md: %v", err)
	}
	if got := kbFTSPaths(t, env, projectID); len(got) != 1 || got[0] != "guide.md" {
		t.Fatalf("FTS paths after ./guide.md write = %v, want [guide.md]", got)
	}
	if got := latestKBAuditTarget(t, env, "kb.write"); got != "guide.md" {
		t.Fatalf("kb.write audit target = %q, want guide.md", got)
	}

	// The same file written under its canonical spelling must update the same
	// FTS row, not append a duplicate.
	out = write("guide.md", "BETANEW second version")
	if out["path"] != "guide.md" {
		t.Fatalf("kb_write guide.md response path = %v", out["path"])
	}
	if got := kbFTSPaths(t, env, projectID); len(got) != 1 || got[0] != "guide.md" {
		t.Fatalf("FTS paths after canonical rewrite = %v, want [guide.md]", got)
	}
	if got := kbSearchPaths(t, env, leaderID, projectID, "ALPHAOLD"); len(got) != 0 {
		t.Fatalf("stale token still searchable: %v", got)
	}
	if got := kbSearchPaths(t, env, leaderID, projectID, "BETANEW"); len(got) != 1 || got[0] != "guide.md" {
		t.Fatalf("new token search = %v, want [guide.md]", got)
	}

	// kb_read accepts the non-canonical spelling and returns the canonical path.
	read, serr := env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "./guide.md",
	})
	if serr != nil {
		t.Fatalf("kb_read ./guide.md: %v", serr)
	}
	readMap := read.(map[string]any)
	if readMap["path"] != "guide.md" || !strings.Contains(readMap["content"].(string), "BETANEW") {
		t.Fatalf("kb_read ./guide.md = %v", readMap)
	}

	// Repeated slashes and dot segments collapse to the same key.
	nested := write("dir//nested.md", "NESTEDTOKEN first")
	if nested["path"] != "dir/nested.md" {
		t.Fatalf("kb_write dir//nested.md response path = %v, want dir/nested.md", nested["path"])
	}
	write("dir/./nested.md", "NESTEDTOKEN second")
	if got := kbFTSPaths(t, env, projectID); len(got) != 2 || got[0] != "dir/nested.md" || got[1] != "guide.md" {
		t.Fatalf("FTS paths after nested rewrite = %v, want [dir/nested.md guide.md]", got)
	}
	if got := kbSearchPaths(t, env, leaderID, projectID, "NESTEDTOKEN"); len(got) != 1 || got[0] != "dir/nested.md" {
		t.Fatalf("nested search = %v, want [dir/nested.md]", got)
	}

	// Deleting through a non-canonical spelling removes the canonical file and
	// the canonical FTS row (no stale hit, no leftover "." variant row).
	del, serr := env.callTool(leaderID, "kb_delete", map[string]any{
		"projectId": projectID, "path": "./dir//nested.md",
	})
	if serr != nil {
		t.Fatalf("kb_delete ./dir//nested.md: %v", serr)
	}
	if del.(map[string]any)["deleted"] != "dir/nested.md" {
		t.Fatalf("kb_delete deleted = %v, want dir/nested.md", del)
	}
	if got := latestKBAuditTarget(t, env, "kb.delete"); got != "dir/nested.md" {
		t.Fatalf("kb.delete audit target = %q, want dir/nested.md", got)
	}
	if _, err := os.Stat(filepath.Join(root, "dir", "nested.md")); !os.IsNotExist(err) {
		t.Fatalf("nested.md still on disk after delete: %v", err)
	}
	if got := kbFTSPaths(t, env, projectID); len(got) != 1 || got[0] != "guide.md" {
		t.Fatalf("FTS paths after normalized delete = %v, want [guide.md]", got)
	}
	if got := kbSearchPaths(t, env, leaderID, projectID, "NESTEDTOKEN"); len(got) != 0 {
		t.Fatalf("stale nested token still searchable: %v", got)
	}

	// Delete written under one spelling through the other spelling.
	write("./cross.md", "CROSSTOKEN")
	if _, serr := env.callTool(leaderID, "kb_delete", map[string]any{
		"projectId": projectID, "path": "cross.md",
	}); serr != nil {
		t.Fatalf("kb_delete cross.md: %v", serr)
	}
	if got := kbSearchPaths(t, env, leaderID, projectID, "CROSSTOKEN"); len(got) != 0 {
		t.Fatalf("cross-spelling delete left stale FTS hit: %v", got)
	}

	// Project knowledge free-document tools share the canonical key too and do
	// not expose absPath.
	kw, serr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "./design//api.md", "content": "APITOKEN v1",
	})
	if serr != nil {
		t.Fatalf("knowledge_write project: %v", serr)
	}
	kwMap := kw.(map[string]any)
	if kwMap["path"] != "design/api.md" {
		t.Fatalf("knowledge_write project path = %v, want design/api.md", kwMap["path"])
	}
	if _, has := kwMap["absPath"]; has {
		t.Fatalf("knowledge_write response must not expose absPath: %v", kwMap)
	}
	if got := kbFTSPaths(t, env, projectID); len(got) != 2 || got[0] != "design/api.md" || got[1] != "guide.md" {
		t.Fatalf("FTS paths after knowledge_write = %v, want [design/api.md guide.md]", got)
	}
	kr, serr := env.callTool(leaderID, "knowledge_read", map[string]any{
		"root": "project", "projectId": projectID, "path": "./design/api.md",
	})
	if serr != nil {
		t.Fatalf("knowledge_read normalized path: %v", serr)
	}
	if kr.(map[string]any)["path"] != "design/api.md" || !strings.Contains(kr.(map[string]any)["content"].(string), "APITOKEN") {
		t.Fatalf("knowledge_read normalized result = %v", kr)
	}
	if _, serr := env.callTool(leaderID, "knowledge_delete", map[string]any{
		"root": "project", "projectId": projectID, "path": "design/./api.md",
	}); serr != nil {
		t.Fatalf("knowledge_delete normalized path: %v", serr)
	}
	if got := kbSearchPaths(t, env, leaderID, projectID, "APITOKEN"); len(got) != 0 {
		t.Fatalf("knowledge_delete left stale FTS hit: %v", got)
	}

	// Missing canonical file is NOT_FOUND with the normalized label.
	if _, serr := env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "./missing.md",
	}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("kb_read missing: want NOT_FOUND, got %v", serr)
	}
}

// TestKBWriteRejectsInvalidPathsAndNonMarkdownExtensions pins path validation
// (absolute, traversal, backslash, empty) and the project knowledge extension
// rule (.md/.markdown only) with no file/FTS/audit side effects.
func TestKBWriteRejectsInvalidPathsAndNonMarkdownExtensions(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("KB Reject Leader")
	projectID := createBoardProject(t, env, leaderID, "KB Reject Project")
	root := filepath.Join(env.dir, "projects", projectID, "knowledge")

	if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "allowed.md", "content": "ALLOWEDTOKEN",
	}); serr != nil {
		t.Fatalf("seed allowed.md: %v", serr)
	}
	if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "allowed.markdown", "content": "ALLOWEDMARKTOKEN",
	}); serr != nil {
		t.Fatalf("seed allowed.markdown: %v", serr)
	}
	// Existing legacy non-markdown file: append attempt must reject it without
	// modifying the file.
	legacyAbs := filepath.Join(root, "legacy.txt")
	if err := os.WriteFile(legacyAbs, []byte("LEGACY ORIGINAL"), 0o600); err != nil {
		t.Fatalf("write legacy.txt: %v", err)
	}

	auditBefore := kbAuditCount(t, env)
	ftsBefore := kbFTSPaths(t, env, projectID)

	invalidPaths := []string{
		"../escape.md",
		"docs/../../escape.md",
		"a/../b.md",
		"/etc/passwd.md",
		`..\x.md`,
		`docs\file.md`,
		"bad\x00.md",
	}
	for _, tool := range []string{"kb_write", "kb_delete"} {
		for _, bad := range invalidPaths {
			args := map[string]any{"projectId": projectID, "path": bad}
			if tool == "kb_write" {
				args["content"] = "SHOULD NOT WRITE"
			}
			_, serr := env.callTool(leaderID, tool, args)
			if serr == nil || serr.Code != shared.CodeKnowledgePathInvalid {
				t.Fatalf("%s path %q: want KNOWLEDGE_PATH_INVALID, got %v", tool, bad, serr)
			}
		}
	}
	for _, bad := range invalidPaths {
		_, serr := env.callTool(leaderID, "kb_read", map[string]any{"projectId": projectID, "path": bad})
		if serr == nil || serr.Code != shared.CodeKnowledgePathInvalid {
			t.Fatalf("kb_read path %q: want KNOWLEDGE_PATH_INVALID, got %v", bad, serr)
		}
	}
	for _, bad := range []string{"", "   "} {
		if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
			"projectId": projectID, "path": bad, "content": "x",
		}); serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("kb_write empty path %q: want BAD_ARG, got %v", bad, serr)
		}
	}

	rejectedWrites := []string{"notes.txt", "notes", "data.jsonl", "notes.md.tmp", "dir/"}
	for _, rel := range rejectedWrites {
		_, serr := env.callTool(leaderID, "kb_write", map[string]any{
			"projectId": projectID, "path": rel, "content": "SHOULD NOT WRITE",
		})
		if serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("kb_write non-markdown %q: want BAD_ARG, got %v", rel, serr)
		}
		if !strings.Contains(serr.Message, ".md") || !strings.Contains(serr.Message, ".markdown") {
			t.Fatalf("kb_write non-markdown %q message = %q, want .md/.markdown rule", rel, serr.Message)
		}
	}
	for _, tool := range []string{"kb_write", "knowledge_write", "knowledge_append"} {
		args := map[string]any{"root": "project", "projectId": projectID, "path": "legacy.txt", "content": "SHOULD NOT APPEND"}
		if tool == "kb_write" {
			args = map[string]any{"projectId": projectID, "path": "legacy.txt", "content": "SHOULD NOT APPEND", "mode": "append"}
		}
		_, serr := env.callTool(leaderID, tool, args)
		if serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("%s legacy.txt: want BAD_ARG, got %v", tool, serr)
		}
	}
	if raw, err := os.ReadFile(legacyAbs); err != nil || string(raw) != "LEGACY ORIGINAL" {
		t.Fatalf("legacy.txt changed by rejected append: %q err=%v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(root, "notes.txt")); !os.IsNotExist(err) {
		t.Fatalf("rejected kb_write created notes.txt on disk: %v", err)
	}
	if got := kbAuditCount(t, env); got != auditBefore {
		t.Fatalf("rejected writes/reads wrote audit rows: %d -> %d", auditBefore, got)
	}
	if got := kbFTSPaths(t, env, projectID); len(got) != len(ftsBefore) {
		t.Fatalf("rejected writes changed FTS paths: %v -> %v", ftsBefore, got)
	}

	// Allowed markdown extensions (case-insensitive) still work for both kb_*
	// and project knowledge_* write/append.
	for _, path := range []string{"Upper.MD", "nested/readme.markdown", "Mixed.MarkDown"} {
		out, serr := env.callTool(leaderID, "kb_write", map[string]any{
			"projectId": projectID, "path": path, "content": "MARKDOWNTOKEN",
		})
		if serr != nil {
			t.Fatalf("kb_write allowed %q: %v", path, serr)
		}
		if out.(map[string]any)["path"] != path {
			t.Fatalf("kb_write allowed %q response path = %v", path, out)
		}
	}
	if _, serr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "kdoc.text", "content": "x",
	}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("knowledge_write project .text: want BAD_ARG, got %v", serr)
	}
}

// TestKBWriteAppendConcurrentPreservesAllUpdates pins that concurrent appends
// through kb_write and project knowledge_append are serialized per file with an
// atomic read-modify-write: no update is lost, the file is never half-written,
// and the FTS row ends with the final content.
func TestKBWriteAppendConcurrentPreservesAllUpdates(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("KB Race Leader")
	projectID := createBoardProject(t, env, leaderID, "KB Race Project")
	root := filepath.Join(env.dir, "projects", projectID, "knowledge")

	const header = "HEADER\n"
	if _, serr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "race.md", "content": header,
	}); serr != nil {
		t.Fatalf("seed race.md: %v", serr)
	}

	const workers = 16
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		errs   []error
		tokens = make([]string, 0, workers)
	)
	for i := 0; i < workers; i++ {
		i := i
		token := fmt.Sprintf("RACE-%02d-TOKEN\n", i)
		mu.Lock()
		tokens = append(tokens, token)
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			var (
				tool string
				args map[string]any
			)
			if i%2 == 0 {
				tool = "kb_write"
				path := "race.md"
				if i%4 == 0 {
					path = "./race.md"
				}
				args = map[string]any{"projectId": projectID, "path": path, "content": token, "mode": "append"}
			} else {
				tool = "knowledge_append"
				path := "race.md"
				if i%4 == 1 {
					path = "./race.md"
				}
				args = map[string]any{"root": "project", "projectId": projectID, "path": path, "content": token}
			}
			raw, merr := json.Marshal(args)
			if merr != nil {
				mu.Lock()
				errs = append(errs, merr)
				mu.Unlock()
				return
			}
			if _, err := env.app.CallTool(context.Background(), leaderID, tool, raw); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s #%d: %w", tool, i, err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("concurrent appends failed: %v", errs)
	}

	raw, err := os.ReadFile(filepath.Join(root, "race.md"))
	if err != nil {
		t.Fatalf("read race.md: %v", err)
	}
	content := string(raw)
	if !strings.HasPrefix(content, header) {
		t.Fatalf("race.md lost header: %q", content)
	}
	wantLen := len(header)
	for _, token := range tokens {
		if got := strings.Count(content, token); got != 1 {
			t.Fatalf("token %q appears %d times in race.md, want 1; content=%q", token, got, content)
		}
		wantLen += len(token)
	}
	if len(content) != wantLen {
		t.Fatalf("race.md length = %d, want %d (no lost or extra bytes); content=%q", len(content), wantLen, content)
	}
	if got := kbFTSPaths(t, env, projectID); len(got) != 1 || got[0] != "race.md" {
		t.Fatalf("race FTS paths = %v, want [race.md]", got)
	}
	if ftsText := kbFTSTextFor(t, env, projectID, "race.md"); ftsText != content {
		t.Fatalf("FTS text does not match final file content: fts=%q file=%q", ftsText, content)
	}
	// No temporary write artifacts may remain under the project knowledge root.
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.Contains(d.Name(), ".tmp") {
			t.Fatalf("leftover temp file after atomic writes: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk knowledge root: %v", err)
	}
}
