package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
)

func agentKnowledgeErr(t *testing.T, err error) *shared.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error, got nil")
	}
	se, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("error is not a domain error: %v", err)
	}
	return se
}

// TestAgentKnowledgeTreeFileSearchAndNotFound covers the App layer methods
// behind the Boss read-only agent knowledge API: tree/file/search, unknown
// agent NOT_FOUND, and a missing agent root returning an empty tree.
func TestAgentKnowledgeTreeFileSearchAndNotFound(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _, _ := env.createLeader("Agent 知识 leader")
	emptyID, _, _ := env.createLeader("Agent 空知识 leader")

	memory := "cos private memory\nthis is the shared token\n"
	plan := "plan and memory notes\n"
	for path, content := range map[string]string{
		"memory/agent.md": memory,
		"notes/plan.md":   plan,
	} {
		if _, serr := env.callTool(agentID, "knowledge_write", map[string]any{
			"root": "agent", "path": path, "content": content,
		}); serr != nil {
			t.Fatalf("write agent knowledge %s: %v", path, serr)
		}
	}

	tree, err := env.app.AgentKnowledgeTree(ctx, agentID)
	if err != nil {
		t.Fatalf("AgentKnowledgeTree: %v", err)
	}
	if tree["agentId"] != agentID {
		t.Fatalf("tree agentId = %v, want %s", tree["agentId"], agentID)
	}
	list, ok := tree["files"].([]shared.KnowledgeFile)
	if !ok || len(list) != 2 {
		t.Fatalf("tree files = %#v, want 2 KnowledgeFile entries", tree["files"])
	}
	if list[0].Path != "memory/agent.md" || list[1].Path != "notes/plan.md" {
		t.Fatalf("tree paths = %q/%q, want sorted memory/agent.md, notes/plan.md", list[0].Path, list[1].Path)
	}
	for _, f := range list {
		if f.Bytes <= 0 || f.ModifiedAt == "" {
			t.Fatalf("tree file missing size/mtime: %+v", f)
		}
		if filepath.IsAbs(f.Path) || strings.Contains(f.Path, "..") {
			t.Fatalf("tree file path leaks an absolute/escaping path: %q", f.Path)
		}
	}

	file, err := env.app.AgentKnowledgeFile(ctx, agentID, "memory/agent.md")
	if err != nil {
		t.Fatalf("AgentKnowledgeFile: %v", err)
	}
	if file["path"] != "memory/agent.md" || file["content"] != memory || file["bytes"] != len(memory) {
		t.Fatalf("file payload = %v", file)
	}

	search, err := env.app.AgentKnowledgeSearch(ctx, agentID, "memory", 0)
	if err != nil {
		t.Fatalf("AgentKnowledgeSearch: %v", err)
	}
	if search["agentId"] != agentID || search["query"] != "memory" {
		t.Fatalf("search envelope = %v", search)
	}
	hits, ok := search["hits"].([]files.DocHit)
	if !ok || len(hits) != 2 {
		t.Fatalf("search hits = %#v, want 2", search["hits"])
	}
	limited, err := env.app.AgentKnowledgeSearch(ctx, agentID, "memory", 1)
	if err != nil {
		t.Fatalf("AgentKnowledgeSearch limit: %v", err)
	}
	if got := limited["hits"].([]files.DocHit); len(got) != 1 {
		t.Fatalf("limited hits = %d, want 1", len(got))
	}

	// A known agent with no private knowledge root yet gets an empty tree.
	emptyTree, err := env.app.AgentKnowledgeTree(ctx, emptyID)
	if err != nil {
		t.Fatalf("empty AgentKnowledgeTree: %v", err)
	}
	if files, _ := emptyTree["files"].([]shared.KnowledgeFile); files == nil || len(files) != 0 {
		t.Fatalf("empty tree files = %#v, want empty non-nil slice", emptyTree["files"])
	}
	emptySearch, err := env.app.AgentKnowledgeSearch(ctx, emptyID, "anything", 0)
	if err != nil {
		t.Fatalf("empty AgentKnowledgeSearch: %v", err)
	}
	if hits, _ := emptySearch["hits"].([]files.DocHit); hits == nil || len(hits) != 0 {
		t.Fatalf("empty search hits = %#v, want empty non-nil slice", emptySearch["hits"])
	}

	// Unknown agent is NOT_FOUND on all three operations.
	if _, err := env.app.AgentKnowledgeTree(ctx, "agent_missing"); agentKnowledgeErr(t, err).Code != shared.CodeNotFound {
		t.Fatalf("unknown agent tree error = %v, want NOT_FOUND", err)
	}
	if _, err := env.app.AgentKnowledgeFile(ctx, "agent_missing", "a.md"); agentKnowledgeErr(t, err).Code != shared.CodeNotFound {
		t.Fatalf("unknown agent file error = %v, want NOT_FOUND", err)
	}
	if _, err := env.app.AgentKnowledgeSearch(ctx, "agent_missing", "q", 0); agentKnowledgeErr(t, err).Code != shared.CodeNotFound {
		t.Fatalf("unknown agent search error = %v, want NOT_FOUND", err)
	}
}

