package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
	fileinfra "agent-groups/internal/infra/files"
	"agent-groups/internal/platform/events"
)

func createBoardProject(t *testing.T, env *appEnv, leaderID, name string) string {
	t.Helper()
	data, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": name})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID, _ := data.(map[string]any)["id"].(string)
	if projectID == "" {
		t.Fatalf("project_create missing id: %v", data)
	}
	return projectID
}

func createBoardNiuma(t *testing.T, env *appEnv, leaderID, name string) string {
	t.Helper()
	created, err := env.app.CreateNiuma(context.Background(), leaderID, shared.WorkerCreateInput{
		Name: name, Runtime: shared.RuntimeDSH, Prompt: "work on boards",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	return created.Agent.ID
}

func createBoardCoS(t *testing.T, env *appEnv) string {
	t.Helper()
	res, err := env.app.CreateCoS(context.Background(), CreateCoSInput{Runtime: shared.RuntimeDSH})
	if err != nil {
		t.Fatalf("create cos: %v", err)
	}
	return res.Agent.ID
}

func boardProjectPath(env *appEnv, projectID, rel string) string {
	return filepath.Join(env.dir, "projects", projectID, "knowledge", filepath.FromSlash(rel))
}

func boardEventsSince(env *appEnv, after int64) []events.Event {
	replay, _, cancel := env.app.Bus().Subscribe(after, 256)
	cancel()
	return replay
}

func boardEventsOfType(env *appEnv, after int64, typ string) []map[string]any {
	out := []map[string]any{}
	for _, ev := range boardEventsSince(env, after) {
		if ev.Type != typ {
			continue
		}
		var data map[string]any
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			continue
		}
		out = append(out, data)
	}
	return out
}

func boardAuditCount(t *testing.T, env *appEnv, action string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatalf("count audit %s: %v", action, err)
	}
	return n
}

