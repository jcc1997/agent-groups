package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// Tool inline-output limits (D3 §2.2): larger results go to the agent cwd tmp
// directory and the response carries the path instead.
const (
	maxInlineBytes = 1024
	maxInlineLines = 100
)

func registerKnowledgeTools() {
	registerTool("kb_search", "检索项目知识库（FTS5 派生索引；2 字查询走 LIKE 兜底）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"query":{"type":"string"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"默认 20"}
		},"required":["projectId","query"],"additionalProperties":false}`, toolKBSearch)
	registerTool("kb_read", "读取知识库文件（大文件落 agent cwd 下的 tmp 目录并返回路径）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string","description":"相对 projects/<id>/knowledge 的路径"},
			"offsetLines":{"type":"integer","minimum":0},
			"maxLines":{"type":"integer","minimum":1,"maximum":1000}
		},"required":["projectId","path"],"additionalProperties":false}`, toolKBRead)
	registerTool("kb_context", "按问题装配知识库上下文（search + 文件片段，带字符预算）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"query":{"type":"string"},
			"maxChars":{"type":"integer","minimum":500,"maximum":50000,"description":"默认 8000"}
		},"required":["projectId","query"],"additionalProperties":false}`, toolKBContext)
	registerTool("kb_write", "写入知识库文件（leader 专用；触发自动 git 语义）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string"},
			"content":{"type":"string"},
			"mode":{"type":"string","enum":["overwrite","append"],"description":"默认 overwrite"}
		},"required":["projectId","path","content"],"additionalProperties":false}`, toolKBWrite)
	registerTool("kb_delete", "删除知识库文件（leader 专用）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string"}
		},"required":["projectId","path"],"additionalProperties":false}`, toolKBDelete)
	registerTool("kb_index", "重建项目知识库 FTS5 派生索引（扫描 projects/<id>/knowledge/**/*.md）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolKBIndex)
	registerTool("memory_capture", "捕获一条 agent 记忆（写入知识库 memory/<category>/）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"text":{"type":"string"},
			"category":{"type":"string","description":"默认 general"}
		},"required":["projectId","text"],"additionalProperties":false}`, toolMemoryCapture)
	registerTool("boss_memory_read", "读取 boss 意图记忆。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"status":{"type":"string","enum":["active","superseded"]},
			"limit":{"type":"integer","minimum":1,"maximum":200}
		},"required":["projectId"],"additionalProperties":false}`, toolBossMemoryRead)
	registerTool("boss_memory_add", "新增 boss 意图记忆（leader 专用）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"text":{"type":"string"},
			"category":{"type":"string"},
			"evidence":{"type":"string"},
			"importance":{"type":"integer","minimum":0,"maximum":10}
		},"required":["projectId","text"],"additionalProperties":false}`, toolBossMemoryAdd)
	registerTool("boss_memory_update", "更新 boss 意图记忆（leader 专用）。", `{
		"type":"object","properties":{
			"memoryId":{"type":"string"},
			"text":{"type":"string"},
			"category":{"type":"string"},
			"evidence":{"type":"string"},
			"importance":{"type":"integer","minimum":0,"maximum":10},
			"status":{"type":"string","enum":["active","superseded"]}
		},"required":["memoryId"],"additionalProperties":false}`, toolBossMemoryUpdate)
}

// requireProject validates a projectId argument.
func (a *App) requireProject(ctx context.Context, projectID string) (shared.Project, error) {
	if strings.TrimSpace(projectID) == "" {
		return shared.Project{}, shared.BadArg("projectId is required")
	}
	project, found, err := a.store.GetProject(ctx, projectID)
	if err != nil {
		return shared.Project{}, internal(err)
	}
	if !found {
		return shared.Project{}, shared.NotFound("project not found")
	}
	return project, nil
}

func requireKnowledge(ctx context.Context, a *App, agentID string, leaderOnly bool) (shared.Agent, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	if leaderOnly && agent.Role != shared.RoleLeader {
		return shared.Agent{}, shared.ForbiddenTool("this knowledge tool is only allowed for leaders")
	}
	if a.knowledge == nil {
		return shared.Agent{}, shared.InternalErr("knowledge store is not configured")
	}
	return agent, nil
}

