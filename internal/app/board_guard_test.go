package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
)

func boardGuardAuditCount(t *testing.T, env *appEnv) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatalf("count audit_log: %v", err)
	}
	return n
}

func boardGuardFTSRowCount(t *testing.T, env *appEnv, projectID string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM kb_fts WHERE project_id = ?`, projectID).Scan(&n); err != nil {
		t.Fatalf("count kb_fts: %v", err)
	}
	return n
}

func boardGuardFTSText(t *testing.T, env *appEnv, projectID, rel string) string {
	t.Helper()
	var text string
	if err := env.db.QueryRow(`SELECT text FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, rel).Scan(&text); err != nil {
		t.Fatalf("read kb_fts text for %s: %v", rel, err)
	}
	return text
}

// TestGenericKnowledgeToolsRejectBoardFiles pins that kb_write/kb_delete and
// knowledge_write/knowledge_append/knowledge_delete never mutate whiteboard
// files (case-insensitive normalized *.board.jsonl, across roots) and reject
// before any disk write/delete, FTS update, or audit row; ordinary markdown
// behavior is unchanged.
func TestGenericKnowledgeToolsRejectBoardFiles(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Guard Leader")
	projectID := createBoardProject(t, env, leaderID, "白板守卫项目")
	const boardRel = "docs/guard.board.jsonl"

	seedRes, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "BOARD ORIGINAL"}},
	})
	if serr != nil {
		t.Fatalf("seed board: %v", serr)
	}
	if got := seedRes.(map[string]any)["changed"].([]any); len(got) != 1 {
		t.Fatalf("seed board changed = %v, want 1", seedRes)
	}
	boardAbs := boardProjectPath(env, projectID, boardRel)
	beforeRaw, err := os.ReadFile(boardAbs)
	if err != nil {
		t.Fatalf("read seeded board: %v", err)
	}
	beforeAudit := boardGuardAuditCount(t, env)
	beforeFTS := boardGuardFTSRowCount(t, env, projectID)
	beforeBoardText := boardGuardFTSText(t, env, projectID, boardRel)
	if !strings.Contains(beforeBoardText, "BOARD ORIGINAL") {
		t.Fatalf("seeded board FTS text = %q, want node text", beforeBoardText)
	}

	upperAbs := boardProjectPath(env, projectID, "docs/UPPER.BOARD.JSONL")
	upper2Abs := boardProjectPath(env, projectID, "docs/UPPER2.BOARD.JSONL")
	agentAbs := filepath.Join(env.dir, "knowledge", "agents", leaderID, "docs", "agent.board.jsonl")
	bossAbs := filepath.Join(env.dir, "knowledge", "boss", "docs", "boss.board.jsonl")

	cases := []struct {
		name      string
		tool      string
		args      map[string]any
		absentAbs string
	}{
		{"kb_write overwrite board", "kb_write", map[string]any{
			"projectId": projectID, "path": boardRel, "content": "HACKED",
		}, ""},
		{"kb_write append board", "kb_write", map[string]any{
			"projectId": projectID, "path": boardRel, "content": "HACKED", "mode": "append",
		}, ""},
		{"kb_write normalized board", "kb_write", map[string]any{
			"projectId": projectID, "path": "docs/./guard.board.jsonl", "content": "HACKED",
		}, ""},
		{"kb_write uppercase board", "kb_write", map[string]any{
			"projectId": projectID, "path": "docs/UPPER.BOARD.JSONL", "content": "HACKED",
		}, upperAbs},
		{"kb_delete board", "kb_delete", map[string]any{
			"projectId": projectID, "path": boardRel,
		}, ""},
		{"kb_delete uppercase board", "kb_delete", map[string]any{
			"projectId": projectID, "path": "docs/UPPER.BOARD.JSONL",
		}, upperAbs},
		{"knowledge_write project overwrite board", "knowledge_write", map[string]any{
			"root": "project", "projectId": projectID, "path": boardRel, "content": "HACKED",
		}, ""},
		{"knowledge_write project append board", "knowledge_write", map[string]any{
			"root": "project", "projectId": projectID, "path": boardRel, "content": "HACKED", "mode": "append",
		}, ""},
		{"knowledge_append uppercase board", "knowledge_append", map[string]any{
			"root": "project", "projectId": projectID, "path": "docs/UPPER2.BOARD.JSONL", "content": "HACKED",
		}, upper2Abs},
		{"knowledge_write agent board", "knowledge_write", map[string]any{
			"root": "agent", "path": "docs/agent.board.jsonl", "content": "HACKED",
		}, agentAbs},
		{"knowledge_write boss board", "knowledge_write", map[string]any{
			"root": "boss", "path": "docs/boss.board.jsonl", "content": "HACKED",
		}, bossAbs},
		{"knowledge_delete project board", "knowledge_delete", map[string]any{
			"root": "project", "projectId": projectID, "path": boardRel,
		}, ""},
		{"knowledge_delete agent board", "knowledge_delete", map[string]any{
			"root": "agent", "path": "docs/agent.board.jsonl",
		}, agentAbs},
		{"knowledge_delete boss board", "knowledge_delete", map[string]any{
			"root": "boss", "path": "docs/boss.board.jsonl",
		}, bossAbs},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, toolErr := env.callTool(leaderID, tc.tool, tc.args)
			if toolErr == nil || toolErr.Code != shared.CodeBadArg {
				t.Fatalf("%s board path error = %v, want BAD_ARG", tc.tool, toolErr)
			}
			if !strings.Contains(toolErr.Message, "board_edit") {
				t.Fatalf("%s board path message = %q, want board_edit hint", tc.tool, toolErr.Message)
			}
			if strings.Contains(toolErr.Message, env.dir) || strings.Contains(toolErr.Error(), env.dir) {
				t.Fatalf("%s board path error leaked data dir %q: %v", tc.tool, env.dir, toolErr)
			}
			if tc.absentAbs != "" {
				if _, err := os.Stat(tc.absentAbs); !os.IsNotExist(err) {
					t.Fatalf("%s created rejected board file %s (stat err=%v)", tc.tool, tc.absentAbs, err)
				}
			}
		})
	}

	afterRaw, err := os.ReadFile(boardAbs)
	if err != nil || string(afterRaw) != string(beforeRaw) {
		t.Fatalf("rejected generic writes changed board file: err=%v before=%q after=%q", err, beforeRaw, afterRaw)
	}
	if afterAudit := boardGuardAuditCount(t, env); afterAudit != beforeAudit {
		t.Fatalf("rejected generic board mutations wrote audit rows: %d -> %d", beforeAudit, afterAudit)
	}
	if afterFTS := boardGuardFTSRowCount(t, env, projectID); afterFTS != beforeFTS {
		t.Fatalf("rejected generic board mutations changed FTS row count: %d -> %d", beforeFTS, afterFTS)
	}
	if afterBoardText := boardGuardFTSText(t, env, projectID, boardRel); afterBoardText != beforeBoardText {
		t.Fatalf("rejected generic board mutations changed board FTS text: %q -> %q", beforeBoardText, afterBoardText)
	}

	// Normal markdown writes/appends/deletes still work (project + agent roots).
	if _, toolErr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "docs/notes.md", "content": "MDNOTE first",
	}); toolErr != nil {
		t.Fatalf("kb_write .md: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "docs/notes.md", "content": " MDNOTE second", "mode": "append",
	}); toolErr != nil {
		t.Fatalf("kb_write append .md: %v", toolErr)
	}
	notesAbs := boardProjectPath(env, projectID, "docs/notes.md")
	if raw, err := os.ReadFile(notesAbs); err != nil || string(raw) != "MDNOTE first MDNOTE second" {
		t.Fatalf("kb_write append .md content = %q err=%v", raw, err)
	}

	if _, toolErr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md", "content": "GUIDENOTE",
	}); toolErr != nil {
		t.Fatalf("knowledge_write project .md: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "knowledge_append", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md", "content": " MORE",
	}); toolErr != nil {
		t.Fatalf("knowledge_append project .md: %v", toolErr)
	}
	if raw, err := os.ReadFile(boardProjectPath(env, projectID, "docs/guide.md")); err != nil || string(raw) != "GUIDENOTE MORE" {
		t.Fatalf("knowledge append .md content = %q err=%v", raw, err)
	}
	if _, toolErr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "docs/agent.md", "content": "AGENTMD",
	}); toolErr != nil {
		t.Fatalf("knowledge_write agent .md: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "knowledge_delete", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md",
	}); toolErr != nil {
		t.Fatalf("knowledge_delete project .md: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "knowledge_delete", map[string]any{
		"root": "agent", "path": "docs/agent.md",
	}); toolErr != nil {
		t.Fatalf("knowledge_delete agent .md: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "kb_delete", map[string]any{
		"projectId": projectID, "path": "docs/notes.md",
	}); toolErr != nil {
		t.Fatalf("kb_delete .md: %v", toolErr)
	}
	if _, err := os.Stat(notesAbs); !os.IsNotExist(err) {
		t.Fatalf("kb_delete .md left file: stat err=%v", err)
	}
}

