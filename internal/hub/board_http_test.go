package hub

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/events"
)

func hubBoardEventsSince(env *testEnv, after int64, typ string) []events.Event {
	replay, _, cancel := env.app.Bus().Subscribe(after, 256)
	cancel()
	out := []events.Event{}
	for _, ev := range replay {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

func hubBoardDecodeData(t *testing.T, ev events.Event) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		t.Fatalf("decode event %s data: %v", ev.Type, err)
	}
	return data
}

func hubBoardAuditCount(t *testing.T, env *testEnv, action string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatalf("count audit %s: %v", action, err)
	}
	return n
}

func hubBoardWorkChangedCount(t *testing.T, env *testEnv, agentID string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM notices WHERE agent_id = ? AND kind = 'work.changed'`, agentID).Scan(&n); err != nil {
		t.Fatalf("count work.changed notices: %v", err)
	}
	return n
}

func hubBoardLatestNoticePayload(t *testing.T, env *testEnv, agentID string) map[string]any {
	t.Helper()
	var payload string
	if err := env.db.QueryRow(
		`SELECT payload FROM notices WHERE agent_id = ? AND kind = 'work.changed' ORDER BY rowid DESC LIMIT 1`, agentID,
	).Scan(&payload); err != nil {
		t.Fatalf("read work.changed notice payload: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(payload), &out); err != nil {
		t.Fatalf("decode notice payload %q: %v", payload, err)
	}
	return out
}

// TestBossProjectBoardHTTPAndMCPConflict pins the Boss HTTP routes
// GET /api/v1/projects/{id}/board and POST /api/v1/projects/{id}/board/ops
// sharing the board_read/board_edit app path, Boss auth, HTTP+MCP CONFLICT
// details.actual, and Boss-only audit/SSE/CoS-notice side effects.
func TestBossProjectBoardHTTPAndMCPConflict(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, _ := env.createLeader("HTTP Board Leader", "fake", "")

	// CoS exists so Boss edits notify it via work.changed.
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	cosID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)

	projData, errPayload := env.toolData(leaderToken, "project_create", map[string]any{"name": "HTTP Board Project"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	const rel = "docs/http.board.jsonl"
	absPath := filepath.Join(env.dir, "projects", projectID, "knowledge", "docs", "http.board.jsonl")

	// Boss-only auth on both endpoints.
	if status, _ := env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path="+rel, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET board without token = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path="+rel, leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("GET board with agent token = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", leaderToken, map[string]any{
		"path": rel, "ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}},
	}); status != http.StatusForbidden {
		t.Fatalf("POST board ops with agent token = %d, want 403", status)
	}

	// GET missing board returns empty arrays and does not create the file.
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path=./"+rel, env.boss, nil)
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("GET missing board = %d %v", status, body)
	}
	read := body["data"].(map[string]any)
	if read["projectId"] != projectID || read["path"] != rel || read["href"] != "/projects/"+projectID+"/docs/"+rel {
		t.Fatalf("GET missing board data = %v", read)
	}
	if nodes, ok := read["nodes"].([]any); !ok || len(nodes) != 0 {
		t.Fatalf("GET missing board nodes = %v, want []", read["nodes"])
	}
	if bad, ok := read["badLines"].([]any); !ok || len(bad) != 0 {
		t.Fatalf("GET missing board badLines = %v, want []", read["badLines"])
	}
	if _, err := os.Stat(absPath); !os.IsNotExist(err) {
		t.Fatalf("GET board created file: stat err=%v", err)
	}

	// Read error mapping: missing project 404, invalid paths 400.
	if status, body = env.do(http.MethodGet, "/api/v1/projects/proj_missing/board?path="+rel, env.boss, nil); status != http.StatusNotFound || errCodeOf(body) != shared.CodeNotFound {
		t.Fatalf("GET board missing project = %d %v, want 404 NOT_FOUND", status, body)
	}
	for _, badPath := range []string{"docs/readme.md", "../x.board.jsonl"} {
		if status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path="+badPath, env.boss, nil); status != http.StatusBadRequest || errCodeOf(body) != shared.CodeBadArg {
			t.Fatalf("GET board path %q = %d %v, want 400 BAD_ARG", badPath, status, body)
		}
	}

	// Invalid POST bodies/ops write nothing and emit nothing.
	auditBefore := hubBoardAuditCount(t, env, "board.edit")
	busBefore := env.app.Bus().LastID()
	for _, tc := range []struct {
		name   string
		body   map[string]any
		status int
		code   string
	}{
		{"missing ops", map[string]any{"path": rel}, http.StatusBadRequest, shared.CodeBadArg},
		{"empty ops", map[string]any{"path": rel, "ops": []any{}}, http.StatusBadRequest, shared.CodeBadArg},
		{"invalid extension", map[string]any{"path": "docs/readme.md", "ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}}}, http.StatusBadRequest, shared.CodeBadArg},
		{"unknown op", map[string]any{"path": rel, "ops": []map[string]any{{"op": "poke"}}}, http.StatusBadRequest, shared.CodeBadArg},
	} {
		status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, tc.body)
		if status != tc.status || errCodeOf(body) != tc.code {
			t.Fatalf("%s = %d %v, want %d %s", tc.name, status, body, tc.status, tc.code)
		}
	}
	if _, err := os.Stat(absPath); !os.IsNotExist(err) {
		t.Fatalf("invalid POST created board file: stat err=%v", err)
	}
	if got := hubBoardAuditCount(t, env, "board.edit"); got != auditBefore {
		t.Fatalf("invalid POST wrote audit: %d -> %d", auditBefore, got)
	}
	if evs := hubBoardEventsSince(env, busBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("invalid POST emitted board.updated: %v", evs)
	}
	if status, body = env.do(http.MethodPost, "/api/v1/projects/proj_missing/board/ops", env.boss, map[string]any{
		"path": rel, "ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}},
	}); status != http.StatusNotFound || errCodeOf(body) != shared.CodeNotFound {
		t.Fatalf("POST missing project = %d %v, want 404 NOT_FOUND", status, body)
	}

	// Boss create: response shape, file, audit actor=boss, SSE, CoS notice.
	busBefore = env.app.Bus().LastID()
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": rel,
		"ops": []map[string]any{
			{"op": "insert", "type": "markdown", "text": "# HTTP 白板节点\n\nHTTPBODY 内容"},
			{"op": "insert", "type": "link", "url": "https://example.com/http"},
		},
	})
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("POST board create = %d %v", status, body)
	}
	created := body["data"].(map[string]any)
	if created["projectId"] != projectID || created["path"] != rel {
		t.Fatalf("POST create metadata = %v", created)
	}
	changed := created["changed"].([]any)
	if len(changed) != 2 {
		t.Fatalf("POST create changed = %v, want 2", created["changed"])
	}
	mdChanged := changed[0].(map[string]any)
	linkChanged := changed[1].(map[string]any)
	mdID := mdChanged["id"].(string)
	linkID := linkChanged["id"].(string)
	if mdChanged["rev"] != float64(1) || mdChanged["type"] != "markdown" || mdChanged["text"] != "# HTTP 白板节点\n\nHTTPBODY 内容" ||
		mdChanged["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+mdID {
		t.Fatalf("POST create markdown changed = %v", mdChanged)
	}
	if linkChanged["rev"] != float64(1) || linkChanged["type"] != "link" || linkChanged["url"] != "https://example.com/http" ||
		linkChanged["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+linkID {
		t.Fatalf("POST create link changed = %v", linkChanged)
	}
	raw, err := os.ReadFile(absPath)
	if err != nil || !strings.Contains(string(raw), "HTTPBODY 内容") {
		t.Fatalf("board file missing/unwritten at %s: err=%v raw=%q", absPath, err, raw)
	}

	var actor, delegatedBy, target, detail string
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(target, ''), detail FROM audit_log WHERE action = 'board.edit' ORDER BY rowid DESC LIMIT 1`,
	).Scan(&actor, &delegatedBy, &target, &detail); err != nil {
		t.Fatalf("read boss board.edit audit: %v", err)
	}
	if actor != shared.BossMemberID || delegatedBy != "" || target != projectID+":"+rel {
		t.Fatalf("boss audit = actor:%q delegated:%q target:%q", actor, delegatedBy, target)
	}
	var auditDetail map[string]any
	if err := json.Unmarshal([]byte(detail), &auditDetail); err != nil {
		t.Fatalf("decode board.edit audit detail: %v", err)
	}
	if auditDetail["projectId"] != projectID || auditDetail["path"] != rel || auditDetail["action"] != "create" {
		t.Fatalf("boss audit detail = %v", auditDetail)
	}
	if ids, _ := auditDetail["changedIds"].([]any); len(ids) != 2 || ids[0] != mdID || ids[1] != linkID {
		t.Fatalf("boss audit changedIds = %v", auditDetail["changedIds"])
	}
	if strings.Contains(detail, "HTTPBODY 内容") {
		t.Fatalf("boss audit detail leaked full node text: %s", detail)
	}

	evs := hubBoardEventsSince(env, busBefore, "board.updated")
	if len(evs) != 1 {
		t.Fatalf("boss create board.updated count = %d, want 1", len(evs))
	}
	if !env.app.BossEventVisible("board.updated", evs[0].Data) {
		t.Fatalf("board.updated hidden from boss SSE")
	}
	evData := hubBoardDecodeData(t, evs[0])
	if evData["projectId"] != projectID || evData["path"] != rel || evData["action"] != "create" || evData["actorId"] != shared.BossMemberID {
		t.Fatalf("boss board.updated payload = %v", evData)
	}
	if ids, _ := evData["changedIds"].([]any); len(ids) != 2 || ids[0] != mdID || ids[1] != linkID {
		t.Fatalf("boss board.updated changedIds = %v", evData["changedIds"])
	}
	if evChanged := evData["changed"].([]any); len(evChanged) != 2 || evChanged[0].(map[string]any)["id"] != mdID {
		t.Fatalf("boss board.updated changed = %v", evData["changed"])
	}

	if got := hubBoardWorkChangedCount(t, env, cosID); got != 1 {
		t.Fatalf("cos work.changed notices = %d, want 1", got)
	}
	notice := hubBoardLatestNoticePayload(t, env, cosID)
	if notice["message"] != "Boss 改了 http.board.jsonl 的『HTTP 白板节点』" || notice["projectId"] != projectID ||
		notice["path"] != rel || notice["nodeId"] != mdID {
		t.Fatalf("boss create CoS notice = %v", notice)
	}

	// GET after create returns current nodes with hrefs.
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path="+rel, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET board after create = %d %v", status, body)
	}
	read = body["data"].(map[string]any)
	nodes := read["nodes"].([]any)
	if len(nodes) != 2 {
		t.Fatalf("GET board nodes after create = %v, want 2", read["nodes"])
	}
	n0 := nodes[0].(map[string]any)
	if n0["id"] != mdID || n0["rev"] != float64(1) || n0["type"] != "markdown" || n0["text"] != "# HTTP 白板节点\n\nHTTPBODY 内容" ||
		n0["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+mdID {
		t.Fatalf("GET board node 0 = %v", n0)
	}
	n1 := nodes[1].(map[string]any)
	if n1["id"] != linkID || n1["type"] != "link" || n1["url"] != "https://example.com/http" || n1["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+linkID {
		t.Fatalf("GET board node 1 = %v", n1)
	}

	// Boss update: action edit, new notice title from updated node text.
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": rel,
		"ops":  []map[string]any{{"op": "update", "id": mdID, "rev": 1, "text": "# HTTP 白板节点 改\n\n更新"}},
	})
	if status != http.StatusOK {
		t.Fatalf("POST board update = %d %v", status, body)
	}
	updated := body["data"].(map[string]any)
	updatedChanged := updated["changed"].([]any)
	if len(updatedChanged) != 1 {
		t.Fatalf("POST update changed = %v, want 1", updated["changed"])
	}
	up := updatedChanged[0].(map[string]any)
	if up["id"] != mdID || up["rev"] != float64(2) || up["text"] != "# HTTP 白板节点 改\n\n更新" {
		t.Fatalf("POST update changed node = %v", up)
	}
	if got := hubBoardWorkChangedCount(t, env, cosID); got != 2 {
		t.Fatalf("cos work.changed notices after update = %d, want 2", got)
	}
	notice = hubBoardLatestNoticePayload(t, env, cosID)
	if notice["message"] != "Boss 改了 http.board.jsonl 的『HTTP 白板节点 改』" || notice["nodeId"] != mdID {
		t.Fatalf("boss update CoS notice = %v", notice)
	}

	// MCP stale rev error also carries details.actual.
	_, mcpErr := env.toolData(leaderToken, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "update", "id": mdID, "rev": 1, "text": "stale"}},
	})
	if mcpErr == nil || mcpErr["code"] != shared.CodeConflict {
		t.Fatalf("MCP stale board_edit error = %v, want CONFLICT", mcpErr)
	}
	mcpDetails, _ := mcpErr["details"].(map[string]any)
	mcpActual, _ := mcpDetails["actual"].(map[string]any)
	if mcpActual["id"] != mdID || mcpActual["rev"] != float64(2) || mcpActual["type"] != "markdown" || mcpActual["text"] != "# HTTP 白板节点 改\n\n更新" {
		t.Fatalf("MCP conflict details.actual = %v", mcpErr["details"])
	}

	// HTTP stale rev: 409 CONFLICT with details.actual; nothing written/emitted.
	fileBefore, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read board before conflict: %v", err)
	}
	auditBefore = hubBoardAuditCount(t, env, "board.edit")
	noticeBefore := hubBoardWorkChangedCount(t, env, cosID)
	busBefore = env.app.Bus().LastID()
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": rel,
		"ops": []map[string]any{
			{"op": "insert", "type": "markdown", "text": "SHOULD NOT APPEAR"},
			{"op": "update", "id": mdID, "rev": 1, "text": "stale"},
		},
	})
	if status != http.StatusConflict || body["ok"] != false || errCodeOf(body) != shared.CodeConflict {
		t.Fatalf("HTTP stale rev = %d %v, want 409 CONFLICT", status, body)
	}
	errObj := body["error"].(map[string]any)
	details, _ := errObj["details"].(map[string]any)
	actual, _ := details["actual"].(map[string]any)
	if actual["id"] != mdID || actual["rev"] != float64(2) || actual["type"] != "markdown" || actual["text"] != "# HTTP 白板节点 改\n\n更新" {
		t.Fatalf("HTTP conflict details.actual = %v", errObj["details"])
	}
	if fileAfter, err := os.ReadFile(absPath); err != nil || string(fileAfter) != string(fileBefore) {
		t.Fatalf("conflict changed board file: err=%v", err)
	}
	if strings.Contains(string(fileBefore), "SHOULD NOT APPEAR") {
		t.Fatalf("board file contains rolled-back insert: %s", fileBefore)
	}
	if got := hubBoardAuditCount(t, env, "board.edit"); got != auditBefore {
		t.Fatalf("conflict wrote audit: %d -> %d", auditBefore, got)
	}
	if got := hubBoardWorkChangedCount(t, env, cosID); got != noticeBefore {
		t.Fatalf("conflict wrote notice: %d -> %d", noticeBefore, got)
	}
	if evs := hubBoardEventsSince(env, busBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("conflict emitted board.updated: %v", evs)
	}

	// Link node conflict carries the current url in details.actual.
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": rel,
		"ops":  []map[string]any{{"op": "update", "id": linkID, "rev": 1, "url": "https://example.com/http-v2"}},
	})
	if status != http.StatusOK {
		t.Fatalf("POST update link = %d %v", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": rel,
		"ops":  []map[string]any{{"op": "update", "id": linkID, "rev": 1, "url": "https://example.com/stale"}},
	})
	if status != http.StatusConflict || errCodeOf(body) != shared.CodeConflict {
		t.Fatalf("HTTP link stale rev = %d %v, want 409 CONFLICT", status, body)
	}
	actual = body["error"].(map[string]any)["details"].(map[string]any)["actual"].(map[string]any)
	if actual["id"] != linkID || actual["rev"] != float64(2) || actual["type"] != "link" || actual["url"] != "https://example.com/http-v2" {
		t.Fatalf("HTTP link conflict details.actual = %v", actual)
	}

	// HTTP ops share the same board.updated event payload with the app path.
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path="+rel, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET final board = %d %v", status, body)
	}
	finalNodes := body["data"].(map[string]any)["nodes"].([]any)
	if len(finalNodes) != 2 || finalNodes[0].(map[string]any)["rev"] != float64(2) || finalNodes[1].(map[string]any)["rev"] != float64(2) {
		t.Fatalf("final GET board nodes = %v", finalNodes)
	}
}

