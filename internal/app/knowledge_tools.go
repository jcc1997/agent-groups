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
	"unicode/utf8"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Tool inline-output limits (D3 §2.2): larger results go to the agent cwd tmp
// directory and the response carries the path instead.
const (
	maxInlineBytes = 1024
	maxInlineLines = 100
	// maxPreviewBytes bounds the inline preview attached to truncated tool
	// results, so the envelope itself stays well under the inline cap.
	maxPreviewBytes = 512
	// knowledgeReadRootReserve leaves room for the root field that
	// knowledge_read adds after rendering: `,"root":"project"` is 17 bytes,
	// the largest of the three roots.
	knowledgeReadRootReserve = 20
)

func registerKnowledgeTools() {
	registerTool("kb_search", "检索项目知识库（FTS5 派生索引；2 字查询走 LIKE 兜底）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"query":{"type":"string"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"默认 20"}
		},"required":["projectId","query"],"additionalProperties":false}`, toolKBSearch)
	registerTool("kb_read", "读取知识库文件；内容过大时按内联上限截断并返回 nextOffset，可用 offsetLines/maxLines 分页续读。", `{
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
	registerTool("kb_write", "写入项目知识库文件（leader / secretary；触发自动 git 语义）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string"},
			"content":{"type":"string"},
			"mode":{"type":"string","enum":["overwrite","append"],"description":"默认 overwrite"}
		},"required":["projectId","path","content"],"additionalProperties":false}`, toolKBWrite)
	registerTool("kb_delete", "删除项目知识库文件（leader / secretary）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string"}
		},"required":["projectId","path"],"additionalProperties":false}`, toolKBDelete)
	registerTool("kb_index", "重建项目知识库 FTS5 派生索引（扫描 projects/<id>/knowledge/**/*.md）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolKBIndex)
	// M7 free knowledge documents (6 tools): knowledge_list/read/write/append/delete/search.
	registerKnowledgeDocsTools()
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

func requireKnowledge(ctx context.Context, a *App, agentID string, write bool) (shared.Agent, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	// Project knowledge writes: leader + secretary (M7: secretary is boss-level);
	// reads/search remain open to every agent (existing kb_* permission).
	if write && agent.Role != shared.RoleLeader && agent.Role != shared.RoleSecretary {
		return shared.Agent{}, shared.ForbiddenTool("this knowledge tool is only allowed for leaders and the secretary")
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
	return a.renderToolText(agentID, "kb_read", args.Path, string(data), args.OffsetLines, args.MaxLines, maxInlineBytes), nil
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

func (a *App) renderToolText(agentID, tool, name, content string, offsetLines, maxLines, inlineBudget int) map[string]any {
	if offsetLines < 0 {
		offsetLines = 0
	}
	if inlineBudget <= 0 || inlineBudget > maxInlineBytes {
		inlineBudget = maxInlineBytes
	}
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	total := len(lines)
	if offsetLines > total {
		offsetLines = total
	}
	windowSize := maxLines
	if windowSize <= 0 || windowSize > maxInlineLines {
		windowSize = maxInlineLines
	}
	window := lines[offsetLines:]
	if len(window) > windowSize {
		window = window[:windowSize]
	}
	// The inline cap applies to the requested window, not the whole document,
	// and to the marshaled envelope: add whole lines while the JSON payload
	// (metadata included) stays within the caller's inline budget.
	const threadHint = "内容已截断：用 offsetLines/maxLines 继续读取下一段"
	out := map[string]any{
		"path":        name,
		"content":     "",
		"bytes":       len(content),
		"lines":       total,
		"offsetLines": offsetLines,
		"truncated":   false,
	}
	setWindow := func(shown []string) {
		next := offsetLines + len(shown)
		out["content"] = strings.Join(shown, "\n")
		out["truncated"] = next < total
		if next < total {
			out["nextOffset"] = next
			out["hint"] = threadHint
		} else {
			delete(out, "nextOffset")
			delete(out, "hint")
		}
	}
	shown := make([]string, 0, len(window))
	longLineCut := false
	for i, line := range window {
		shown = append(shown, line)
		setWindow(shown)
		raw, _ := json.Marshal(out)
		if len(raw) <= inlineBudget {
			continue
		}
		if i == 0 {
			// A single line exceeds the cap: keep a byte-safe prefix of it.
			longLineCut = true
			break
		}
		shown = shown[:len(shown)-1]
		setWindow(shown)
		break
	}
	if longLineCut {
		out["note"] = "这一行过长，已按字节截断并跳过剩余部分"
		out["truncated"] = true
	}
	// Safety net for JSON escaping / rune boundaries: trim content to fit the
	// budget. Binary search keeps this cheap for a very long single line.
	if trimContentToFit(out, inlineBudget) {
		out["truncated"] = true
	}
	return out
}

// trimContentToFit shortens out["content"] until the JSON-marshaled envelope
// fits within limit bytes, returning whether content was shortened. It binary
// searches rune-safe prefixes instead of remarshaling once per removed byte.
func trimContentToFit(out map[string]any, limit int) bool {
	current, _ := out["content"].(string)
	raw, _ := json.Marshal(out)
	if len(raw) <= limit {
		return false
	}
	lo, hi := 0, len(current)
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		out["content"] = truncateUTF8(current, mid)
		raw, _ := json.Marshal(out)
		if len(raw) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	out["content"] = truncateUTF8(current, lo)
	return len(out["content"].(string)) < len(current)
}

// truncateUTF8 returns s cut to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	if max < 0 {
		max = 0
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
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
// MCP tool result: larger payloads are materialized under the hub data tmp dir
// and the handler returns {truncated,tmpDir,file,bytes,lines,tool,preview,hint}.
// The preview keeps the response useful for agents on other nodes, which cannot
// read the hub-local tmp file.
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
	out, merr := a.materializeOutput(agentID, tool, string(raw))
	if merr != nil {
		out = map[string]any{"truncated": true, "bytes": len(raw)}
	}
	out["lines"] = lines
	out["tool"] = tool
	out["preview"] = truncateUTF8(string(raw), maxPreviewBytes)
	out["hint"] = "结果超过内联上限（1KB/100 行），preview 为开头片段；完整 JSON 在 tmpDir/output.txt（tmpDir 在 Hub 本机，远端节点不可读，请调整该工具参数缩小结果）"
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
