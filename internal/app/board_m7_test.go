package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func m7SeedProjectIssue(t *testing.T, e *m7Env, leaderID, projectID, issueID, title string) {
	t.Helper()
	now := nowString()
	if _, found, _ := e.store.GetProject(e.ctx, projectID); !found {
		proj := shared.Project{ID: projectID, Name: "Project " + projectID, Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
		if err := e.store.CreateProject(e.ctx, proj); err != nil {
			t.Fatalf("create project: %v", err)
		}
	}
	req := shared.Issue{ID: issueID, ProjectID: projectID, Title: title, OwnerAgentID: leaderID, Status: shared.IssueOpen, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateIssue(e.ctx, req); err != nil {
		t.Fatalf("create issue: %v", err)
	}
}

func (e *m7Env) boardFile(projectID, issueID, pageID string) string {
	return filepath.Join(e.dir, "projects", projectID, "issues", issueID, "board", pageID+".md")
}

func TestM7BoardNewProjectScopedPathAndTools(t *testing.T) {
	e := newM7GitEnv(t)
	leaderID, _ := e.createLeader("Leader A")
	secID, _ := e.seedCoS()
	niumaID, _ := e.createNiuma(leaderID, "Niuma A")
	m7SeedProjectIssue(t, e, leaderID, "proj-board", "req-board", "对账白板")
	// Flush the onboarding auto-git commit before writing board data so the
	// board-write trigger owns its own debounced commit under -race timing.
	if c, ok := e.app.git.(interface{ Close() }); ok {
		c.Close()
	}

	// board_read on an empty issue: no pages yet.
	if board, serr := e.callTool(leaderID, "board_read", map[string]any{"issueId": "req-board"}); serr != nil {
		t.Fatalf("board_read empty: %v", serr)
	} else if pages, _ := board["pages"].([]any); len(pages) != 0 {
		t.Fatalf("empty board pages = %v", pages)
	}

	// block_insert creates the implicit main page at the NEW project-scoped path.
	ins, serr := e.callTool(leaderID, "block_insert", map[string]any{"issueId": "req-board", "text": "第一块：范围"})
	if serr != nil {
		t.Fatalf("block_insert: %v", serr)
	}
	if ins["pageId"] != "main" {
		t.Fatalf("block_insert pageId = %v", ins["pageId"])
	}
	block1, _ := ins["block"].(map[string]any)
	b1ID := block1["id"].(string)
	newPath := e.boardFile("proj-board", "req-board", "main")
	raw, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatalf("board file not at new path %s: %v", newPath, err)
	}
	if !strings.Contains(string(raw), "第一块：范围") || !strings.Contains(string(raw), "^"+b1ID) {
		t.Fatalf("board file content = %q", raw)
	}
	// Old <data>/boards/<reqId>/ path is NOT created/used anymore.
	if _, err := os.Stat(filepath.Join(e.dir, "boards")); !os.IsNotExist(err) {
		t.Fatalf("legacy boards/ directory must not be created (err=%v)", err)
	}
	// Auto-git tracks the board markdown under projects/**/board/.
	if log := m7WaitGitLog(t, e, "board-write"); !strings.Contains(log, "board-write") {
		t.Fatalf("auto-git did not commit board-write: %q", log)
	}
	if files := m7GitOut(t, e.dir, "ls-files"); !strings.Contains(files, "projects/proj-board/issues/req-board/board/main.md") {
		t.Fatalf("board file not tracked by auto-git:\n%s", files)
	}

	// board_read exposes pages with the new Path and blocks.
	board, serr := e.callTool(leaderID, "board_read", map[string]any{"issueId": "req-board"})
	if serr != nil {
		t.Fatalf("board_read: %v", serr)
	}
	pages, _ := board["pages"].([]any)
	if len(pages) != 1 {
		t.Fatalf("board pages = %v", pages)
	}
	page, _ := pages[0].(map[string]any)
	if page["path"] != "projects/proj-board/issues/req-board/board/main.md" {
		t.Fatalf("board page path = %v", page["path"])
	}
	if blks, _ := page["blocks"].([]any); len(blks) != 1 {
		t.Fatalf("main page blocks = %v", page["blocks"])
	}

	// Second block inserted after the first + page_create for a second page.
	ins2, serr := e.callTool(leaderID, "block_insert", map[string]any{"issueId": "req-board", "afterBlockId": b1ID, "text": "第二块：负责人"})
	if serr != nil {
		t.Fatalf("block_insert after: %v", serr)
	}
	block2, _ := ins2["block"].(map[string]any)
	b2ID := block2["id"].(string)
	if _, serr := e.callTool(leaderID, "page_create", map[string]any{"issueId": "req-board", "pageId": "design", "title": "设计"}); serr != nil {
		t.Fatalf("page_create: %v", serr)
	}
	if _, err := os.Stat(e.boardFile("proj-board", "req-board", "design")); err != nil {
		t.Fatalf("page_create file missing at new path: %v", err)
	}
	// Add a block on page design, then a cross-page reference from main → design.
	dIns, serr := e.callTool(leaderID, "block_insert", map[string]any{"issueId": "req-board", "pageId": "design", "text": "设计要点"})
	if serr != nil {
		t.Fatalf("design block_insert: %v", serr)
	}
	dBlock, _ := dIns["block"].(map[string]any)
	dID := dBlock["id"].(string)
	if _, serr := e.callTool(leaderID, "block_insert", map[string]any{"issueId": "req-board", "text": "参考 ((" + "design#" + dID + "))"}); serr != nil {
		t.Fatalf("ref block_insert: %v", serr)
	}
	board, _ = e.callTool(leaderID, "board_read", map[string]any{"issueId": "req-board"})
	if w, _ := board["warnings"].([]any); len(w) != 0 {
		t.Fatalf("dangling warnings on valid ref: %v", w)
	}
	// Deleting the referenced block is rejected (conflict) and page_delete of a
	// referenced page is rejected too.
	if _, serr := e.callTool(leaderID, "block_delete", map[string]any{"issueId": "req-board", "pageId": "design", "blockId": dID}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("delete referenced block: want CONFLICT, got %v", serr)
	}
	if _, serr := e.callTool(leaderID, "page_delete", map[string]any{"issueId": "req-board", "pageId": "design"}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("delete referenced page: want CONFLICT, got %v", serr)
	}

	// block_patch + block_move (same page) + page_update.
	if _, serr := e.callTool(leaderID, "block_patch", map[string]any{"issueId": "req-board", "blockId": b2ID, "text": "第二块：负责人已确认"}); serr != nil {
		t.Fatalf("block_patch: %v", serr)
	}
	if _, serr := e.callTool(leaderID, "block_move", map[string]any{"issueId": "req-board", "blockId": b2ID, "afterBlockId": b1ID}); serr != nil {
		t.Fatalf("block_move: %v", serr)
	}
	if _, serr := e.callTool(leaderID, "page_update", map[string]any{"issueId": "req-board", "pageId": "design", "title": "设计 v2"}); serr != nil {
		t.Fatalf("page_update: %v", serr)
	}

	// Boss HTTP board read uses the same new path, read-only, same shape.
	bossBoard, err := e.app.BossBoard(e.ctx, "req-board")
	if err != nil {
		t.Fatalf("BossBoard: %v", err)
	}
	if !bossBoard.ReadOnly || len(bossBoard.Pages) != 2 {
		t.Fatalf("BossBoard = readOnly:%v pages:%d", bossBoard.ReadOnly, len(bossBoard.Pages))
	}
	if bossBoard.Pages[0].Path != "projects/proj-board/issues/req-board/board/design.md" {
		t.Fatalf("BossBoard page path = %q", bossBoard.Pages[0].Path)
	}

	// CoS has boss-level board access (read + write) on a leader-owned issue.
	if _, serr := e.callTool(secID, "board_read", map[string]any{"issueId": "req-board"}); serr != nil {
		t.Fatalf("cos board_read: %v", serr)
	}
	if _, serr := e.callTool(secID, "block_insert", map[string]any{"issueId": "req-board", "text": "CoS 补充：纪要在项目知识"}); serr != nil {
		t.Fatalf("cos block_insert: %v", serr)
	}
	// Niuma of the owning leader keeps existing board permission.
	if _, serr := e.callTool(niumaID, "board_read", map[string]any{"issueId": "req-board"}); serr != nil {
		t.Fatalf("niuma board_read: %v", serr)
	}

	// Removing the reference lets the referenced page be deleted (new path file gone).
	// Pages are sorted by id, so locate the main page explicitly and find the
	// block that holds the cross-page reference.
	board, _ = e.callTool(leaderID, "board_read", map[string]any{"issueId": "req-board"})
	refBlockID := ""
	for _, p := range board["pages"].([]any) {
		pm := p.(map[string]any)
		if pm["pageId"] != "main" {
			continue
		}
		for _, b := range pm["blocks"].([]any) {
			bm := b.(map[string]any)
			if txt, _ := bm["text"].(string); strings.Contains(txt, "参考 ((") {
				refBlockID = bm["id"].(string)
			}
		}
	}
	if refBlockID == "" {
		t.Fatalf("reference block not found on main page")
	}
	if _, serr := e.callTool(leaderID, "block_delete", map[string]any{"issueId": "req-board", "blockId": refBlockID}); serr != nil {
		t.Fatalf("delete ref block: %v", serr)
	}
	if _, serr := e.callTool(leaderID, "page_delete", map[string]any{"issueId": "req-board", "pageId": "design"}); serr != nil {
		t.Fatalf("page_delete after ref removed: %v", serr)
	}
	if _, err := os.Stat(e.boardFile("proj-board", "req-board", "design")); !os.IsNotExist(err) {
		t.Fatalf("design board file still exists after page_delete")
	}
	m7WaitAutoGitIdle(t, e)
}

func TestM7IssueCreateCreatesBoardAtNewPath(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	now := nowString()
	proj := shared.Project{ID: "proj-req", Name: "P", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateProject(e.ctx, proj); err != nil {
		t.Fatalf("create project: %v", err)
	}
	secID, _ := e.seedCoS()
	out, serr := e.callTool(secID, "issue_create", map[string]any{"projectId": proj.ID, "title": "新 issue", "ownerAgentId": leaderID})
	if serr != nil {
		t.Fatalf("issue_create: %v", serr)
	}
	reqID, _ := out["id"].(string)
	if reqID == "" {
		if r, _ := out["issue"].(map[string]any); r != nil {
			reqID, _ = r["id"].(string)
		}
	}
	if reqID == "" {
		t.Fatalf("issue_create response missing issue id: %v", out)
	}
	main := filepath.Join(e.dir, "projects", "proj-req", "issues", reqID, "board", "main.md")
	if _, err := os.Stat(main); err != nil {
		t.Fatalf("issue_create did not create board main page at new path %s: %v", main, err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "boards")); !os.IsNotExist(err) {
		t.Fatalf("legacy boards/ dir created by issue_create")
	}
}