func toolKBSearch(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Query     string `json:"query"`
		Limit     int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Query) == "" {
		return nil, shared.BadArg("query is required")
	}
	if _, err := requireKnowledge(ctx, a, agentID, false); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	hits, err := a.store.KBSearch(ctx, args.ProjectID, args.Query, args.Limit)
	if err != nil {
		return nil, internal(err)
	}
	if hits == nil {
		hits = []shared.KBSearchHit{}
	}
	return map[string]any{"query": args.Query, "hits": hits}, nil
}

func toolKBRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID   string `json:"projectId"`
		Path        string `json:"path"`
		OffsetLines int    `json:"offsetLines"`
		MaxLines    int    `json:"maxLines"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Path) == "" {
		return nil, shared.BadArg("path is required")
	}
	if _, err := requireKnowledge(ctx, a, agentID, false); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	data, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, args.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, shared.NotFound("knowledge file not found: " + args.Path)
		}
		return nil, internal(err)
	}
	return a.renderToolText(agentID, "kb_read", args.Path, string(data), args.OffsetLines, args.MaxLines), nil
}

func toolKBContext(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Query     string `json:"query"`
		MaxChars  int    `json:"maxChars"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Query) == "" {
		return nil, shared.BadArg("query is required")
	}
	if _, err := requireKnowledge(ctx, a, agentID, false); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	budget := args.MaxChars
	if budget <= 0 {
		budget = 8000
	}
	hits, err := a.store.KBSearch(ctx, args.ProjectID, args.Query, 10)
	if err != nil {
		return nil, internal(err)
	}
	var (
		builder strings.Builder
		files   []string
	)
	for _, hit := range hits {
		raw, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, hit.Path)
		if err != nil {
			continue
		}
		section := "## " + hit.Path + "\n\n" + strings.TrimSpace(string(raw)) + "\n\n"
		if builder.Len()+len(section) > budget {
			remaining := budget - builder.Len()
			if remaining > 100 {
				builder.WriteString(section[:remaining])
			}
			files = append(files, hit.Path)
			break
		}
		builder.WriteString(section)
		files = append(files, hit.Path)
	}
	return map[string]any{
		"query":    args.Query,
		"context":  builder.String(),
		"files":    files,
		"maxChars": budget,
	}, nil
}

func toolKBWrite(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
		Content   string `json:"content"`
		Mode      string `json:"mode"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Path) == "" {
		return nil, shared.BadArg("path is required")
	}
	if len(args.Content) > 256*1024 {
		return nil, shared.BadArg("content is too large (max 256KB)")
	}
	if _, err := requireKnowledge(ctx, a, agentID, true); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	content := args.Content
	mode := args.Mode
	if mode == "" {
		mode = "overwrite"
	}
	switch mode {
	case "overwrite":
	case "append":
		if existing, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, args.Path); err == nil {
			content = string(existing) + content
		}
	default:
		return nil, shared.BadArg("mode must be overwrite|append")
	}
	abs, err := a.knowledge.WriteKnowledge(ctx, args.ProjectID, args.Path, content)
	if err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "kb.write", args.Path, map[string]any{"projectId": args.ProjectID, "bytes": len(content)})
	a.refreshKnowledgeIndex(ctx, args.ProjectID, args.Path)
	a.gitTrigger("kb-write", args.Path)
	return map[string]any{"path": args.Path, "bytes": len(content), "absPath": abs}, nil
}

func toolKBDelete(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Path) == "" {
		return nil, shared.BadArg("path is required")
	}
	if _, err := requireKnowledge(ctx, a, agentID, true); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	if err := a.knowledge.DeleteKnowledge(ctx, args.ProjectID, args.Path); err != nil {
		if os.IsNotExist(err) {
			return nil, shared.NotFound("knowledge file not found: " + args.Path)
		}
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "kb.delete", args.Path, map[string]any{"projectId": args.ProjectID})
	if err := a.store.KBIndexDelete(ctx, args.ProjectID, args.Path); err != nil {
		a.log.Warn("kb fts incremental delete failed", "path", args.Path, "error", err)
	}
	a.gitTrigger("kb-delete", args.Path)
	return map[string]any{"deleted": args.Path}, nil
}

func toolKBIndex(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := requireKnowledge(ctx, a, agentID, false); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	files, err := a.knowledge.KnowledgeTree(ctx, args.ProjectID)
	if err != nil {
		return nil, internal(err)
	}
	docs := make([]shared.KBDoc, 0, len(files))
	totalBytes := 0
	for _, file := range files {
		raw, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, file.Path)
		if err != nil {
			continue
		}
		docs = append(docs, shared.KBDoc{Path: file.Path, Text: string(raw)})
		totalBytes += len(raw)
	}
	if err := a.store.WithTx(ctx, func(tx ports.Queries) error {
		return tx.KBIndexReplace(ctx, args.ProjectID, docs)
	}); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "kb.index", args.ProjectID, map[string]any{"documents": len(docs), "bytes": totalBytes})
	return map[string]any{"projectId": args.ProjectID, "documents": len(docs), "bytes": totalBytes}, nil
}

func toolMemoryCapture(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Text      string `json:"text"`
		Category  string `json:"category"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Text) == "" {
		return nil, shared.BadArg("text is required")
	}
	if _, err := requireKnowledge(ctx, a, agentID, false); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	category := args.Category
	if category == "" {
		category = "general"
	}
	relPath := "memory/" + category + "/" + id.New("mem") + ".md"
	content := "# memory (" + category + ")\n\n" + strings.TrimSpace(args.Text) + "\n"
	if _, err := a.knowledge.WriteKnowledge(ctx, args.ProjectID, relPath, content); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "memory.capture", relPath, map[string]any{"projectId": args.ProjectID})
	a.gitTrigger("memory-capture", relPath)
	return map[string]any{"path": relPath}, nil
}

func toolBossMemoryRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Status    string `json:"status"`
		Limit     int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	list, err := a.store.ListBossMemories(ctx, args.ProjectID, args.Status, args.Limit)
	if err != nil {
		return nil, internal(err)
	}
	if list == nil {
		list = []shared.BossMemory{}
	}
	return map[string]any{"memories": list}, nil
}

func toolBossMemoryAdd(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID  string `json:"projectId"`
		Text       string `json:"text"`
		Category   string `json:"category"`
		Evidence   string `json:"evidence"`
		Importance int    `json:"importance"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Text) == "" {
		return nil, shared.BadArg("text is required")
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("boss_memory_add is only allowed for leaders")
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	now := nowString()
	memory := shared.BossMemory{
		ID:         id.New("bmem"),
		ProjectID:  args.ProjectID,
		Category:   args.Category,
		Text:       strings.TrimSpace(args.Text),
		Status:     "active",
		Evidence:   args.Evidence,
		Importance: args.Importance,
		UpdatedBy:  agentID,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := a.store.InsertBossMemory(ctx, memory); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "boss_memory.add", memory.ID, map[string]any{"projectId": args.ProjectID})
	return memory, nil
}

func toolBossMemoryUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		MemoryID   string  `json:"memoryId"`
		Text       *string `json:"text"`
		Category   *string `json:"category"`
		Evidence   *string `json:"evidence"`
		Importance *int    `json:"importance"`
		Status     *string `json:"status"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("boss_memory_update is only allowed for leaders")
	}
	memory, found, err := a.store.GetBossMemory(ctx, args.MemoryID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("boss memory not found")
	}
	if args.Text != nil {
		if strings.TrimSpace(*args.Text) == "" {
			return nil, shared.BadArg("text must not be empty")
		}
		memory.Text = strings.TrimSpace(*args.Text)
	}
	if args.Category != nil {
		memory.Category = *args.Category
	}
	if args.Evidence != nil {
		memory.Evidence = *args.Evidence
	}
	if args.Importance != nil {
		memory.Importance = *args.Importance
	}
	if args.Status != nil {
		if *args.Status != "active" && *args.Status != "superseded" {
			return nil, shared.BadArg("status must be active|superseded")
		}
		memory.Status = *args.Status
	}
	memory.UpdatedBy = agentID
	memory.UpdatedAt = nowString()
	if err := a.store.UpdateBossMemory(ctx, memory); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "boss_memory.update", memory.ID, map[string]any{"projectId": memory.ProjectID})
	return memory, nil
}

