package hub

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func hubKnowledgeFTSRows(t *testing.T, env *testEnv, projectID string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM kb_fts WHERE project_id = ?`, projectID).Scan(&n); err != nil {
		t.Fatalf("count kb_fts: %v", err)
	}
	return n
}

func hubKBSearchPaths(t *testing.T, env *testEnv, token, projectID, query string) []string {
	t.Helper()
	data, errPayload := env.toolData(token, "kb_search", map[string]any{"projectId": projectID, "query": query})
	if errPayload != nil {
		t.Fatalf("kb_search %q: %v", query, errPayload)
	}
	out := []string{}
	for _, raw := range data.(map[string]any)["hits"].([]any) {
		out = append(out, raw.(map[string]any)["path"].(string))
	}
	return out
}

// TestBossKnowledgeFileHTTPTreeAndPut pins the issue 6 T3 backend contract:
// GET /projects/{id}/knowledge/tree lists ordinary .md/.markdown and
// *.board.jsonl (not .txt/temp/symlinks), and Boss PUT
// /projects/{id}/knowledge/file creates/overwrites ordinary markdown with
// validation, audit, FTS, SSE, no CoS notice, and no failure side effects.
func TestBossKnowledgeFileHTTPTreeAndPut(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, _ := env.createLeader("HTTP Knowledge Leader", "dsh", "")

	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	cosID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)

	projData, errPayload := env.toolData(leaderToken, "project_create", map[string]any{"name": "HTTP Knowledge Project"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	knowledgeRoot := filepath.Join(env.dir, "projects", projectID, "knowledge")

	const boardRel = "docs/plan.board.jsonl"
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": boardRel,
		"ops":  []map[string]any{{"op": "insert", "type": "markdown", "text": "HTTPBOARD NODE"}},
	})
	if status != http.StatusOK {
		t.Fatalf("POST board create = %d %v", status, body)
	}
	boardAbs := filepath.Join(knowledgeRoot, filepath.FromSlash(boardRel))
	boardBefore, err := os.ReadFile(boardAbs)
	if err != nil {
		t.Fatalf("read board before writes: %v", err)
	}

	docsDir := filepath.Join(knowledgeRoot, "docs")
	for name, content := range map[string]string{
		"notes.txt":       "ignored text",
		".doc-123.tmp":    "ignored temp",
		".doc-456.md.tmp": "ignored temp markdown suffix",
	} {
		if err := os.WriteFile(filepath.Join(docsDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("seed ignored %s: %v", name, err)
		}
	}
	notesBefore, err := os.ReadFile(filepath.Join(docsDir, "notes.txt"))
	if err != nil {
		t.Fatalf("read notes.txt before writes: %v", err)
	}
	outsideDir := t.TempDir()
	outsideTarget := filepath.Join(outsideDir, "outside.md")
	if err := os.WriteFile(outsideTarget, []byte("OUTSIDE ORIGINAL"), 0o600); err != nil {
		t.Fatalf("write outside target: %v", err)
	}
	if err := os.Symlink(outsideTarget, filepath.Join(docsDir, "escape-link.md")); err != nil {
		t.Fatalf("symlink escape file: %v", err)
	}

	auditBefore := hubBoardAuditCount(t, env, "knowledge.write")
	ftsBefore := hubKnowledgeFTSRows(t, env, projectID)
	noticeBefore := hubBoardWorkChangedCount(t, env, cosID)
	busBefore := env.app.Bus().LastID()

	// Boss auth is required.
	if status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/knowledge/file", "", map[string]any{
		"path": "docs/auth.md", "content": "x",
	}); status != http.StatusUnauthorized || errCodeOf(body) != shared.CodeUnauthorized {
		t.Fatalf("PUT without token = %d %v, want 401 UNAUTHORIZED", status, body)
	}
	if status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/knowledge/file", leaderToken, map[string]any{
		"path": "docs/auth.md", "content": "x",
	}); status != http.StatusForbidden || errCodeOf(body) != shared.CodeForbidden {
		t.Fatalf("PUT with agent token = %d %v, want 403 FORBIDDEN", status, body)
	}
	if _, err := os.Lstat(filepath.Join(docsDir, "auth.md")); !os.IsNotExist(err) {
		t.Fatalf("unauthorized PUT created auth.md: %v", err)
	}

	invalidCases := []struct {
		name          string
		targetProject string
		path          string
		content       string
		code          string
		wantBoardHint bool
	}{
		{"missing project", "proj_missing", "docs/ok.md", "x", shared.CodeNotFound, false},
		{"empty path", projectID, "   ", "x", shared.CodeBadArg, false},
		{"board file", projectID, "docs/new.board.jsonl", "x", shared.CodeBadArg, true},
		{"uppercase board", projectID, "docs/new.BOARD.JSONL", "x", shared.CodeBadArg, true},
		{"normalized board", projectID, "docs/./new.board.jsonl", "x", shared.CodeBadArg, true},
		{"existing board", projectID, boardRel, "HACK BOARD", shared.CodeBadArg, true},
		{"txt file", projectID, "docs/new.txt", "x", shared.CodeBadArg, false},
		{"no extension", projectID, "docs/README", "x", shared.CodeBadArg, false},
		{"absolute path", projectID, filepath.Join(docsDir, "abs.md"), "x", shared.CodeBadArg, false},
		{"traversal", projectID, "../escape.md", "x", shared.CodeBadArg, false},
		{"symlink escape", projectID, "docs/escape-link.md", "HACK LINK", shared.CodeBadArg, false},
		{"too large", projectID, "docs/too-big.md", strings.Repeat("x", 256*1024+1), shared.CodeBadArg, false},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := env.do(http.MethodPut, "/api/v1/projects/"+tc.targetProject+"/knowledge/file", env.boss, map[string]any{
				"path": tc.path, "content": tc.content,
			})
			if status != shared.HTTPStatus(tc.code) || errCodeOf(body) != tc.code {
				t.Fatalf("PUT %q = %d %v, want %d %s", tc.path, status, body, shared.HTTPStatus(tc.code), tc.code)
			}
			raw := mustJSON(t, body)
			if strings.Contains(raw, env.dir) || strings.Contains(raw, outsideDir) {
				t.Fatalf("error leaked data directory: %s", raw)
			}
			if tc.wantBoardHint {
				errMsg, _ := body["error"].(map[string]any)["message"].(string)
				if !strings.Contains(errMsg, "board_edit") || !strings.Contains(errMsg, "/board/ops") {
					t.Fatalf("board path error message = %q, want board_edit + /board/ops hint", errMsg)
				}
			}
			if got := hubBoardAuditCount(t, env, "knowledge.write"); got != auditBefore {
				t.Fatalf("rejected PUT wrote audit: %d -> %d", auditBefore, got)
			}
			if got := hubBoardWorkChangedCount(t, env, cosID); got != noticeBefore {
				t.Fatalf("rejected PUT wrote CoS notice: %d -> %d", noticeBefore, got)
			}
			if got := hubKnowledgeFTSRows(t, env, projectID); got != ftsBefore {
				t.Fatalf("rejected PUT changed FTS rows: %d -> %d", ftsBefore, got)
			}
			if evs := hubBoardEventsSince(env, busBefore, "knowledge.updated"); len(evs) != 0 {
				t.Fatalf("rejected PUT emitted knowledge.updated: %v", evs)
			}
			if evs := hubBoardEventsSince(env, busBefore, "board.updated"); len(evs) != 0 {
				t.Fatalf("rejected PUT emitted board.updated: %v", evs)
			}
		})
	}
	if raw, err := os.ReadFile(boardAbs); err != nil || string(raw) != string(boardBefore) {
		t.Fatalf("board changed after rejected PUTs: raw=%q err=%v", raw, err)
	}
	if raw, err := os.ReadFile(filepath.Join(docsDir, "notes.txt")); err != nil || string(raw) != string(notesBefore) {
		t.Fatalf("notes.txt changed after rejected PUTs: raw=%q err=%v", raw, err)
	}
	if raw, err := os.ReadFile(outsideTarget); err != nil || string(raw) != "OUTSIDE ORIGINAL" {
		t.Fatalf("outside symlink target changed after rejected PUTs: raw=%q err=%v", raw, err)
	}
	for _, absent := range []string{
		"auth.md", "new.board.jsonl", "new.BOARD.JSONL", "new.txt", "README", "abs.md", "too-big.md",
	} {
		if _, err := os.Lstat(filepath.Join(docsDir, absent)); !os.IsNotExist(err) {
			t.Fatalf("rejected PUT created %s: %v", absent, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(env.dir, "projects", projectID, "escape.md")); !os.IsNotExist(err) {
		t.Fatalf("traversal created escape.md: %v", err)
	}

	// Create: response, disk truth, GET readback, tree, FTS, audit, SSE.
	const mdRel = "docs/http-guide.md"
	const content1 = "# HTTP Guide\n\nHTTPPUTTOKEN first version\n"
	busBefore = env.app.Bus().LastID()
	status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/knowledge/file", env.boss, map[string]any{
		"path": mdRel, "content": content1,
	})
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("PUT create = %d %v, want 200 ok", status, body)
	}
	data := body["data"].(map[string]any)
	updatedAt, _ := data["updatedAt"].(string)
	if data["projectId"] != projectID || data["path"] != mdRel || data["content"] != content1 ||
		data["bytes"] != float64(len(content1)) || updatedAt == "" {
		t.Fatalf("PUT create data = %v", data)
	}
	if _, perr := time.Parse(time.RFC3339, updatedAt); perr != nil {
		t.Fatalf("PUT create updatedAt %q is not RFC3339: %v", updatedAt, perr)
	}
	mdAbs := filepath.Join(knowledgeRoot, filepath.FromSlash(mdRel))
	if raw, err := os.ReadFile(mdAbs); err != nil || string(raw) != content1 {
		t.Fatalf("created md file = %q err=%v, want %q", raw, err, content1)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/file?path="+mdRel, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET knowledge file = %d %v", status, body)
	}
	read := body["data"].(map[string]any)
	if read["path"] != mdRel || read["content"] != content1 || read["bytes"] != float64(len(content1)) {
		t.Fatalf("GET knowledge file data = %v", read)
	}

	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/tree", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET knowledge tree = %d %v", status, body)
	}
	treeFiles := body["data"].(map[string]any)["files"].([]any)
	seen := map[string]map[string]any{}
	for _, raw := range treeFiles {
		f := raw.(map[string]any)
		seen[f["path"].(string)] = f
	}
	if _, ok := seen[mdRel]; !ok {
		t.Fatalf("tree missing markdown %q: %v", mdRel, seen)
	}
	if _, ok := seen[boardRel]; !ok {
		t.Fatalf("tree missing board %q: %v", boardRel, seen)
	}
	if seen[mdRel]["bytes"] != float64(len(content1)) || seen[mdRel]["modifiedAt"] == "" {
		t.Fatalf("tree markdown metadata = %v", seen[mdRel])
	}
	for _, excluded := range []string{"docs/notes.txt", "docs/.doc-123.tmp", "docs/.doc-456.md.tmp", "docs/escape-link.md"} {
		if _, ok := seen[excluded]; ok {
			t.Fatalf("tree unexpectedly listed %q: %v", excluded, seen)
		}
	}

	if hits := hubKBSearchPaths(t, env, leaderToken, projectID, "HTTPPUTTOKEN"); len(hits) != 1 || hits[0] != mdRel {
		t.Fatalf("kb_search HTTPPUTTOKEN = %v, want [%s]", hits, mdRel)
	}

	var actor, delegatedBy, target, detail string
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(target, ''), detail FROM audit_log WHERE action = 'knowledge.write' ORDER BY rowid DESC LIMIT 1`,
	).Scan(&actor, &delegatedBy, &target, &detail); err != nil {
		t.Fatalf("read knowledge.write audit: %v", err)
	}
	if actor != shared.BossMemberID || delegatedBy != "" || target != projectID+":"+mdRel {
		t.Fatalf("PUT audit = actor:%q delegated:%q target:%q", actor, delegatedBy, target)
	}
	var auditDetail map[string]any
	if err := json.Unmarshal([]byte(detail), &auditDetail); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if auditDetail["projectId"] != projectID || auditDetail["path"] != mdRel ||
		auditDetail["bytes"] != float64(len(content1)) || auditDetail["mode"] != "overwrite" {
		t.Fatalf("PUT audit detail = %v", auditDetail)
	}
	if strings.Contains(detail, "HTTPPUTTOKEN") {
		t.Fatalf("PUT audit leaked content: %s", detail)
	}

	evs := hubBoardEventsSince(env, busBefore, "knowledge.updated")
	if len(evs) != 1 {
		t.Fatalf("knowledge.updated count = %d, want 1: %v", len(evs), evs)
	}
	if !env.app.BossEventVisible("knowledge.updated", evs[0].Data) {
		t.Fatalf("knowledge.updated hidden from boss SSE")
	}
	evData := hubBoardDecodeData(t, evs[0])
	if evData["projectId"] != projectID || evData["path"] != mdRel || evData["action"] != "write" || evData["updatedAt"] != updatedAt {
		t.Fatalf("knowledge.updated payload = %v", evData)
	}
	if got := hubBoardWorkChangedCount(t, env, cosID); got != noticeBefore {
		t.Fatalf("ordinary PUT created CoS notice: %d -> %d", noticeBefore, got)
	}

	// Overwrite: disk/GET/FTS/audit/SSE all reflect the new content.
	const content2 = "# HTTP Guide v2\n\nHTTPSECONDTOKEN overwritten\n"
	busBefore = env.app.Bus().LastID()
	status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/knowledge/file", env.boss, map[string]any{
		"path": mdRel, "content": content2,
	})
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("PUT overwrite = %d %v", status, body)
	}
	data = body["data"].(map[string]any)
	updatedAt, _ = data["updatedAt"].(string)
	if data["content"] != content2 || data["bytes"] != float64(len(content2)) || updatedAt == "" {
		t.Fatalf("PUT overwrite data = %v", data)
	}
	if raw, err := os.ReadFile(mdAbs); err != nil || string(raw) != content2 {
		t.Fatalf("overwritten md file = %q err=%v, want %q", raw, err, content2)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/file?path="+mdRel, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["content"] != content2 {
		t.Fatalf("GET overwritten file = %d %v", status, body)
	}
	if hits := hubKBSearchPaths(t, env, leaderToken, projectID, "HTTPPUTTOKEN"); len(hits) != 0 {
		t.Fatalf("old PUT content still searchable: %v", hits)
	}
	if hits := hubKBSearchPaths(t, env, leaderToken, projectID, "HTTPSECONDTOKEN"); len(hits) != 1 || hits[0] != mdRel {
		t.Fatalf("kb_search HTTPSECONDTOKEN = %v, want [%s]", hits, mdRel)
	}
	if got := hubBoardAuditCount(t, env, "knowledge.write"); got != auditBefore+2 {
		t.Fatalf("knowledge.write audit count = %d, want %d", got, auditBefore+2)
	}
	evs = hubBoardEventsSince(env, busBefore, "knowledge.updated")
	if len(evs) != 1 {
		t.Fatalf("overwrite knowledge.updated count = %d, want 1", len(evs))
	}
	evData = hubBoardDecodeData(t, evs[0])
	if evData["projectId"] != projectID || evData["path"] != mdRel || evData["action"] != "write" || evData["updatedAt"] != updatedAt {
		t.Fatalf("overwrite knowledge.updated payload = %v", evData)
	}
	if got := hubBoardWorkChangedCount(t, env, cosID); got != noticeBefore {
		t.Fatalf("overwrite PUT created CoS notice: %d -> %d", noticeBefore, got)
	}

	// .markdown is accepted by the same route and listed by the tree.
	const markdownRel = "docs/readme.markdown"
	status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/knowledge/file", env.boss, map[string]any{
		"path": markdownRel, "content": "MARKDOWNHTTPTOKEN\n",
	})
	if status != http.StatusOK {
		t.Fatalf("PUT .markdown = %d %v", status, body)
	}
	if hits := hubKBSearchPaths(t, env, leaderToken, projectID, "MARKDOWNHTTPTOKEN"); len(hits) != 1 || hits[0] != markdownRel {
		t.Fatalf("kb_search .markdown before rebuild = %v, want [%s]", hits, markdownRel)
	}
	if _, errPayload := env.toolData(leaderToken, "kb_index", map[string]any{"projectId": projectID}); errPayload != nil {
		t.Fatalf("kb_index after .markdown: %v", errPayload)
	}
	if hits := hubKBSearchPaths(t, env, leaderToken, projectID, "MARKDOWNHTTPTOKEN"); len(hits) != 1 || hits[0] != markdownRel {
		t.Fatalf("kb_search .markdown after rebuild = %v, want [%s]", hits, markdownRel)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/tree", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET tree after .markdown = %d %v", status, body)
	}
	foundMarkdown := false
	for _, raw := range body["data"].(map[string]any)["files"].([]any) {
		if raw.(map[string]any)["path"] == markdownRel {
			foundMarkdown = true
		}
	}
	if !foundMarkdown {
		t.Fatalf("tree missing .markdown file after kb_index: %v", body)
	}
}

