package app

import "testing"

func TestM7BlockInsertPreservesMultilineText(t *testing.T) {
	e := newM7GitEnv(t)
	leaderID, _ := e.createLeader("Whiteboard Leader")
	m7SeedProjectRequirement(t, e, leaderID, "proj-whiteboard", "req-whiteboard", "多段白板")

	text := "# Frame（多段）\n\n## 结果\n第一段。\n\n## 范围\n第二段。\n\n- 不做：第三段。"
	ins, serr := e.callTool(leaderID, "block_insert", map[string]any{
		"requirementId": "req-whiteboard",
		"text":          text,
	})
	if serr != nil {
		t.Fatalf("block_insert: %v", serr)
	}
	block, _ := ins["block"].(map[string]any)
	blockID, _ := block["id"].(string)
	if blockID == "" {
		t.Fatalf("block_insert returned no id: %v", ins)
	}

	read, serr := e.callTool(leaderID, "block_read", map[string]any{
		"requirementId": "req-whiteboard",
		"blockId":       blockID,
	})
	if serr != nil {
		t.Fatalf("block_read: %v", serr)
	}
	readBlock, _ := read["block"].(map[string]any)
	if got, _ := readBlock["text"].(string); got != text {
		t.Fatalf("block_read text = %q, want %q", got, text)
	}

	board, serr := e.callTool(leaderID, "board_read", map[string]any{"requirementId": "req-whiteboard"})
	if serr != nil {
		t.Fatalf("board_read: %v", serr)
	}
	pages, _ := board["pages"].([]any)
	if len(pages) != 1 {
		t.Fatalf("board pages = %v", pages)
	}
	page, _ := pages[0].(map[string]any)
	blocks, _ := page["blocks"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("board blocks = %v", blocks)
	}
	if got, _ := blocks[0].(map[string]any)["text"].(string); got != text {
		t.Fatalf("board_read text = %q, want %q", got, text)
	}

	patched := "第一段\n\n第二段\n\n- 第三段"
	if _, serr := e.callTool(leaderID, "block_patch", map[string]any{
		"requirementId": "req-whiteboard",
		"blockId":       blockID,
		"text":          patched,
	}); serr != nil {
		t.Fatalf("block_patch: %v", serr)
	}
	read, serr = e.callTool(leaderID, "block_read", map[string]any{
		"requirementId": "req-whiteboard",
		"blockId":       blockID,
	})
	if serr != nil {
		t.Fatalf("block_read after patch: %v", serr)
	}
	readBlock, _ = read["block"].(map[string]any)
	if got, _ := readBlock["text"].(string); got != patched {
		t.Fatalf("patched text = %q, want %q", got, patched)
	}
	m7WaitAutoGitIdle(t, e)
}