// renderToolText renders text output with the D3 §2.2 inline limit; larger
// content is materialized under the agent cwd tmp dir.
func (a *App) renderToolText(agentID, tool, name, content string, offsetLines, maxLines int) map[string]any {
	if offsetLines < 0 {
		offsetLines = 0
	}
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if offsetLines > len(lines) {
		offsetLines = len(lines)
	}
	remaining := lines[offsetLines:]
	windowSize := maxLines
	if windowSize <= 0 || windowSize > maxInlineLines {
		windowSize = maxInlineLines
	}
	window := remaining
	truncatedDueToLines := false
	if len(window) > windowSize {
		window = window[:windowSize]
		truncatedDueToLines = true
	}
	inline := strings.Join(window, "\n")
	truncated := truncatedDueToLines || offsetLines > 0
	if len(inline) > maxInlineBytes || truncatedDueToLines || (offsetLines == 0 && len(content) > maxInlineBytes) {
		out, err := a.materializeOutput(agentID, tool, content)
		if err != nil {
			return map[string]any{"path": name, "bytes": len(content), "lines": len(lines),
				"truncated": true, "hint": "output too large; materialization failed: " + err.Error()}
		}
		out["path"] = name
		out["lines"] = len(lines)
		out["offsetLines"] = offsetLines
		out["hint"] = "用你自己的文件/bash 工具按窗口读 tmp 目录里的 output.txt（head/sed/grep），不要整文件 cat"
		return out
	}
	return map[string]any{
		"path":      name,
		"content":   inline,
		"bytes":     len(content),
		"lines":     len(lines),
		"truncated": truncated,
	}
}

// materializeOutput writes a large tool output to a hub-local tmp dir
// (<data>/tmp/<agentID>/.agent-groups/tmp). It is deliberately not under
// <data>/agents/ so the hub never materializes a per-agent runtime directory.
func (a *App) materializeOutput(agentID, tool, content string) (map[string]any, error) {
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	dir := filepath.Join(a.dataDir, "tmp", agentID, ".agent-groups", "tmp",
		fmt.Sprintf("%s-%s-%s", tool, time.Now().UTC().Format("20060102-150405"), hex.EncodeToString(buf)))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "output.txt")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		return nil, err
	}
	return map[string]any{
		"truncated": true,
		"tmpDir":    dir,
		"file":      "output.txt",
		"bytes":     len(content),
	}, nil
}

// limitToolResult enforces the D3 §2.2 inline cap (1KB or 100 lines) for every
// MCP tool result: larger payloads are materialized under the agent cwd tmp dir
// and the handler returns {truncated,tmpDir,file,bytes,lines,hint,...}.
func (a *App) limitToolResult(agentID, tool string, data any) any {
	if data == nil {
		return data
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return data
	}
	lines := strings.Count(string(raw), "\n") + 1
	if len(raw) <= maxInlineBytes && lines <= maxInlineLines {
		return data
	}
	out, err := a.materializeOutput(agentID, tool, string(raw))
	if err != nil {
		return data
	}
	out["lines"] = lines
	out["tool"] = tool
	out["hint"] = "结果超过内联上限（1KB/100 行）；完整 JSON 在 tmpDir/output.txt，用你自己的文件/bash 工具按窗口读"
	return out
}

// refreshKnowledgeIndex updates the derived FTS row for one written knowledge
// file so kb_search stays fresh without a full kb_index (X7/D4 §2.4).
func (a *App) refreshKnowledgeIndex(ctx context.Context, projectID, relPath string) {
	if a.knowledge == nil {
		return
	}
	raw, err := a.knowledge.ReadKnowledge(ctx, projectID, relPath)
	if err != nil {
		a.log.Warn("kb fts incremental read failed", "path", relPath, "error", err)
		return
	}
	if err := a.store.KBIndexUpsert(ctx, projectID, relPath, string(raw)); err != nil {
		a.log.Warn("kb fts incremental upsert failed", "path", relPath, "error", err)
	}
}