// TestAgentKnowledgePathValidation rejects traversal, absolute paths and
// symlink escapes, and requires a non-empty search query.
func TestAgentKnowledgePathValidation(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _, _ := env.createLeader("Agent 路径校验")
	otherID, _, _ := env.createLeader("Agent 另一个")
	if _, serr := env.callTool(otherID, "knowledge_write", map[string]any{
		"root": "agent", "path": "secret.md", "content": "other agent secret",
	}); serr != nil {
		t.Fatalf("write other agent secret: %v", serr)
	}
	if _, serr := env.callTool(agentID, "knowledge_write", map[string]any{
		"root": "agent", "path": "ok.md", "content": "fine",
	}); serr != nil {
		t.Fatalf("write ok: %v", serr)
	}

	for _, bad := range []string{
		"../" + otherID + "/secret.md",
		"/etc/passwd",
		"notes/../../" + otherID + "/secret.md",
		"..\\" + otherID + "\\secret.md",
	} {
		_, err := env.app.AgentKnowledgeFile(ctx, agentID, bad)
		if se := agentKnowledgeErr(t, err); se.Code != shared.CodeKnowledgePathInvalid {
			t.Fatalf("path %q error code = %s, want KNOWLEDGE_PATH_INVALID", bad, se.Code)
		}
	}
	if _, err := env.app.AgentKnowledgeFile(ctx, agentID, ""); agentKnowledgeErr(t, err).Code != shared.CodeBadArg {
		t.Fatalf("empty path error = %v, want BAD_ARG", err)
	}

	// A symlink inside the agent root pointing outside must not be readable.
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	link := filepath.Join(env.dir, "knowledge", "agents", agentID, "escape.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := env.app.AgentKnowledgeFile(ctx, agentID, "escape.md"); agentKnowledgeErr(t, err).Code != shared.CodeKnowledgePathInvalid {
		t.Fatalf("symlink escape error = %v, want KNOWLEDGE_PATH_INVALID", err)
	}
	// The symlink is skipped from the tree.
	tree, err := env.app.AgentKnowledgeTree(ctx, agentID)
	if err != nil {
		t.Fatalf("AgentKnowledgeTree: %v", err)
	}
	for _, f := range tree["files"].([]shared.KnowledgeFile) {
		if f.Path == "escape.md" {
			t.Fatalf("tree exposed symlink escape.md")
		}
	}

	if _, err := env.app.AgentKnowledgeSearch(ctx, agentID, "   ", 0); agentKnowledgeErr(t, err).Code != shared.CodeBadArg {
		t.Fatalf("empty query error = %v, want BAD_ARG", err)
	}
}