// TestBossProjectBoardHTTPPathComponentFileIsBadArg pins ENOTDIR-style paths
// (regular file as an intermediate component) as 400 BAD_ARG on both Boss
// board HTTP endpoints without leaking the Hub data-dir absolute path.
func TestBossProjectBoardHTTPPathComponentFileIsBadArg(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, _ := env.createLeader("HTTP Path Error Leader", "fake", "")
	projData, errPayload := env.toolData(leaderToken, "project_create", map[string]any{"name": "HTTP Path Error Project"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	if _, errPayload := env.toolData(leaderToken, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md", "content": "guide body\n",
	}); errPayload != nil {
		t.Fatalf("knowledge_write guide.md: %v", errPayload)
	}
	const blockedRel = "docs/guide.md/x.board.jsonl"
	guideAbs := filepath.Join(env.dir, "projects", projectID, "knowledge", "docs", "guide.md")

	checkBadArg := func(label string, status int, body map[string]any) {
		t.Helper()
		if status != http.StatusBadRequest || errCodeOf(body) != shared.CodeBadArg {
			t.Fatalf("%s = %d %v, want 400 BAD_ARG", label, status, body)
		}
		raw := mustJSON(t, body)
		if strings.Contains(raw, env.dir) {
			t.Fatalf("%s leaked data dir %q: %s", label, env.dir, raw)
		}
		errMsg, _ := body["error"].(map[string]any)["message"].(string)
		if !strings.Contains(errMsg, blockedRel) || !strings.Contains(errMsg, "not a directory") {
			t.Fatalf("%s error message = %q, want relative path and reason", label, errMsg)
		}
	}

	status, body := env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/board?path="+blockedRel, env.boss, nil)
	checkBadArg("GET board path component file", status, body)

	auditBefore := hubBoardAuditCount(t, env, "board.edit")
	busBefore := env.app.Bus().LastID()
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/board/ops", env.boss, map[string]any{
		"path": blockedRel,
		"ops":  []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}},
	})
	checkBadArg("POST board ops path component file", status, body)

	if raw, err := os.ReadFile(guideAbs); err != nil || string(raw) != "guide body\n" {
		t.Fatalf("blocking guide.md changed: raw=%q err=%v", raw, err)
	}
	if got := hubBoardAuditCount(t, env, "board.edit"); got != auditBefore {
		t.Fatalf("bad path POST wrote audit: %d -> %d", auditBefore, got)
	}
	if evs := hubBoardEventsSince(env, busBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("bad path POST emitted board.updated: %v", evs)
	}
}
