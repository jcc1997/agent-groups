package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

type bossWriteGit struct {
	mu       sync.Mutex
	triggers []string
}

func (g *bossWriteGit) Trigger(trigger, summary string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.triggers = append(g.triggers, trigger+"|"+summary)
}

func (g *bossWriteGit) Checkpoint(context.Context, string) error { return nil }
func (g *bossWriteGit) Status() shared.GitStatus                 { return shared.GitStatus{} }

func (g *bossWriteGit) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.triggers)
}

func (g *bossWriteGit) last() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.triggers) == 0 {
		return ""
	}
	return g.triggers[len(g.triggers)-1]
}

func bossKnowledgeAuditCount(t *testing.T, env *appEnv) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatalf("count audit_log: %v", err)
	}
	return n
}

func bossKnowledgeFTSRows(t *testing.T, env *appEnv, projectID string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM kb_fts WHERE project_id = ?`, projectID).Scan(&n); err != nil {
		t.Fatalf("count kb_fts: %v", err)
	}
	return n
}

func TestBossWriteKnowledgeFileCreateOverwriteSideEffects(t *testing.T) {
	git := &bossWriteGit{}
	env := newAppEnvOpts(t, func(d *Deps) { d.Git = git })
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Boss Write Leader")
	cosID := createBoardCoS(t, env)
	projectID := createBoardProject(t, env, leaderID, "Boss Write Project")

	const boardRel = "docs/plan.board.jsonl"
	if _, serr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": boardRel,
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "BOARDWRITE NODE"}},
	}); serr != nil {
		t.Fatalf("seed board: %v", serr)
	}

	const rel = "docs/guide.md"
	content := "# Guide\n\nBOSSWRITETOKEN first version\n"
	busBefore := env.app.Bus().LastID()
	noticeBefore := boardWorkChangedNoticeCount(t, env, cosID)
	gitBefore := git.count()

	res, err := env.app.BossWriteKnowledgeFile(ctx, projectID, rel, content)
	if err != nil {
		t.Fatalf("BossWriteKnowledgeFile create: %v", err)
	}
	if res["projectId"] != projectID || res["path"] != rel || res["content"] != content {
		t.Fatalf("create response = %v", res)
	}
	if got, ok := res["bytes"].(int); !ok || got != len(content) {
		t.Fatalf("create response bytes = %v, want %d", res["bytes"], len(content))
	}
	updatedAt, ok := res["updatedAt"].(string)
	if !ok || updatedAt == "" {
		t.Fatalf("create response updatedAt = %v", res["updatedAt"])
	}
	if _, perr := time.Parse(time.RFC3339, updatedAt); perr != nil {
		t.Fatalf("create response updatedAt %q is not RFC3339: %v", updatedAt, perr)
	}

	abs := boardProjectPath(env, projectID, rel)
	raw, err := os.ReadFile(abs)
	if err != nil || string(raw) != content {
		t.Fatalf("created file = %q err=%v, want %q", raw, err, content)
	}
	info, err := os.Stat(abs)
	if err != nil || updatedAt != info.ModTime().UTC().Format(time.RFC3339) {
		t.Fatalf("response updatedAt = %q, stat modtime err=%v", updatedAt, err)
	}
	read, err := env.app.KnowledgeFile(ctx, projectID, rel)
	if err != nil || read["content"] != content || read["bytes"] != len(content) {
		t.Fatalf("KnowledgeFile after create = %v err=%v", read, err)
	}
	tree, err := env.app.KnowledgeTree(ctx, projectID)
	if err != nil {
		t.Fatalf("KnowledgeTree: %v", err)
	}
	treePaths := map[string]bool{}
	for _, file := range tree.Files {
		treePaths[file.Path] = true
	}
	if !treePaths[rel] || !treePaths[boardRel] {
		t.Fatalf("tree paths = %v, want %q and %q", treePaths, rel, boardRel)
	}

	if got := boardGuardFTSText(t, env, projectID, rel); !strings.Contains(got, "BOSSWRITETOKEN") || strings.Contains(got, `"type"`) {
		t.Fatalf("kb_fts text = %q, want markdown content only", got)
	}
	if hits := boardKBSearchPaths(t, env, leaderID, projectID, "BOSSWRITETOKEN"); len(hits) != 1 || hits[0] != rel {
		t.Fatalf("kb_search BOSSWRITETOKEN = %v, want [%s]", hits, rel)
	}

	var actor, delegatedBy, target, detail string
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(target, ''), detail FROM audit_log WHERE action = 'knowledge.write' ORDER BY rowid DESC LIMIT 1`,
	).Scan(&actor, &delegatedBy, &target, &detail); err != nil {
		t.Fatalf("read knowledge.write audit: %v", err)
	}
	if actor != shared.BossMemberID || delegatedBy != "" || target != projectID+":"+rel {
		t.Fatalf("audit = actor:%q delegated:%q target:%q", actor, delegatedBy, target)
	}
	var auditDetail map[string]any
	if err := json.Unmarshal([]byte(detail), &auditDetail); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if auditDetail["projectId"] != projectID || auditDetail["path"] != rel || auditDetail["bytes"] != float64(len(content)) || auditDetail["mode"] != "overwrite" {
		t.Fatalf("audit detail = %v", auditDetail)
	}
	if strings.Contains(detail, "BOSSWRITETOKEN") {
		t.Fatalf("audit detail leaked content: %s", detail)
	}

	evs := boardEventsOfType(env, busBefore, "knowledge.updated")
	if len(evs) != 1 {
		t.Fatalf("knowledge.updated count = %d, want 1: %v", len(evs), evs)
	}
	ev := evs[0]
	if ev["projectId"] != projectID || ev["path"] != rel || ev["action"] != "write" || ev["updatedAt"] != updatedAt {
		t.Fatalf("knowledge.updated payload = %v", ev)
	}
	if got := boardWorkChangedNoticeCount(t, env, cosID); got != noticeBefore {
		t.Fatalf("ordinary knowledge write created CoS notice: %d -> %d", noticeBefore, got)
	}
	if got := git.count(); got != gitBefore+1 || !strings.Contains(git.last(), "knowledge-write|projects/"+projectID+"/knowledge/"+rel) {
		t.Fatalf("git triggers = %d last=%q, want one knowledge-write", got-gitBefore, git.last())
	}

	// Overwrite: file content and FTS replace the old content.
	content2 := "# Guide v2\n\nBOSSSECONDTOKEN overwritten\n"
	busBefore = env.app.Bus().LastID()
	gitBefore = git.count()
	res, err = env.app.BossWriteKnowledgeFile(ctx, projectID, rel, content2)
	if err != nil {
		t.Fatalf("BossWriteKnowledgeFile overwrite: %v", err)
	}
	if res["content"] != content2 || res["bytes"] != len(content2) || res["path"] != rel {
		t.Fatalf("overwrite response = %v", res)
	}
	if raw, err := os.ReadFile(abs); err != nil || string(raw) != content2 {
		t.Fatalf("overwritten file = %q err=%v, want %q", raw, err, content2)
	}
	if hits := boardKBSearchPaths(t, env, leaderID, projectID, "BOSSWRITETOKEN"); len(hits) != 0 {
		t.Fatalf("old content still searchable: %v", hits)
	}
	if hits := boardKBSearchPaths(t, env, leaderID, projectID, "BOSSSECONDTOKEN"); len(hits) != 1 || hits[0] != rel {
		t.Fatalf("new content kb_search = %v, want [%s]", hits, rel)
	}
	if err := env.db.QueryRow(
		`SELECT detail FROM audit_log WHERE action = 'knowledge.write' ORDER BY rowid DESC LIMIT 1`,
	).Scan(&detail); err != nil {
		t.Fatalf("read overwrite audit: %v", err)
	}
	auditDetail = map[string]any{}
	if err := json.Unmarshal([]byte(detail), &auditDetail); err != nil {
		t.Fatalf("decode overwrite audit detail: %v", err)
	}
	if auditDetail["bytes"] != float64(len(content2)) || auditDetail["mode"] != "overwrite" {
		t.Fatalf("overwrite audit detail = %v", auditDetail)
	}
	evs = boardEventsOfType(env, busBefore, "knowledge.updated")
	if len(evs) != 1 || evs[0]["path"] != rel || evs[0]["action"] != "write" || evs[0]["updatedAt"] != res["updatedAt"] {
		t.Fatalf("overwrite knowledge.updated = %v", evs)
	}
	if got := boardWorkChangedNoticeCount(t, env, cosID); got != noticeBefore {
		t.Fatalf("ordinary knowledge overwrite created CoS notice: %d -> %d", noticeBefore, got)
	}
	if got := git.count(); got != gitBefore+1 || !strings.Contains(git.last(), "knowledge-write") {
		t.Fatalf("overwrite git triggers = %d last=%q", got-gitBefore, git.last())
	}

	// .markdown (case-insensitive) is also an ordinary document and listed.
	const markdownRel = "notes/README.MARKDOWN"
	if _, err := env.app.BossWriteKnowledgeFile(ctx, projectID, markdownRel, "MARKDOWNTOKEN notes\n"); err != nil {
		t.Fatalf("write .markdown: %v", err)
	}
	if raw, err := os.ReadFile(boardProjectPath(env, projectID, markdownRel)); err != nil || string(raw) != "MARKDOWNTOKEN notes\n" {
		t.Fatalf("markdown file = %q err=%v", raw, err)
	}
	tree, err = env.app.KnowledgeTree(ctx, projectID)
	if err != nil {
		t.Fatalf("KnowledgeTree after markdown: %v", err)
	}
	foundMarkdown := false
	for _, file := range tree.Files {
		if file.Path == markdownRel {
			foundMarkdown = true
		}
	}
	if !foundMarkdown {
		t.Fatalf("tree missing .markdown file: %+v", tree.Files)
	}
	if hits := boardKBSearchPaths(t, env, leaderID, projectID, "MARKDOWNTOKEN"); len(hits) != 1 || hits[0] != markdownRel {
		t.Fatalf("markdown kb_search before rebuild = %v, want [%s]", hits, markdownRel)
	}
	if _, serr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID}); serr != nil {
		t.Fatalf("kb_index after .markdown: %v", serr)
	}
	if hits := boardKBSearchPaths(t, env, leaderID, projectID, "MARKDOWNTOKEN"); len(hits) != 1 || hits[0] != markdownRel {
		t.Fatalf("markdown kb_search after rebuild = %v, want [%s]", hits, markdownRel)
	}
	tree, err = env.app.KnowledgeTree(ctx, projectID)
	if err != nil {
		t.Fatalf("KnowledgeTree after kb_index: %v", err)
	}
	foundMarkdown = false
	for _, file := range tree.Files {
		if file.Path == markdownRel {
			foundMarkdown = true
		}
	}
	if !foundMarkdown {
		t.Fatalf("tree missing .markdown after kb_index: %+v", tree.Files)
	}
}