// TestKnowledgeTreeHTTPRejectsSiblingProjectSymlink pins the HTTP tree/file
// endpoints against p1 -> p2 sibling symlinks inside the same data dir: the
// project identity check rejects them without leaking p2 files, while p2
// itself still lists normally.
func TestKnowledgeTreeHTTPRejectsSiblingProjectSymlink(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, _ := env.createLeader("HTTP Tree Symlink Leader", "dsh", "")

	createProject := func(name string) string {
		t.Helper()
		data, errPayload := env.toolData(leaderToken, "project_create", map[string]any{"name": name})
		if errPayload != nil {
			t.Fatalf("project_create %s: %v", name, errPayload)
		}
		return data.(map[string]any)["id"].(string)
	}
	p1 := createProject("Tree Symlink P1")
	p2 := createProject("Tree Symlink P2")

	status, body := env.do(http.MethodPut, "/api/v1/projects/"+p2+"/knowledge/file", env.boss, map[string]any{
		"path": "secret.md", "content": "SIBLINGSECRET",
	})
	if status != http.StatusOK {
		t.Fatalf("seed p2 file = %d %v", status, body)
	}
	p1Dir := filepath.Join(env.dir, "projects", p1)
	p2Dir := filepath.Join(env.dir, "projects", p2)
	if err := os.RemoveAll(p1Dir); err != nil {
		t.Fatalf("clear p1 dir: %v", err)
	}
	if err := os.Symlink(p2Dir, p1Dir); err != nil {
		t.Fatalf("symlink p1 -> p2: %v", err)
	}

	status, body = env.do(http.MethodGet, "/api/v1/projects/"+p1+"/knowledge/tree", env.boss, nil)
	if status == http.StatusOK || errCodeOf(body) != shared.CodeInternal {
		t.Fatalf("p1->p2 tree = %d %v, want non-200 INTERNAL", status, body)
	}
	raw := mustJSON(t, body)
	if strings.Contains(raw, "secret.md") || strings.Contains(raw, "SIBLINGSECRET") || strings.Contains(raw, env.dir) {
		t.Fatalf("p1->p2 tree leaked p2 data/data dir: %s", raw)
	}

	status, body = env.do(http.MethodGet, "/api/v1/projects/"+p1+"/knowledge/file?path=secret.md", env.boss, nil)
	if status == http.StatusOK || strings.Contains(mustJSON(t, body), "SIBLINGSECRET") {
		t.Fatalf("p1->p2 file read = %d %v, want rejected without p2 content", status, body)
	}
	if _, errPayload := env.toolData(leaderToken, "kb_index", map[string]any{"projectId": p1}); errPayload == nil {
		t.Fatalf("p1->p2 kb_index succeeded, want error")
	}

	status, body = env.do(http.MethodGet, "/api/v1/projects/"+p2+"/knowledge/tree", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("p2 tree = %d %v", status, body)
	}
	found := false
	for _, file := range body["data"].(map[string]any)["files"].([]any) {
		if file.(map[string]any)["path"] == "secret.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("p2 tree missing secret.md: %v", body)
	}
}