type boardGuardIndexOutcome struct {
	res any
	err error
}

// TestKBIndexReadsBoardThroughLockedStore pins that kb_index waits for the
// board per-file lock (does not read a whiteboard directly with ReadKnowledge
// while board_edit holds the lock) and still indexes only valid node text,
// never raw JSON or bad-line text; ordinary markdown is indexed as before.
func TestKBIndexReadsBoardThroughLockedStore(t *testing.T) {
	hook := newBoardBlockingGit()
	env := newAppEnvOpts(t, func(d *Deps) { d.Git = hook })
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("KBIndex Lock Leader")
	projectID := createBoardProject(t, env, leaderID, "索引锁项目")
	const boardRel = "docs/locked.board.jsonl"

	seed, err := env.app.EditBoardDocument(ctx, leaderID, projectID, boardRel, []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "INDEXOLDTEXT 旧节点"},
	})
	if err != nil {
		t.Fatalf("seed board: %v", err)
	}
	oldNodeID := seed.Changed[0].ID
	boardAbs := boardProjectPath(env, projectID, boardRel)
	badLine := `{"id":"n0bad","rev":1,"type":"markdown","text":"INDEXBADRAW 坏行`
	f, err := os.OpenFile(boardAbs, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open board for bad line: %v", err)
	}
	if _, err := f.WriteString(badLine + "\n"); err != nil {
		_ = f.Close()
		t.Fatalf("append bad line: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close board: %v", err)
	}

	if _, serr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "docs/guide.md", "content": "INDEXMDTOKEN 普通文档",
	}); serr != nil {
		t.Fatalf("write normal guide.md: %v", serr)
	}

	hook.enable()
	defer hook.unblock()
	editCh := make(chan boardEditOutcome, 1)
	go func() {
		r, err := env.app.EditBoardDocument(ctx, leaderID, projectID, boardRel, []whiteboard.Op{
			{Op: "update", ID: oldNodeID, Rev: 1, Text: "INDEXNEWTEXT 新节点"},
		})
		editCh <- boardEditOutcome{res: r, err: err}
	}()
	select {
	case <-hook.started:
	case <-time.After(3 * time.Second):
		t.Fatal("board_edit never reached the post-apply hook")
	}

	indexCh := make(chan boardGuardIndexOutcome, 1)
	go func() {
		rawArgs, _ := json.Marshal(map[string]any{"projectId": projectID})
		data, cerr := env.app.CallTool(ctx, leaderID, "kb_index", rawArgs)
		var outErr error
		if cerr != nil {
			outErr = cerr
		}
		indexCh <- boardGuardIndexOutcome{res: data, err: outErr}
	}()
	select {
	case out := <-indexCh:
		t.Fatalf("kb_index completed while board_edit held the board lock: res=%v err=%v", out.res, out.err)
	case <-time.After(100 * time.Millisecond):
	}
	hook.unblock()

	editOut := waitBoardEditOutcome(t, editCh, "index update")
	if len(editOut.res.Changed) != 1 || editOut.res.Changed[0].ID != oldNodeID || editOut.res.Changed[0].Rev != 2 {
		t.Fatalf("board update changed = %+v, want node %s rev 2", editOut.res.Changed, oldNodeID)
	}
	var indexOut boardGuardIndexOutcome
	select {
	case indexOut = <-indexCh:
	case <-time.After(5 * time.Second):
		t.Fatal("kb_index timed out after board lock release")
	}
	if indexOut.err != nil {
		t.Fatalf("kb_index error: %v", indexOut.err)
	}
	rawIndex, err := json.Marshal(indexOut.res)
	if err != nil {
		t.Fatalf("marshal kb_index result: %v", err)
	}
	var indexMap map[string]any
	if err := json.Unmarshal(rawIndex, &indexMap); err != nil {
		t.Fatalf("decode kb_index result: %v", err)
	}
	if indexMap["documents"] != float64(2) {
		t.Fatalf("kb_index documents = %v, want 2 (locked board + guide.md)", indexMap["documents"])
	}

	boardText := boardGuardFTSText(t, env, projectID, boardRel)
	if !strings.Contains(boardText, "INDEXNEWTEXT 新节点") {
		t.Fatalf("board FTS text = %q, want new node text", boardText)
	}
	for _, unwanted := range []string{"INDEXOLDTEXT", "INDEXBADRAW", `"id"`, `"rev"`, `"type"`, `n0bad`, `{"`} {
		if strings.Contains(boardText, unwanted) {
			t.Fatalf("board FTS text includes raw/old data %q: %q", unwanted, boardText)
		}
	}
	mdText := boardGuardFTSText(t, env, projectID, "docs/guide.md")
	if !strings.Contains(mdText, "INDEXMDTOKEN") {
		t.Fatalf("guide.md FTS text = %q, want markdown content", mdText)
	}

	// The board file itself still preserves the raw bad line and JSON envelope.
	rawBoard, err := os.ReadFile(boardAbs)
	if err != nil {
		t.Fatalf("read board raw: %v", err)
	}
	for _, rawWant := range []string{badLine, `"text":"INDEXNEWTEXT 新节点"`} {
		if !strings.Contains(string(rawBoard), rawWant) {
			t.Fatalf("board raw missing %q: %s", rawWant, rawBoard)
		}
	}
	if got := boardKBSearchPaths(t, env, leaderID, projectID, "INDEXNEWTEXT"); len(got) != 1 || got[0] != boardRel {
		t.Fatalf("kb_search INDEXNEWTEXT = %v, want [%s]", got, boardRel)
	}
	if got := boardKBSearchPaths(t, env, leaderID, projectID, "INDEXMDTOKEN"); len(got) != 1 || got[0] != "docs/guide.md" {
		t.Fatalf("kb_search INDEXMDTOKEN = %v, want [docs/guide.md]", got)
	}
	if got := boardKBSearchPaths(t, env, leaderID, projectID, "INDEXBADRAW"); len(got) != 0 {
		t.Fatalf("kb_search INDEXBADRAW = %v, want no hits", got)
	}
}