func TestBossWriteKnowledgeFileRejectsInvalidInputsWithoutSideEffects(t *testing.T) {
	git := &bossWriteGit{}
	env := newAppEnvOpts(t, func(d *Deps) { d.Git = git })
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Boss Reject Leader")
	cosID := createBoardCoS(t, env)
	projectID := createBoardProject(t, env, leaderID, "Boss Reject Project")
	symlinkProjectID := createBoardProject(t, env, leaderID, "Boss Symlink Root Project")

	docsDir := filepath.Join(env.dir, "projects", projectID, "knowledge", "docs")
	if err := os.MkdirAll(docsDir, 0o700); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	guideAbs := filepath.Join(docsDir, "guide.md")
	if err := os.WriteFile(guideAbs, []byte("ORIGINAL GUIDE"), 0o600); err != nil {
		t.Fatalf("write guide: %v", err)
	}
	boardAbs := filepath.Join(docsDir, "keep.board.jsonl")
	boardRaw := `{"id":"n0abc","rev":1,"type":"markdown","text":"ORIGINAL BOARD"}` + "\n"
	if err := os.WriteFile(boardAbs, []byte(boardRaw), 0o600); err != nil {
		t.Fatalf("write keep board: %v", err)
	}
	dirTarget := filepath.Join(docsDir, "dir.md")
	if err := os.Mkdir(dirTarget, 0o700); err != nil {
		t.Fatalf("mkdir dir.md: %v", err)
	}
	if _, serr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID}); serr != nil {
		t.Fatalf("kb_index seed: %v", serr)
	}

	outsideDir := t.TempDir()
	outsideTarget := filepath.Join(outsideDir, "outside.md")
	if err := os.WriteFile(outsideTarget, []byte("OUTSIDE ORIGINAL"), 0o600); err != nil {
		t.Fatalf("write outside target: %v", err)
	}
	if err := os.Symlink(outsideTarget, filepath.Join(docsDir, "escape-link.md")); err != nil {
		t.Fatalf("symlink escape file: %v", err)
	}
	danglingTarget := filepath.Join(outsideDir, "dangling-target.md")
	if err := os.Symlink(danglingTarget, filepath.Join(docsDir, "dangling-link.md")); err != nil {
		t.Fatalf("symlink dangling escape file: %v", err)
	}
	symlinkKnowledge := filepath.Join(env.dir, "projects", symlinkProjectID, "knowledge")
	if err := os.MkdirAll(filepath.Dir(symlinkKnowledge), 0o700); err != nil {
		t.Fatalf("mkdir symlink project dir: %v", err)
	}
	if err := os.RemoveAll(symlinkKnowledge); err != nil {
		t.Fatalf("clear symlink project knowledge: %v", err)
	}
	if err := os.Symlink(outsideDir, symlinkKnowledge); err != nil {
		t.Fatalf("symlink project knowledge root: %v", err)
	}

	auditBefore := bossKnowledgeAuditCount(t, env)
	ftsBefore := bossKnowledgeFTSRows(t, env, projectID)
	symlinkFTSBefore := bossKnowledgeFTSRows(t, env, symlinkProjectID)
	noticeBefore := boardWorkChangedNoticeCount(t, env, cosID)
	gitBefore := git.count()
	busBefore := env.app.Bus().LastID()

	cases := []struct {
		name          string
		projectID     string
		path          string
		content       string
		code          string
		wantBoardHint bool
		hidePath      bool
	}{
		{"empty path", projectID, "   ", "x", shared.CodeBadArg, false, false},
		{"board file", projectID, "docs/new.board.jsonl", "x", shared.CodeBadArg, true, false},
		{"uppercase board file", projectID, "docs/new.BOARD.JSONL", "x", shared.CodeBadArg, true, false},
		{"normalized board file", projectID, "docs/./new.board.jsonl", "x", shared.CodeBadArg, true, false},
		{"existing board file", projectID, "docs/keep.board.jsonl", "HACK BOARD", shared.CodeBadArg, true, false},
		{"non markdown extension", projectID, "docs/new.txt", "x", shared.CodeBadArg, false, false},
		{"no extension", projectID, "docs/README", "x", shared.CodeBadArg, false, false},
		{"jsonl extension", projectID, "docs/plan.jsonl", "x", shared.CodeBadArg, false, false},
		{"traversal", projectID, "../escape.md", "x", shared.CodeBadArg, false, false},
		{"nested traversal", projectID, "docs/../../escape.md", "x", shared.CodeBadArg, false, false},
		{"absolute path", projectID, filepath.Join(docsDir, "abs.md"), "x", shared.CodeBadArg, false, false},
		{"destination directory", projectID, "docs/dir.md", "x", shared.CodeBadArg, false, false},
		{"path component file", projectID, "docs/guide.md/child.md", "x", shared.CodeBadArg, false, false},
		{"symlink escape", projectID, "docs/escape-link.md", "HACK LINK", shared.CodeBadArg, false, false},
		{"dangling symlink escape", projectID, "docs/dangling-link.md", "HACK DANGLING", shared.CodeBadArg, false, false},
		{"symlink dir component", projectID, "docs/escape-link.md/child.md", "x", shared.CodeBadArg, false, false},
		{"too large", projectID, "docs/too-big.md", strings.Repeat("x", knowledgeMaxBytes+1), shared.CodeBadArg, false, false},
		{"missing project", "proj_missing", "docs/ok.md", "x", shared.CodeNotFound, false, false},
		{"symlink root escape", symlinkProjectID, "docs/root-escape.md", "HACK ROOT", shared.CodeBadArg, false, false},
		{"leading backslash", projectID, `\docs\secret.md`, "x", shared.CodeBadArg, false, true},
		{"backslash traversal", projectID, `docs\..\secret.md`, "x", shared.CodeBadArg, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.app.BossWriteKnowledgeFile(ctx, tc.projectID, tc.path, tc.content)
			if err == nil {
				t.Fatalf("BossWriteKnowledgeFile(%q) succeeded, want %s", tc.path, tc.code)
			}
			se, ok := shared.AsError(err)
			if !ok || se.Code != tc.code {
				t.Fatalf("BossWriteKnowledgeFile(%q) error = %v, want code %s", tc.path, err, tc.code)
			}
			if strings.Contains(se.Message, env.dir) || strings.Contains(se.Error(), env.dir) || strings.Contains(se.Error(), outsideDir) {
				t.Fatalf("error leaked data dir: %q", se.Error())
			}
			if tc.wantBoardHint && (!strings.Contains(se.Message, "board_edit") || !strings.Contains(se.Message, "/board/ops")) {
				t.Fatalf("board rejection message = %q, want board_edit and /board/ops hint", se.Message)
			}
			if tc.hidePath && (strings.Contains(se.Message, tc.path) || strings.Contains(se.Message, "secret.md")) {
				t.Fatalf("invalid path label leaked backslash path: %q", se.Message)
			}
			if got := bossKnowledgeAuditCount(t, env); got != auditBefore {
				t.Fatalf("rejected write wrote audit: %d -> %d", auditBefore, got)
			}
			if got := boardWorkChangedNoticeCount(t, env, cosID); got != noticeBefore {
				t.Fatalf("rejected write created CoS notice: %d -> %d", noticeBefore, got)
			}
			if got := bossKnowledgeFTSRows(t, env, projectID); got != ftsBefore {
				t.Fatalf("rejected write changed project FTS rows: %d -> %d", ftsBefore, got)
			}
			if got := bossKnowledgeFTSRows(t, env, symlinkProjectID); got != symlinkFTSBefore {
				t.Fatalf("rejected write changed symlink project FTS rows: %d -> %d", symlinkFTSBefore, got)
			}
			if got := git.count(); got != gitBefore {
				t.Fatalf("rejected write triggered git: %d -> %d", gitBefore, got)
			}
			if evs := boardEventsOfType(env, busBefore, "knowledge.updated"); len(evs) != 0 {
				t.Fatalf("rejected write emitted knowledge.updated: %v", evs)
			}
			if evs := boardEventsOfType(env, busBefore, "board.updated"); len(evs) != 0 {
				t.Fatalf("rejected write emitted board.updated: %v", evs)
			}
		})
	}

	if raw, err := os.ReadFile(guideAbs); err != nil || string(raw) != "ORIGINAL GUIDE" {
		t.Fatalf("guide changed after rejections: raw=%q err=%v", raw, err)
	}
	if raw, err := os.ReadFile(boardAbs); err != nil || string(raw) != boardRaw {
		t.Fatalf("existing board changed after rejections: raw=%q err=%v", raw, err)
	}
	if raw, err := os.ReadFile(outsideTarget); err != nil || string(raw) != "OUTSIDE ORIGINAL" {
		t.Fatalf("outside symlink target changed after rejections: raw=%q err=%v", raw, err)
	}
	if info, err := os.Stat(dirTarget); err != nil || !info.IsDir() {
		t.Fatalf("dir.md target changed after rejections: info=%v err=%v", info, err)
	}
	for _, absent := range []string{
		filepath.Join(docsDir, "new.board.jsonl"),
		filepath.Join(docsDir, "new.BOARD.JSONL"),
		filepath.Join(docsDir, "new.txt"),
		filepath.Join(docsDir, "README"),
		filepath.Join(docsDir, "plan.jsonl"),
		filepath.Join(docsDir, "abs.md"),
		filepath.Join(docsDir, "child.md"),
		filepath.Join(docsDir, "too-big.md"),
		filepath.Join(env.dir, "projects", projectID, "escape.md"),
		filepath.Join(env.dir, "escape.md"),
		filepath.Join(outsideDir, "docs", "root-escape.md"),
		danglingTarget,
	} {
		if _, err := os.Lstat(absent); !os.IsNotExist(err) {
			t.Fatalf("rejected write created %s (stat err=%v)", absent, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(docsDir, "escape-link.md")); err != nil || target != outsideTarget {
		t.Fatalf("escape symlink changed: target=%q err=%v", target, err)
	}
	if target, err := os.Readlink(filepath.Join(docsDir, "dangling-link.md")); err != nil || target != danglingTarget {
		t.Fatalf("dangling symlink changed: target=%q err=%v", target, err)
	}
	entries, err := os.ReadDir(docsDir)
	if err != nil {
		t.Fatalf("read docs dir: %v", err)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	for _, name := range []string{"guide.md", "keep.board.jsonl", "dir.md", "escape-link.md", "dangling-link.md"} {
		if !names[name] {
			t.Fatalf("docs dir lost %s: %v", name, names)
		}
	}
	if len(names) != 5 {
		t.Fatalf("docs dir has unexpected entries after rejections: %v", names)
	}
}

func TestBossWriteKnowledgeFileAllowsExactMaxContent(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Boss Limit Leader")
	projectID := createBoardProject(t, env, leaderID, "Boss Limit Project")
	content := strings.Repeat("a", knowledgeMaxBytes)
	res, err := env.app.BossWriteKnowledgeFile(ctx, projectID, "docs/exact.md", content)
	if err != nil {
		t.Fatalf("BossWriteKnowledgeFile exact max: %v", err)
	}
	if res["bytes"] != knowledgeMaxBytes {
		t.Fatalf("exact max response bytes = %v, want %d", res["bytes"], knowledgeMaxBytes)
	}
	info, err := os.Stat(boardProjectPath(env, projectID, "docs/exact.md"))
	if err != nil || info.Size() != int64(knowledgeMaxBytes) {
		t.Fatalf("exact max file stat = %v err=%v, want %d bytes", info, err, knowledgeMaxBytes)
	}
}