func boardWorkChangedNoticeCount(t *testing.T, env *appEnv, agentID string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM notices WHERE agent_id = ? AND kind = ?`, agentID, "work.changed").Scan(&n); err != nil {
		t.Fatalf("count work.changed notices: %v", err)
	}
	return n
}

func changedByType(t *testing.T, result map[string]any, typ string) map[string]any {
	t.Helper()
	changed, _ := result["changed"].([]any)
	for _, raw := range changed {
		item, _ := raw.(map[string]any)
		if item["type"] == typ {
			return item
		}
	}
	t.Fatalf("result changed has no type %q: %v", typ, result)
	return nil
}

// TestBoardReadEditPermissionsAndConflicts pins the board_read/board_edit
// contract: per-role read/write rules (Niuma read-only), path/project errors,
// new-file creation, optional ids filtering, hrefs, atomic batches, and
// CONFLICT details.actual on stale rev (HTTP/MCP share the same error).
func TestBoardReadEditPermissionsAndConflicts(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Board Leader")
	cosID := createBoardCoS(t, env)
	niumaID := createBoardNiuma(t, env, leaderID, "Board Niuma")
	projectID := createBoardProject(t, env, leaderID, "白板项目")
	const rel = "docs/prd.board.jsonl"
	absPath := boardProjectPath(env, projectID, rel)

	// Missing board read: empty nodes + empty badLines, no file created.
	readRes, serr := env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": "./" + rel})
	if serr != nil {
		t.Fatalf("board_read missing board: %v", serr)
	}
	read := readRes.(map[string]any)
	if read["projectId"] != projectID || read["path"] != rel || read["href"] != "/projects/"+projectID+"/docs/"+rel {
		t.Fatalf("board_read metadata = %v", read)
	}
	if nodes, ok := read["nodes"].([]any); !ok || len(nodes) != 0 {
		t.Fatalf("board_read missing nodes = %v, want []", read["nodes"])
	}
	if bad, ok := read["badLines"].([]any); !ok || len(bad) != 0 {
		t.Fatalf("board_read missing badLines = %v, want []", read["badLines"])
	}
	if _, err := os.Stat(absPath); !os.IsNotExist(err) {
		t.Fatalf("board_read created missing board file: stat err=%v", err)
	}

	// Niuma can read the (missing) board too.
	if _, serr := env.callTool(niumaID, "board_read", map[string]any{"projectId": projectID, "path": rel}); serr != nil {
		t.Fatalf("niuma board_read: %v", serr)
	}

	// Project/path validation for read and edit.
	if _, serr := env.callTool(leaderID, "board_read", map[string]any{"projectId": "proj_missing", "path": rel}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("board_read missing project error = %v, want NOT_FOUND", serr)
	}
	if _, serr := env.callTool(leaderID, "board_read", map[string]any{"projectId": "", "path": rel}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("board_read empty project error = %v, want BAD_ARG", serr)
	}
	for _, badPath := range []string{"docs/notboard.md", "../x.board.jsonl", "", "/docs/x.board.jsonl"} {
		if _, serr := env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": badPath}); serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("board_read path %q error = %v, want BAD_ARG", badPath, serr)
		}
		if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
			"projectId": projectID, "path": badPath,
			"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}},
		}); serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("board_edit path %q error = %v, want BAD_ARG", badPath, serr)
		}
	}
	if _, err := os.Stat(absPath); !os.IsNotExist(err) {
		t.Fatalf("invalid board_edit created file: stat err=%v", err)
	}

	// Niuma is read-only: board_edit is FORBIDDEN and writes nothing.
	eventsBefore := env.app.Bus().LastID()
	_, serr = env.callTool(niumaID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "NOPE"}},
	})
	if serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("niuma board_edit error = %v, want FORBIDDEN", serr)
	}
	if _, err := os.Stat(absPath); !os.IsNotExist(err) {
		t.Fatalf("forbidden niuma board_edit created file: stat err=%v", err)
	}
	if got := boardAuditCount(t, env, "board.edit"); got != 0 {
		t.Fatalf("forbidden niuma board_edit wrote %d audits", got)
	}
	if evs := boardEventsOfType(env, eventsBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("forbidden niuma board_edit emitted board.updated: %v", evs)
	}

	// Leader create: one atomic batch with markdown/mermaid/link/image nodes.
	createdRes, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{
			{"op": "insert", "type": "markdown", "text": "# 里程碑\n\n第一版内容"},
			{"op": "insert", "type": "mermaid", "text": "graph TD\nA-->B"},
			{"op": "insert", "type": "link", "url": "https://example.com/spec"},
			{"op": "insert", "type": "image", "url": "https://example.com/pic.png"},
		},
	})
	if serr != nil {
		t.Fatalf("leader board_edit create: %v", serr)
	}
	created := createdRes.(map[string]any)
	if created["projectId"] != projectID || created["path"] != rel {
		t.Fatalf("board_edit create metadata = %v", created)
	}
	changed, _ := created["changed"].([]any)
	if len(changed) != 4 {
		t.Fatalf("board_edit create changed = %v, want 4", created["changed"])
	}
	md := changedByType(t, created, whiteboard.TypeMarkdown)
	mermaid := changedByType(t, created, whiteboard.TypeMermaid)
	link := changedByType(t, created, whiteboard.TypeLink)
	image := changedByType(t, created, whiteboard.TypeImage)
	mdID, _ := md["id"].(string)
	mermaidID, _ := mermaid["id"].(string)
	linkID, _ := link["id"].(string)
	if !whiteboard.ValidNodeID(mdID) || !whiteboard.ValidNodeID(mermaidID) || !whiteboard.ValidNodeID(linkID) {
		t.Fatalf("generated node ids invalid: %v", created["changed"])
	}
	for _, item := range []map[string]any{md, mermaid, link, image} {
		id, _ := item["id"].(string)
		if item["rev"] != float64(1) || item["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+id {
			t.Fatalf("changed node shape = %v", item)
		}
	}
	if md["text"] != "# 里程碑\n\n第一版内容" || mermaid["text"] != "graph TD\nA-->B" || link["url"] != "https://example.com/spec" || image["url"] != "https://example.com/pic.png" {
		t.Fatalf("changed node content = md:%v mermaid:%v link:%v image:%v", md, mermaid, link, image)
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read created board file: %v", err)
	}
	doc := whiteboard.ParseBoard(raw)
	if len(doc.Nodes()) != 4 || len(doc.BadLines()) != 0 {
		t.Fatalf("created board parse = %d nodes / %d bad lines", len(doc.Nodes()), len(doc.BadLines()))
	}

	// Niuma read returns all nodes with hrefs; ids filters in document order.
	readRes, serr = env.callTool(niumaID, "board_read", map[string]any{"projectId": projectID, "path": rel})
	if serr != nil {
		t.Fatalf("niuma board_read created board: %v", serr)
	}
	nodes := readRes.(map[string]any)["nodes"].([]any)
	if len(nodes) != 4 {
		t.Fatalf("board_read nodes = %d, want 4", len(nodes))
	}
	first := nodes[0].(map[string]any)
	if first["id"] != mdID || first["rev"] != float64(1) || first["type"] != "markdown" || first["text"] != "# 里程碑\n\n第一版内容" || first["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+mdID {
		t.Fatalf("board_read first node = %v", first)
	}
	filteredRes, serr := env.callTool(niumaID, "board_read", map[string]any{
		"projectId": projectID, "path": rel, "ids": []string{linkID, mdID},
	})
	if serr != nil {
		t.Fatalf("board_read filtered: %v", serr)
	}
	filtered := filteredRes.(map[string]any)["nodes"].([]any)
	if len(filtered) != 2 || filtered[0].(map[string]any)["id"] != mdID || filtered[1].(map[string]any)["id"] != linkID {
		t.Fatalf("board_read ids filter = %v, want document order [%s %s]", filtered, mdID, linkID)
	}

	// CoS can update; rev increments and read reflects it.
	cosUpdatedRes, serr := env.callTool(cosID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "update", "id": mdID, "rev": 1, "text": "# 里程碑二\n\n更新内容"}},
	})
	if serr != nil {
		t.Fatalf("cos board_edit update: %v", serr)
	}
	cosUpdated := cosUpdatedRes.(map[string]any)
	cosChanged := cosUpdated["changed"].([]any)
	if len(cosChanged) != 1 {
		t.Fatalf("cos update changed = %v, want 1", cosUpdated["changed"])
	}
	cu := cosChanged[0].(map[string]any)
	if cu["id"] != mdID || cu["rev"] != float64(2) || cu["text"] != "# 里程碑二\n\n更新内容" || cu["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+mdID {
		t.Fatalf("cos update changed node = %v", cu)
	}
	readRes, serr = env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": rel, "ids": []string{mdID}})
	if serr != nil {
		t.Fatalf("board_read after cos update: %v", serr)
	}
	if node := readRes.(map[string]any)["nodes"].([]any)[0].(map[string]any); node["rev"] != float64(2) || node["text"] != "# 里程碑二\n\n更新内容" {
		t.Fatalf("board_read after update = %v", node)
	}

	// Move node: link before markdown; changed carries the moved node.
	moveRes, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "move", "id": linkID, "before": mdID}},
	})
	if serr != nil {
		t.Fatalf("board_edit move: %v", serr)
	}
	if mv := moveRes.(map[string]any)["changed"].([]any); len(mv) != 1 || mv[0].(map[string]any)["id"] != linkID {
		t.Fatalf("move changed = %v, want link node", moveRes.(map[string]any)["changed"])
	}
	readRes, serr = env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": rel})
	if serr != nil {
		t.Fatalf("board_read after move: %v", serr)
	}
	if first := readRes.(map[string]any)["nodes"].([]any)[0].(map[string]any); first["id"] != linkID {
		t.Fatalf("board_read order after move first = %v, want link %s", first["id"], linkID)
	}

	// Stale rev: CONFLICT with details.actual carrying the current node; the
	// whole batch (including the preceding valid insert) is rolled back and
	// failed writes emit no audit/event/notice.
	rawBefore, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read board before conflict: %v", err)
	}
	auditBefore := boardAuditCount(t, env, "board.edit")
	busBefore := env.app.Bus().LastID()
	noticesBefore := boardWorkChangedNoticeCount(t, env, cosID)
	_, serr = env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{
			{"op": "insert", "type": "markdown", "text": "SHOULD NOT APPEAR"},
			{"op": "update", "id": mdID, "rev": 1, "text": "stale update"},
		},
	})
	if serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("stale board_edit error = %v, want CONFLICT", serr)
	}
	actual, ok := whiteboard.ConflictActual(serr)
	if !ok || actual.ID != mdID || actual.Rev != 2 || actual.Type != whiteboard.TypeMarkdown || actual.Text != "# 里程碑二\n\n更新内容" {
		t.Fatalf("conflict actual = %+v ok=%v, want current md node", actual, ok)
	}
	// MCP/HTTP wire shape: error.details.actual with id/rev/type/text.
	wire, err := json.Marshal(serr)
	if err != nil {
		t.Fatalf("marshal conflict error: %v", err)
	}
	var wireShape map[string]any
	if err := json.Unmarshal(wire, &wireShape); err != nil {
		t.Fatalf("decode conflict error JSON: %v", err)
	}
	details, _ := wireShape["details"].(map[string]any)
	actualWire, _ := details["actual"].(map[string]any)
	if wireShape["code"] != shared.CodeConflict || actualWire["id"] != mdID || actualWire["rev"] != float64(2) ||
		actualWire["type"] != "markdown" || actualWire["text"] != "# 里程碑二\n\n更新内容" {
		t.Fatalf("conflict wire shape = %s", wire)
	}
	rawAfter, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read board after conflict: %v", err)
	}
	if string(rawAfter) != string(rawBefore) {
		t.Fatalf("failed batch changed board file:\nbefore=%s\nafter=%s", rawBefore, rawAfter)
	}
	if strings.Contains(string(rawAfter), "SHOULD NOT APPEAR") {
		t.Fatalf("failed batch partially applied insert: %s", rawAfter)
	}
	if got := boardAuditCount(t, env, "board.edit"); got != auditBefore {
		t.Fatalf("failed batch wrote audit: %d -> %d", auditBefore, got)
	}
	if got := boardWorkChangedNoticeCount(t, env, cosID); got != noticesBefore {
		t.Fatalf("failed batch wrote notice: %d -> %d", noticesBefore, got)
	}
	if evs := boardEventsOfType(env, busBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("failed batch emitted board.updated: %v", evs)
	}

	// Other edit validation failures also leave the file untouched.
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{"projectId": projectID, "path": rel, "ops": []any{}}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("empty ops error = %v, want BAD_ARG", serr)
	}
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "delete", "id": "nffff", "rev": 1}},
	}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("delete missing node error = %v, want NOT_FOUND", serr)
	}
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": "proj_missing", "path": rel,
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}},
	}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("board_edit missing project error = %v, want NOT_FOUND", serr)
	}
}

// TestBoardReadPreservesBadLines pins read shape and byte preservation of
// malformed/unknown-type lines across reads and valid-node edits.
func TestBoardReadPreservesBadLines(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("BadLine Leader")
	projectID := createBoardProject(t, env, leaderID, "坏行项目")
	const rel = "docs/raw.board.jsonl"
	absPath := boardProjectPath(env, projectID, rel)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		t.Fatalf("mkdir board dir: %v", err)
	}
	validLine := `{"id":"n00a1","rev":1,"type":"markdown","text":"# 好节点\n正文"}`
	badJSON := `this is not json`
	unknownType := `{"id":"n00a2","rev":1,"type":"future","text":"未来类型"}`
	raw := validLine + "\n" + badJSON + "\n" + unknownType + "\n"
	if err := os.WriteFile(absPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write raw board: %v", err)
	}

	readRes, serr := env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": rel})
	if serr != nil {
		t.Fatalf("board_read raw board: %v", serr)
	}
	read := readRes.(map[string]any)
	nodes := read["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("raw board nodes = %v, want 1", nodes)
	}
	n0 := nodes[0].(map[string]any)
	if n0["id"] != "n00a1" || n0["rev"] != float64(1) || n0["type"] != "markdown" || n0["text"] != "# 好节点\n正文" || n0["href"] != "/projects/"+projectID+"/docs/"+rel+"#n00a1" {
		t.Fatalf("raw board valid node = %v", n0)
	}
	badLines := read["badLines"].([]any)
	if len(badLines) != 2 {
		t.Fatalf("raw board badLines = %v, want 2", badLines)
	}
	b0 := badLines[0].(map[string]any)
	if b0["raw"] != badJSON || b0["line"] != float64(2) || b0["error"] == "" {
		t.Fatalf("bad line 0 = %v", b0)
	}
	b1 := badLines[1].(map[string]any)
	if b1["raw"] != unknownType || b1["line"] != float64(3) || b1["error"] == "" || b1["kind"] != whiteboard.BadLineUnknownType {
		t.Fatalf("bad line 1 = %v", b1)
	}
	afterRead, err := os.ReadFile(absPath)
	if err != nil || string(afterRead) != raw {
		t.Fatalf("board_read rewrote raw file: err=%v raw=%q", err, afterRead)
	}

	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "update", "id": "n00a1", "rev": 1, "text": "# 新好节点"}},
	}); serr != nil {
		t.Fatalf("update valid node with bad lines present: %v", serr)
	}
	afterEdit, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read board after update: %v", err)
	}
	for _, preserved := range []string{badJSON, unknownType, `"text":"# 新好节点"`} {
		if !strings.Contains(string(afterEdit), preserved) {
			t.Fatalf("updated board missing %q: %s", preserved, afterEdit)
		}
	}
	readRes, serr = env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": rel})
	if serr != nil {
		t.Fatalf("board_read after update: %v", serr)
	}
	read = readRes.(map[string]any)
	if len(read["nodes"].([]any)) != 1 || len(read["badLines"].([]any)) != 2 {
		t.Fatalf("read after update nodes/badLines = %v / %v", read["nodes"], read["badLines"])
	}
}

// TestBoardEditSideEffectsAndBossNotice pins audit/SSE/notice/git behavior:
// successful tool/HTTP-shared writes emit board.edit audit + board.updated,
// Boss writes additionally notify CoS with work.changed, and failed writes
// emit nothing.
func TestBoardEditSideEffectsAndBossNotice(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("SideEffect Leader")
	cosID := createBoardCoS(t, env)
	projectID := createBoardProject(t, env, leaderID, "副作用项目")
	const rel = "docs/plan.board.jsonl"

	// Leader create (tool path): audit board.edit, SSE board.updated, no notice.
	busBefore := env.app.Bus().LastID()
	createdRes, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "# 阶段目标\n\n详情不应进审计"}},
	})
	if serr != nil {
		t.Fatalf("leader create board: %v", serr)
	}
	created := createdRes.(map[string]any)
	nodeID := created["changed"].([]any)[0].(map[string]any)["id"].(string)

	var actor, delegatedBy, target, detail string
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(target, ''), detail FROM audit_log WHERE action = 'board.edit' ORDER BY id DESC LIMIT 1`,
	).Scan(&actor, &delegatedBy, &target, &detail); err != nil {
		t.Fatalf("read board.edit audit: %v", err)
	}
	if actor != leaderID || delegatedBy != "" || target != projectID+":"+rel {
		t.Fatalf("leader audit = actor:%q delegated:%q target:%q", actor, delegatedBy, target)
	}
	var detailMap map[string]any
	if err := json.Unmarshal([]byte(detail), &detailMap); err != nil {
		t.Fatalf("decode audit detail: %v (%s)", err, detail)
	}
	if detailMap["projectId"] != projectID || detailMap["path"] != rel || detailMap["action"] != "create" {
		t.Fatalf("audit detail = %v", detailMap)
	}
	if ops, _ := detailMap["ops"].([]any); len(ops) != 1 || ops[0] != "insert" {
		t.Fatalf("audit ops = %v, want [insert]", detailMap["ops"])
	}
	if ids, _ := detailMap["changedIds"].([]any); len(ids) != 1 || ids[0] != nodeID {
		t.Fatalf("audit changedIds = %v, want [%s]", detailMap["changedIds"], nodeID)
	}
	if strings.Contains(detail, "详情不应进审计") {
		t.Fatalf("audit detail leaked full node text: %s", detail)
	}

	evs := boardEventsOfType(env, busBefore, "board.updated")
	if len(evs) != 1 {
		t.Fatalf("leader create board.updated events = %d, want 1: %v", len(evs), evs)
	}
	ev := evs[0]
	if ev["projectId"] != projectID || ev["path"] != rel || ev["action"] != "create" || ev["actorId"] != leaderID || ev["href"] != "/projects/"+projectID+"/docs/"+rel {
		t.Fatalf("leader board.updated payload = %v", ev)
	}
	if ids, _ := ev["changedIds"].([]any); len(ids) != 1 || ids[0] != nodeID {
		t.Fatalf("leader board.updated changedIds = %v", ev["changedIds"])
	}
	evChanged, _ := ev["changed"].([]any)
	if len(evChanged) != 1 || evChanged[0].(map[string]any)["id"] != nodeID || evChanged[0].(map[string]any)["href"] != "/projects/"+projectID+"/docs/"+rel+"#"+nodeID {
		t.Fatalf("leader board.updated changed = %v", ev["changed"])
	}
	if !env.app.BossEventVisible("board.updated", mustBoardJSON(t, ev)) {
		t.Fatalf("board.updated hidden from boss SSE")
	}
	if got := boardWorkChangedNoticeCount(t, env, cosID); got != 0 {
		t.Fatalf("leader edit wrote %d work.changed notices, want 0", got)
	}

	// CoS update: actor=cos, delegated_by=boss derived, no Boss notice.
	busBefore = env.app.Bus().LastID()
	if _, serr := env.callTool(cosID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "update", "id": nodeID, "rev": 1, "text": "# 阶段目标改版\n\n第二版"}},
	}); serr != nil {
		t.Fatalf("cos update board: %v", serr)
	}
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), target, detail FROM audit_log WHERE action = 'board.edit' ORDER BY id DESC LIMIT 1`,
	).Scan(&actor, &delegatedBy, &target, &detail); err != nil {
		t.Fatalf("read cos board.edit audit: %v", err)
	}
	if actor != cosID || delegatedBy != shared.BossMemberID || target != projectID+":"+rel {
		t.Fatalf("cos audit = actor:%q delegated:%q target:%q", actor, delegatedBy, target)
	}
	if err := json.Unmarshal([]byte(detail), &detailMap); err != nil {
		t.Fatalf("decode cos audit detail: %v", err)
	}
	if detailMap["action"] != "edit" {
		t.Fatalf("cos audit detail action = %v, want edit", detailMap["action"])
	}
	evs = boardEventsOfType(env, busBefore, "board.updated")
	if len(evs) != 1 || evs[0]["actorId"] != cosID || evs[0]["action"] != "edit" {
		t.Fatalf("cos board.updated = %v", evs)
	}
	if got := boardWorkChangedNoticeCount(t, env, cosID); got != 0 {
		t.Fatalf("cos edit wrote %d work.changed notices, want 0", got)
	}

	// Boss write (shared app path used by HTTP): actor=boss, audit delegated_by
	// empty, SSE actorId=boss, and exactly one CoS work.changed notice.
	busBefore = env.app.Bus().LastID()
	bossRes, err := env.app.EditBoardDocument(ctx, shared.BossMemberID, projectID, rel, []whiteboard.Op{
		{Op: "update", ID: nodeID, Rev: 2, Text: "# 阶段目标改版\n\nBoss 更新"},
	})
	if err != nil {
		t.Fatalf("boss EditBoardDocument: %v", err)
	}
	if len(bossRes.Changed) != 1 || bossRes.Changed[0].ID != nodeID || bossRes.Changed[0].Rev != 3 {
		t.Fatalf("boss edit result = %+v", bossRes)
	}
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), target, detail FROM audit_log WHERE action = 'board.edit' ORDER BY id DESC LIMIT 1`,
	).Scan(&actor, &delegatedBy, &target, &detail); err != nil {
		t.Fatalf("read boss board.edit audit: %v", err)
	}
	if actor != shared.BossMemberID || delegatedBy != "" || target != projectID+":"+rel {
		t.Fatalf("boss audit = actor:%q delegated:%q target:%q", actor, delegatedBy, target)
	}
	evs = boardEventsOfType(env, busBefore, "board.updated")
	if len(evs) != 1 || evs[0]["actorId"] != shared.BossMemberID || evs[0]["action"] != "edit" {
		t.Fatalf("boss board.updated = %v", evs)
	}
	evChanged, _ = evs[0]["changed"].([]any)
	if len(evChanged) != 1 || evChanged[0].(map[string]any)["text"] != "# 阶段目标改版\n\nBoss 更新" {
		t.Fatalf("boss board.updated changed = %v", evs[0]["changed"])
	}

	notices, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil {
		t.Fatalf("list cos notices: %v", err)
	}
	workChanged := []shared.Notice{}
	for _, n := range notices {
		if n.Kind == "work.changed" {
			workChanged = append(workChanged, n)
		}
	}
	if len(workChanged) != 1 {
		t.Fatalf("cos work.changed notices = %d, want 1: %+v", len(workChanged), workChanged)
	}
	var payload map[string]any
	if err := json.Unmarshal(workChanged[0].Payload, &payload); err != nil {
		t.Fatalf("decode notice payload: %v (%s)", err, workChanged[0].Payload)
	}
	wantMsg := "Boss 改了 plan.board.jsonl 的『阶段目标改版』"
	if payload["message"] != wantMsg || payload["projectId"] != projectID || payload["path"] != rel || payload["nodeId"] != nodeID {
		t.Fatalf("work.changed payload = %v, want message %q", payload, wantMsg)
	}
	if line := noticeSystemLine(workChanged[0]); line != wantMsg {
		t.Fatalf("noticeSystemLine = %q, want %q", line, wantMsg)
	}

	// Failed write: no audit, no SSE, no notice, unchanged file.
	fileBefore, err := os.ReadFile(boardProjectPath(env, projectID, rel))
	if err != nil {
		t.Fatalf("read board before failed write: %v", err)
	}
	auditBefore := boardAuditCount(t, env, "board.edit")
	noticeBefore := boardWorkChangedNoticeCount(t, env, cosID)
	busBefore = env.app.Bus().LastID()
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": rel,
		"ops": []map[string]any{{"op": "update", "id": nodeID, "rev": 1, "text": "stale"}},
	}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("stale update error = %v, want CONFLICT", serr)
	}
	if fileAfter, err := os.ReadFile(boardProjectPath(env, projectID, rel)); err != nil || string(fileAfter) != string(fileBefore) {
		t.Fatalf("failed write changed file: err=%v", err)
	}
	if got := boardAuditCount(t, env, "board.edit"); got != auditBefore {
		t.Fatalf("failed write audit count %d -> %d", auditBefore, got)
	}
	if got := boardWorkChangedNoticeCount(t, env, cosID); got != noticeBefore {
		t.Fatalf("failed write notice count %d -> %d", noticeBefore, got)
	}
	if evs := boardEventsOfType(env, busBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("failed write emitted board.updated: %v", evs)
	}
}

func mustBoardJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// TestBoardSearchIndexOnlyNodeText pins the derived FTS behavior: board files
// contribute only valid markdown/mermaid node text, incremental board_edit
// sync replaces/deletes rows (including deleting the row at zero nodes), bad
// lines are never indexed, and kb_index rebuild covers .md + .board.jsonl.
func TestBoardSearchIndexOnlyNodeText(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Search Leader")
	projectID := createBoardProject(t, env, leaderID, "搜索项目")

	// Ordinary markdown remains searchable.
	if _, serr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md",
		"content": "# 普通指南\n\nUNIQUEMARKDOWN 普通文档内容\n",
	}); serr != nil {
		t.Fatalf("knowledge_write guide.md: %v", serr)
	}

	const boardRel = "docs/search.board.jsonl"
	createdRes, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{
			{"op": "insert", "type": "markdown", "text": "# 白板标题\n\nUNIQUEBOARDNODE 第一版节点文字"},
			{"op": "insert", "type": "mermaid", "text": "graph TD\nUNIQUEMERMAID-->B"},
			{"op": "insert", "type": "link", "url": "https://only-in-url.example/secret"},
		},
	})
	if serr != nil {
		t.Fatalf("board_edit search board: %v", serr)
	}
	mdID := changedByType(t, createdRes.(map[string]any), whiteboard.TypeMarkdown)["id"].(string)
	mermaidID := changedByType(t, createdRes.(map[string]any), whiteboard.TypeMermaid)["id"].(string)
	linkID := changedByType(t, createdRes.(map[string]any), whiteboard.TypeLink)["id"].(string)

	var indexed string
	if err := env.db.QueryRow(`SELECT text FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, boardRel).Scan(&indexed); err != nil {
		t.Fatalf("read kb_fts board row: %v", err)
	}
	for _, want := range []string{"UNIQUEBOARDNODE", "UNIQUEMERMAID", "# 白板标题"} {
		if !strings.Contains(indexed, want) {
			t.Fatalf("board FTS text missing %q: %q", want, indexed)
		}
	}
	for _, unwanted := range []string{"only-in-url", `"id"`, `"rev"`, `"type"`, `"nodeId"`, `"markdown"`, `"mermaid"`, `{"`, boardRel} {
		if strings.Contains(indexed, unwanted) {
			t.Fatalf("board FTS text includes JSON/key/url %q: %q", unwanted, indexed)
		}
	}

	searchHits := func(tool, query string, extra map[string]any) []any {
		t.Helper()
		args := map[string]any{"query": query}
		for k, v := range extra {
			args[k] = v
		}
		data, serr := env.callTool(leaderID, tool, args)
		if serr != nil {
			t.Fatalf("%s query %q: %v", tool, query, serr)
		}
		hits, _ := data.(map[string]any)["hits"].([]any)
		return hits
	}
	hitPaths := func(hits []any) []string {
		out := make([]string, 0, len(hits))
		for _, raw := range hits {
			out = append(out, raw.(map[string]any)["path"].(string))
		}
		return out
	}
	kbHit := func(query string) []string {
		return hitPaths(searchHits("kb_search", query, map[string]any{"projectId": projectID}))
	}

	if got := kbHit("UNIQUEBOARDNODE"); len(got) != 1 || got[0] != boardRel {
		t.Fatalf("kb_search UNIQUEBOARDNODE = %v, want [%s]", got, boardRel)
	}
	if got := kbHit("UNIQUEMERMAID"); len(got) != 1 || got[0] != boardRel {
		t.Fatalf("kb_search UNIQUEMERMAID = %v, want [%s]", got, boardRel)
	}
	for _, query := range []string{"only-in-url", mdID, "nodeId", "rev"} {
		if got := kbHit(query); len(got) != 0 {
			t.Fatalf("kb_search %q (JSON/url/id) = %v, want no hits", query, got)
		}
	}
	if got := kbHit("UNIQUEMARKDOWN"); len(got) != 1 || got[0] != "docs/guide.md" {
		t.Fatalf("kb_search normal markdown = %v, want docs/guide.md", got)
	}
	// knowledge_search project root uses the same FTS; kb_context includes only node text.
	projSearch := hitPaths(searchHits("knowledge_search", "UNIQUEBOARDNODE", map[string]any{"root": "project", "projectId": projectID}))
	if len(projSearch) != 1 || projSearch[0] != boardRel {
		t.Fatalf("knowledge_search project UNIQUEBOARDNODE = %v, want [%s]", projSearch, boardRel)
	}
	ctxRes, serr := env.callTool(leaderID, "kb_context", map[string]any{"projectId": projectID, "query": "UNIQUEBOARDNODE"})
	if serr != nil {
		t.Fatalf("kb_context board query: %v", serr)
	}
	ctxData := ctxRes.(map[string]any)
	ctxText, _ := ctxData["context"].(string)
	if !strings.Contains(ctxText, "UNIQUEBOARDNODE") || strings.Contains(ctxText, `"rev"`) || strings.Contains(ctxText, "only-in-url") {
		t.Fatalf("kb_context text = %q", ctxText)
	}

	// Update node text: old text disappears, new text is searchable.
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{{"op": "update", "id": mdID, "rev": 1, "text": "# 白板标题\n\nUNIQUENEWTEXT 第二版节点文字"}},
	}); serr != nil {
		t.Fatalf("board_edit update search board: %v", serr)
	}
	if got := kbHit("UNIQUEBOARDNODE"); len(got) != 0 {
		t.Fatalf("old board node text still searchable: %v", got)
	}
	if got := kbHit("UNIQUENEWTEXT"); len(got) != 1 || got[0] != boardRel {
		t.Fatalf("new board node text hits = %v, want [%s]", got, boardRel)
	}
	if err := env.db.QueryRow(`SELECT text FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, boardRel).Scan(&indexed); err != nil {
		t.Fatalf("read updated kb_fts row: %v", err)
	}
	if strings.Contains(indexed, "UNIQUEBOARDNODE") || !strings.Contains(indexed, "UNIQUENEWTEXT") || !strings.Contains(indexed, "UNIQUEMERMAID") {
		t.Fatalf("updated board FTS text = %q", indexed)
	}

	// Delete one node: only that text disappears; delete the last node: row is removed.
	delRes, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{{"op": "delete", "id": mdID, "rev": 2}},
	})
	if serr != nil {
		t.Fatalf("delete markdown node: %v", serr)
	}
	delChanged := delRes.(map[string]any)["changed"].([]any)
	if len(delChanged) != 1 || delChanged[0].(map[string]any)["id"] != mdID || delChanged[0].(map[string]any)["text"] != "# 白板标题\n\nUNIQUENEWTEXT 第二版节点文字" {
		t.Fatalf("delete changed node = %v", delRes.(map[string]any)["changed"])
	}
	if got := kbHit("UNIQUENEWTEXT"); len(got) != 0 {
		t.Fatalf("deleted markdown text still searchable: %v", got)
	}
	if got := kbHit("UNIQUEMERMAID"); len(got) != 1 || got[0] != boardRel {
		t.Fatalf("mermaid text after deleting markdown = %v", got)
	}
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{{"op": "delete", "id": mermaidID, "rev": 1}},
	}); serr != nil {
		t.Fatalf("delete last node: %v", serr)
	}
	if got := kbHit("UNIQUEMERMAID"); len(got) != 0 {
		t.Fatalf("deleted mermaid text still searchable: %v", got)
	}
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{{"op": "delete", "id": linkID, "rev": 1}},
	}); serr != nil {
		t.Fatalf("delete last link node: %v", serr)
	}
	var rowCount int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, boardRel).Scan(&rowCount); err != nil {
		t.Fatalf("count kb_fts row after last delete: %v", err)
	}
	if rowCount != 0 {
		t.Fatalf("kb_fts row still present after board has zero nodes: count=%d", rowCount)
	}

	// A file with bad lines: only its valid node text is indexed, bad line raw
	// text never is, and incremental update keeps preserving bad lines.
	badRel := "docs/bad.board.jsonl"
	badPath := boardProjectPath(env, projectID, badRel)
	if err := os.MkdirAll(filepath.Dir(badPath), 0o700); err != nil {
		t.Fatalf("mkdir bad board dir: %v", err)
	}
	badJSON := `{"id":"n00b2","rev":1,"type":"markdown","text":"BADLINETEXT 坏行`
	unknownType := `{"id":"n00b3","rev":1,"type":"future","text":"BADUNKNOWNTYPE 未知类型"}`
	badRaw := `{"id":"n00b1","rev":1,"type":"markdown","text":"VALIDBADNODE 合法坏文件节点"}` + "\n" + badJSON + "\n" + unknownType + "\n"
	if err := os.WriteFile(badPath, []byte(badRaw), 0o600); err != nil {
		t.Fatalf("write bad board: %v", err)
	}

	indexRes, serr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID})
	if serr != nil {
		t.Fatalf("kb_index: %v", serr)
	}
	if docs, _ := indexRes.(map[string]any)["documents"].(float64); docs != 2 {
		t.Fatalf("kb_index documents = %v, want 2 (guide.md + bad.board.jsonl)", indexRes)
	}
	if err := env.db.QueryRow(`SELECT text FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, badRel).Scan(&indexed); err != nil {
		t.Fatalf("read kb_fts bad board row: %v", err)
	}
	if !strings.Contains(indexed, "VALIDBADNODE") || strings.Contains(indexed, "BADLINETEXT") || strings.Contains(indexed, "BADUNKNOWNTYPE") {
		t.Fatalf("bad board FTS text = %q", indexed)
	}
	if got := kbHit("BADLINETEXT"); len(got) != 0 {
		t.Fatalf("bad line text searchable: %v", got)
	}
	if got := kbHit("BADUNKNOWNTYPE"); len(got) != 0 {
		t.Fatalf("unknown type line text searchable: %v", got)
	}
	if got := kbHit("VALIDBADNODE"); len(got) != 1 || got[0] != badRel {
		t.Fatalf("valid node in bad file hits = %v, want [%s]", got, badRel)
	}
	if got := kbHit("UNIQUEMARKDOWN"); len(got) != 1 || got[0] != "docs/guide.md" {
		t.Fatalf("markdown after kb_index hits = %v, want docs/guide.md", got)
	}

	// Updating the valid node in a file with bad lines syncs FTS and keeps raw bad lines.
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": badRel,
		"ops": []map[string]any{{"op": "update", "id": "n00b1", "rev": 1, "text": "UPDATEDBADVALID 更新后"}},
	}); serr != nil {
		t.Fatalf("update valid node in bad file: %v", serr)
	}
	if got := kbHit("VALIDBADNODE"); len(got) != 0 {
		t.Fatalf("old valid node text still searchable: %v", got)
	}
	if got := kbHit("UPDATEDBADVALID"); len(got) != 1 || got[0] != badRel {
		t.Fatalf("updated valid node hits = %v, want [%s]", got, badRel)
	}
	if got := kbHit("BADLINETEXT"); len(got) != 0 {
		t.Fatalf("bad line text searchable after update: %v", got)
	}
	if raw, err := os.ReadFile(badPath); err != nil || !strings.Contains(string(raw), badJSON) || !strings.Contains(string(raw), unknownType) {
		t.Fatalf("bad lines lost after update: err=%v raw=%s", err, raw)
	}

	// Rebuild from scratch: FTS cleared then kb_index repopulates both roots.
	if _, err := env.db.Exec(`DELETE FROM kb_fts WHERE project_id = ?`, projectID); err != nil {
		t.Fatalf("clear kb_fts: %v", err)
	}
	if _, serr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID}); serr != nil {
		t.Fatalf("kb_index rebuild: %v", serr)
	}
	if got := kbHit("UPDATEDBADVALID"); len(got) != 1 || got[0] != badRel {
		t.Fatalf("rebuilt kb_search board = %v, want [%s]", got, badRel)
	}
	if got := kbHit("UNIQUEMARKDOWN"); len(got) != 1 || got[0] != "docs/guide.md" {
		t.Fatalf("rebuilt kb_search markdown = %v, want docs/guide.md", got)
	}
	if got := kbHit("BADLINETEXT"); len(got) != 0 {
		t.Fatalf("rebuilt index includes bad line text: %v", got)
	}
}

// TestBoardLegacyToolsAndIssueBoardCreationRemoved pins the T2 surface swap:
// old block_*/page_* tools are unregistered, board_read/board_edit are present,
// and issue_create no longer auto-writes a legacy issue board page.
func TestBoardLegacyToolsAndIssueBoardCreationRemoved(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Legacy Board Leader")

	specs := env.app.ToolSpecs()
	names := map[string]bool{}
	for _, spec := range specs {
		names[spec.Name] = true
	}
	if len(specs) != wantToolCount {
		t.Fatalf("tool count = %d, want %d", len(specs), wantToolCount)
	}
	for _, want := range []string{"board_read", "board_edit"} {
		if !names[want] {
			t.Fatalf("tool %q is not registered", want)
		}
	}
	for _, old := range []string{
		"block_read", "block_insert", "block_patch", "block_move", "block_delete",
		"page_create", "page_update", "page_delete",
	} {
		if names[old] {
			t.Fatalf("legacy issue-board tool %q is still registered", old)
		}
	}

	projectID := createBoardProject(t, env, leaderID, "旧白板清理项目")
	issueData, serr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": projectID, "title": "无旧白板 issue",
	})
	if serr != nil {
		t.Fatalf("issue_create: %v", serr)
	}
	issueID := issueData.(map[string]any)["id"].(string)
	for _, legacyDir := range []string{
		filepath.Join(env.dir, "projects", projectID, "issues", issueID, "board"),
		filepath.Join(env.dir, "boards", issueID),
	} {
		if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
			t.Fatalf("issue_create wrote legacy issue board path %s (stat err=%v)", legacyDir, err)
		}
	}
}

// TestBoardPathErrorsMapToBadArgWithoutAbsPath pins ENOTDIR-style path errors
// (a regular file as an intermediate component) as BAD_ARG on board_read and
// board_edit without leaking the Hub data-dir absolute path.
func TestBoardPathErrorsMapToBadArgWithoutAbsPath(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Path Error Leader")
	niumaID := createBoardNiuma(t, env, leaderID, "Path Error Niuma")
	projectID := createBoardProject(t, env, leaderID, "路径错误项目")
	if _, serr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md", "content": "guide body\n",
	}); serr != nil {
		t.Fatalf("knowledge_write guide.md: %v", serr)
	}
	const blockedRel = "docs/guide.md/x.board.jsonl"
	guideAbs := boardProjectPath(env, projectID, "docs/guide.md")

	for _, actor := range []string{leaderID, niumaID} {
		_, serr := env.callTool(actor, "board_read", map[string]any{"projectId": projectID, "path": blockedRel})
		if serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("board_read path-component file error = %v, want BAD_ARG", serr)
		}
		if strings.Contains(serr.Message, env.dir) {
			t.Fatalf("board_read error leaked data dir %q: %q", env.dir, serr.Message)
		}
		if !strings.Contains(serr.Message, blockedRel) || !strings.Contains(serr.Message, "not a directory") {
			t.Fatalf("board_read error = %q, want relative path and reason", serr.Message)
		}
	}

	auditBefore := boardAuditCount(t, env, "board.edit")
	busBefore := env.app.Bus().LastID()
	_, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": blockedRel,
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "x"}},
	})
	if serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("board_edit path-component file error = %v, want BAD_ARG", serr)
	}
	if strings.Contains(serr.Message, env.dir) {
		t.Fatalf("board_edit error leaked data dir %q: %q", env.dir, serr.Message)
	}
	if !strings.Contains(serr.Message, blockedRel) || !strings.Contains(serr.Message, "not a directory") {
		t.Fatalf("board_edit error = %q, want relative path and reason", serr.Message)
	}
	if raw, err := os.ReadFile(guideAbs); err != nil || string(raw) != "guide body\n" {
		t.Fatalf("blocking guide.md changed: raw=%q err=%v", raw, err)
	}
	if got := boardAuditCount(t, env, "board.edit"); got != auditBefore {
		t.Fatalf("bad path board_edit wrote audit: %d -> %d", auditBefore, got)
	}
	if evs := boardEventsOfType(env, busBefore, "board.updated"); len(evs) != 0 {
		t.Fatalf("bad path board_edit emitted board.updated: %v", evs)
	}
}

// TestBoardConcurrentEditsUseLockedSnapshots pins the locked before/after
// snapshot contract: two concurrent inserts (including first-file creation)
// each return/audit/publish only their own node and action; Boss notices use
// only the Boss node's title/id; the final file contains both nodes.
func TestBoardConcurrentEditsUseLockedSnapshots(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Concurrent Board Leader")
	cosID := createBoardCoS(t, env)
	projectID := createBoardProject(t, env, leaderID, "并发白板项目")

	for i := 0; i < 4; i++ {
		rel := fmt.Sprintf("docs/concurrent-%d.board.jsonl", i)
		leaderText := fmt.Sprintf("LeaderOwn%d 内容", i)
		bossText := fmt.Sprintf("BossOwn%d 内容", i)
		busBefore := env.app.Bus().LastID()

		start := make(chan struct{})
		var wg sync.WaitGroup
		var leaderRes, bossRes BoardEditResult
		var leaderErr, bossErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			leaderRes, leaderErr = env.app.EditBoardDocument(ctx, leaderID, projectID, rel, []whiteboard.Op{
				{Op: "insert", Type: whiteboard.TypeMarkdown, Text: leaderText},
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			bossRes, bossErr = env.app.EditBoardDocument(ctx, shared.BossMemberID, projectID, rel, []whiteboard.Op{
				{Op: "insert", Type: whiteboard.TypeMarkdown, Text: bossText},
			})
		}()
		close(start)
		wg.Wait()
		if leaderErr != nil || bossErr != nil {
			t.Fatalf("iteration %d concurrent edits: leader err=%v boss err=%v", i, leaderErr, bossErr)
		}
		if len(leaderRes.Changed) != 1 || leaderRes.Changed[0].Text != leaderText {
			t.Fatalf("iteration %d leader changed = %+v, want only own node", i, leaderRes.Changed)
		}
		if len(bossRes.Changed) != 1 || bossRes.Changed[0].Text != bossText {
			t.Fatalf("iteration %d boss changed = %+v, want only own node", i, bossRes.Changed)
		}
		leaderNodeID := leaderRes.Changed[0].ID
		bossNodeID := bossRes.Changed[0].ID
		if leaderNodeID == bossNodeID {
			t.Fatalf("iteration %d both edits returned same node id %s", i, leaderNodeID)
		}
		if leaderRes.Path != rel || bossRes.Path != rel {
			t.Fatalf("iteration %d result paths = leader:%q boss:%q, want %q", i, leaderRes.Path, bossRes.Path, rel)
		}

		// Final file and read contain both nodes (each node appears once).
		readRes, serr := env.callTool(leaderID, "board_read", map[string]any{"projectId": projectID, "path": rel})
		if serr != nil {
			t.Fatalf("iteration %d board_read final: %v", i, serr)
		}
		nodes := readRes.(map[string]any)["nodes"].([]any)
		if len(nodes) != 2 {
			t.Fatalf("iteration %d final nodes = %v, want 2", i, nodes)
		}
		gotTexts := map[string]string{}
		for _, raw := range nodes {
			n := raw.(map[string]any)
			gotTexts[n["id"].(string)] = n["text"].(string)
		}
		if gotTexts[leaderNodeID] != leaderText || gotTexts[bossNodeID] != bossText {
			t.Fatalf("iteration %d final nodes by id = %v", i, gotTexts)
		}

		// Audits: one per actor, each with only its own changedIds and action;
		// exactly one create (first file writer) and one edit (second writer).
		target := projectID + ":" + rel
		rows, err := env.db.Query(
			`SELECT actor_id, COALESCE(detail, '') FROM audit_log WHERE action = 'board.edit' AND target = ? ORDER BY rowid`, target)
		if err != nil {
			t.Fatalf("iteration %d query audits: %v", i, err)
		}
		type auditRec struct{ actor, detail string }
		var audits []auditRec
		for rows.Next() {
			var rec auditRec
			if err := rows.Scan(&rec.actor, &rec.detail); err != nil {
				rows.Close()
				t.Fatalf("iteration %d scan audit: %v", i, err)
			}
			audits = append(audits, rec)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatalf("iteration %d audit rows: %v", i, err)
		}
		rows.Close()
		if len(audits) != 2 {
			t.Fatalf("iteration %d audits = %d, want 2: %+v", i, len(audits), audits)
		}
		auditActions := map[string]int{}
		for _, rec := range audits {
			var detail map[string]any
			if err := json.Unmarshal([]byte(rec.detail), &detail); err != nil {
				t.Fatalf("iteration %d decode audit detail %q: %v", i, rec.detail, err)
			}
			ids, _ := detail["changedIds"].([]any)
			if len(ids) != 1 {
				t.Fatalf("iteration %d actor %s audit changedIds = %v, want only own node", i, rec.actor, detail["changedIds"])
			}
			switch rec.actor {
			case leaderID:
				if ids[0] != leaderNodeID {
					t.Fatalf("iteration %d leader audit changedIds = %v, want [%s]", i, ids, leaderNodeID)
				}
			case shared.BossMemberID:
				if ids[0] != bossNodeID {
					t.Fatalf("iteration %d boss audit changedIds = %v, want [%s]", i, ids, bossNodeID)
				}
			default:
				t.Fatalf("iteration %d unexpected audit actor %q", i, rec.actor)
			}
			action, _ := detail["action"].(string)
			auditActions[action]++
		}
		if auditActions["create"] != 1 || auditActions["edit"] != 1 {
			t.Fatalf("iteration %d audit actions = %v, want one create + one edit", i, auditActions)
		}

		// SSE: two board.updated events for this path, each actor's payload
		// only carries its own changed node/action.
		evs := boardEventsOfType(env, busBefore, "board.updated")
		eventActions := map[string]int{}
		seenActors := map[string]bool{}
		for _, ev := range evs {
			actor, _ := ev["actorId"].(string)
			if ev["path"] != rel {
				t.Fatalf("iteration %d SSE path = %v, want %q (ev=%v)", i, ev["path"], rel, ev)
			}
			seenActors[actor] = true
			changed, _ := ev["changed"].([]any)
			ids, _ := ev["changedIds"].([]any)
			if len(changed) != 1 || len(ids) != 1 {
				t.Fatalf("iteration %d SSE actor %s changed/changedIds = %v / %v, want only own node", i, actor, ev["changed"], ev["changedIds"])
			}
			node := changed[0].(map[string]any)
			switch actor {
			case leaderID:
				if node["id"] != leaderNodeID || node["text"] != leaderText || ids[0] != leaderNodeID {
					t.Fatalf("iteration %d leader SSE = %v, want own node %s", i, ev, leaderNodeID)
				}
			case shared.BossMemberID:
				if node["id"] != bossNodeID || node["text"] != bossText || ids[0] != bossNodeID {
					t.Fatalf("iteration %d boss SSE = %v, want own node %s", i, ev, bossNodeID)
				}
			default:
				t.Fatalf("iteration %d unexpected SSE actor %q: %v", i, actor, ev)
			}
			action, _ := ev["action"].(string)
			eventActions[action]++
		}
		if len(evs) != 2 || !seenActors[leaderID] || !seenActors[shared.BossMemberID] {
			t.Fatalf("iteration %d SSE events = %v, want leader + boss events", i, evs)
		}
		if eventActions["create"] != 1 || eventActions["edit"] != 1 {
			t.Fatalf("iteration %d SSE actions = %v, want one create + one edit", i, eventActions)
		}

		// Boss notice (only boss writes) uses only the Boss node title/id.
		if got := boardWorkChangedNoticeCount(t, env, cosID); got != i+1 {
			t.Fatalf("iteration %d work.changed notice count = %d, want %d", i, got, i+1)
		}
		var payloadRaw string
		if err := env.db.QueryRow(
			`SELECT payload FROM notices WHERE agent_id = ? AND kind = 'work.changed' ORDER BY rowid DESC LIMIT 1`, cosID,
		).Scan(&payloadRaw); err != nil {
			t.Fatalf("iteration %d read notice payload: %v", i, err)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
			t.Fatalf("iteration %d decode notice payload: %v", i, err)
		}
		wantMsg := fmt.Sprintf("Boss 改了 concurrent-%d.board.jsonl 的『BossOwn%d 内容』", i, i)
		if payload["message"] != wantMsg || payload["projectId"] != projectID || payload["path"] != rel || payload["nodeId"] != bossNodeID {
			t.Fatalf("iteration %d boss notice = %v, want message %q nodeId %s", i, payload, wantMsg, bossNodeID)
		}
	}
}

// TestKBIndexDoesNotTruncate pins kb_index using unbounded enumeration while
// List keeps its pagination limit: non-md files sorted before md/board files
// do not hide them, and projects with >1000 files are fully rebuilt.
func TestKBIndexDoesNotTruncate(t *testing.T) {
	writeFile := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	kbHit := func(t *testing.T, env *appEnv, leaderID, projectID, query string) []string {
		t.Helper()
		data, serr := env.callTool(leaderID, "kb_search", map[string]any{"projectId": projectID, "query": query})
		if serr != nil {
			t.Fatalf("kb_search %q: %v", query, serr)
		}
		out := []string{}
		for _, raw := range data.(map[string]any)["hits"].([]any) {
			out = append(out, raw.(map[string]any)["path"].(string))
		}
		return out
	}

	t.Run("non_md_files_before_indexed", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("KBIndex NonMD Leader")
		projectID := createBoardProject(t, env, leaderID, "非md排序项目")
		root := filepath.Join(env.dir, "projects", projectID, "knowledge")
		for i := 0; i < 1000; i++ {
			writeFile(t, filepath.Join(root, "aaa", fmt.Sprintf("%04d.txt", i)), "txt")
		}
		writeFile(t, filepath.Join(root, "zzz", "end.md"), "# End\n\nENDMDTOKEN 文档内容\n")
		writeFile(t, filepath.Join(root, "zzz", "end.board.jsonl"),
			`{"id":"n0abc","rev":1,"type":"markdown","text":"ENDBOARDTOKEN 白板节点"}`+"\n")

		ctx := context.Background()
		listed, err := env.app.docsStore().List(ctx, fileinfra.DocRoot{Kind: "project", ProjectID: projectID}, "", 10)
		if err != nil || len(listed) != 10 {
			t.Fatalf("List limit=10 = %d err=%v, want 10 (existing pagination unchanged)", len(listed), err)
		}
		allListed, err := env.app.docsStore().ListAll(ctx, fileinfra.DocRoot{Kind: "project", ProjectID: projectID}, "")
		if err != nil || len(allListed) != 1002 {
			t.Fatalf("ListAll = %d err=%v, want 1002", len(allListed), err)
		}

		data, serr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID})
		if serr != nil {
			t.Fatalf("kb_index: %v", serr)
		}
		if docs, _ := data.(map[string]any)["documents"].(float64); docs != 2 {
			t.Fatalf("kb_index documents = %v, want 2 (md + board behind 1000 txt files)", data)
		}
		if got := kbHit(t, env, leaderID, projectID, "ENDMDTOKEN"); len(got) != 1 || got[0] != "zzz/end.md" {
			t.Fatalf("kb_search ENDMDTOKEN = %v, want [zzz/end.md]", got)
		}
		if got := kbHit(t, env, leaderID, projectID, "ENDBOARDTOKEN"); len(got) != 1 || got[0] != "zzz/end.board.jsonl" {
			t.Fatalf("kb_search ENDBOARDTOKEN = %v, want [zzz/end.board.jsonl]", got)
		}
	})

	t.Run("more_than_1000_files", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("KBIndex Many Leader")
		projectID := createBoardProject(t, env, leaderID, "超过1000文件项目")
		root := filepath.Join(env.dir, "projects", projectID, "knowledge")
		for i := 0; i < 1001; i++ {
			content := "x"
			if i == 1000 {
				content = "LASTMDTOKEN 第一千零一个文档"
			}
			writeFile(t, filepath.Join(root, "docs", fmt.Sprintf("m%04d.md", i)), content)
		}
		writeFile(t, filepath.Join(root, "zzz.board.jsonl"),
			`{"id":"n0def","rev":1,"type":"markdown","text":"ZBOARDTOKEN 超过一千后的白板"}`+"\n")

		data, serr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID})
		if serr != nil {
			t.Fatalf("kb_index >1000: %v", serr)
		}
		if docs, _ := data.(map[string]any)["documents"].(float64); docs != 1002 {
			t.Fatalf("kb_index documents = %v, want 1002 (1001 md + 1 board)", data)
		}
		if got := kbHit(t, env, leaderID, projectID, "LASTMDTOKEN"); len(got) != 1 || got[0] != "docs/m1000.md" {
			t.Fatalf("kb_search LASTMDTOKEN = %v, want [docs/m1000.md]", got)
		}
		if got := kbHit(t, env, leaderID, projectID, "ZBOARDTOKEN"); len(got) != 1 || got[0] != "zzz.board.jsonl" {
			t.Fatalf("kb_search ZBOARDTOKEN = %v, want [zzz.board.jsonl]", got)
		}
	})
}
