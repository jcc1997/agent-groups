package hub

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestAgentKnowledgeBossReadOnlyAPI covers the three Boss read-only routes for
// an agent's private knowledge root (tree/file/search): 200 with the documented
// shapes, non-Boss rejection, unknown-agent 404, traversal rejection, and an
// empty tree for an agent with no private knowledge yet.
func TestAgentKnowledgeBossReadOnlyAPI(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("Agent 知识 leader", shared.RuntimeDSH, "")
	emptyID, _, _ := env.createLeader("Agent 空知识 leader", shared.RuntimeDSH, "")

	// Seed the leader's private knowledge root through the normal MCP tool.
	for path, content := range map[string]string{
		"memory/agent.md": "cos private memory\n",
		"notes/plan.md":   "plan notes about memory\n",
	} {
		if _, errPayload := env.toolData(leaderToken, "knowledge_write", map[string]any{
			"root": "agent", "path": path, "content": content,
		}); errPayload != nil {
			t.Fatalf("seed agent knowledge %s: %v", path, errPayload)
		}
	}

	// Tree: {agentId, files} with KnowledgeFile entries, no Hub-local paths.
	status, body := env.do(http.MethodGet, "/api/v1/agents/"+leaderID+"/knowledge/tree", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss tree status = %d body=%v", status, body)
	}
	data, _ := body["data"].(map[string]any)
	if data["agentId"] != leaderID {
		t.Fatalf("tree agentId = %v, want %s", data["agentId"], leaderID)
	}
	files, _ := data["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("tree files = %v, want 2 entries", data["files"])
	}
	first, _ := files[0].(map[string]any)
	if first["path"] != "memory/agent.md" || first["bytes"] == nil || first["modifiedAt"] == "" {
		t.Fatalf("tree entry = %v, want path/bytes/modifiedAt", first)
	}
	if raw, _ := json.Marshal(data); strings.Contains(string(raw), env.dir) {
		t.Fatalf("tree response leaks Hub-local data dir: %s", raw)
	}

	// File: {path, content, bytes}.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+leaderID+"/knowledge/file?path=memory/agent.md", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss file status = %d body=%v", status, body)
	}
	data, _ = body["data"].(map[string]any)
	if data["path"] != "memory/agent.md" || data["content"] != "cos private memory\n" || data["bytes"] != float64(len("cos private memory\n")) {
		t.Fatalf("file payload = %v", data)
	}

	// Search: {agentId, query, hits}; limit caps the hit count.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+leaderID+"/knowledge/search?q=memory&limit=1", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss search status = %d body=%v", status, body)
	}
	data, _ = body["data"].(map[string]any)
	if data["agentId"] != leaderID || data["query"] != "memory" {
		t.Fatalf("search envelope = %v", data)
	}
	hits, _ := data["hits"].([]any)
	if len(hits) != 1 {
		t.Fatalf("search limit=1 hits = %d, want 1", len(hits))
	}
	hit, _ := hits[0].(map[string]any)
	if p, _ := hit["path"].(string); p != "memory/agent.md" && p != "notes/plan.md" {
		t.Fatalf("search hit path = %v", hit["path"])
	}

	// Missing required args and a non-integer limit are BAD_ARG (400).
	for _, path := range []string{
		"/api/v1/agents/" + leaderID + "/knowledge/file",
		"/api/v1/agents/" + leaderID + "/knowledge/search",
		"/api/v1/agents/" + leaderID + "/knowledge/search?q=memory&limit=abc",
	} {
		if status, body := env.do(http.MethodGet, path, env.boss, nil); status != http.StatusBadRequest {
			t.Fatalf("%s status = %d body=%v, want 400", path, status, body)
		}
	}

	// Unknown agent is 404 on all three routes.
	for _, path := range []string{
		"/api/v1/agents/agent_missing/knowledge/tree",
		"/api/v1/agents/agent_missing/knowledge/file?path=a.md",
		"/api/v1/agents/agent_missing/knowledge/search?q=x",
	} {
		if status, body := env.do(http.MethodGet, path, env.boss, nil); status != http.StatusNotFound {
			t.Fatalf("%s status = %d body=%v, want 404", path, status, body)
		}
	}

	// A known agent with no root yet returns an empty tree, not an error.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+emptyID+"/knowledge/tree", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("empty tree status = %d body=%v", status, body)
	}
	data, _ = body["data"].(map[string]any)
	if files, ok := data["files"].([]any); !ok || len(files) != 0 {
		t.Fatalf("empty tree files = %v, want []", data["files"])
	}

	// Path traversal is rejected (KNOWLEDGE_PATH_INVALID, 400).
	escape := url.QueryEscape("../" + emptyID + "/secret.md")
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+leaderID+"/knowledge/file?path="+escape, env.boss, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("traversal status = %d body=%v, want 400", status, body)
	}
	if e, ok := body["error"].(map[string]any); !ok || e["code"] != "KNOWLEDGE_PATH_INVALID" {
		t.Fatalf("traversal error = %v, want KNOWLEDGE_PATH_INVALID", body)
	}

	// Non-Boss tokens are rejected (agent 403, anonymous 401) on all routes.
	routes := []string{
		"/api/v1/agents/" + leaderID + "/knowledge/tree",
		"/api/v1/agents/" + leaderID + "/knowledge/file?path=memory/agent.md",
		"/api/v1/agents/" + leaderID + "/knowledge/search?q=memory",
	}
	for _, path := range routes {
		if status, _ := env.do(http.MethodGet, path, leaderToken, nil); status != http.StatusForbidden {
			t.Fatalf("agent token %s status = %d, want 403", path, status)
		}
		if status, _ := env.do(http.MethodGet, path, "", nil); status != http.StatusUnauthorized {
			t.Fatalf("anonymous %s status = %d, want 401", path, status)
		}
	}
}
