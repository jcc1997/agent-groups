package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	fileinfra "agent-groups/internal/infra/files"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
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
	// memberViewInlineBytes is the larger inline budget for the two member
	// views (whoami, room_members). A normal leader room (boss + leader +
	// cos) or office (leader + up to 20 niuma) would otherwise exceed
	// the generic 1KB cap; these compact read-only views are the primary
	// identity/coordination surface, and whoami's long-standing inline keys
	// must stay directly readable for backwards compatibility. Larger rooms
	// still spill to node-local tmp under the same envelope policy.
	memberViewInlineBytes = 4096
	// nodeListInlineBytes is the inline budget for node_list. It enumerates
	// every machine and each runtime's model catalog (a single machine with
	// ~20 OpenCode models already exceeds 1KB) and has no pagination params,
	// so it must stay complete inline; it is also exempt from maxInlineLines.
	nodeListInlineBytes = 1 << 20
	// noticeListInlineBytes is the inline budget for notice_list. System
	// notices carry their per-recipient hint plus structured fields; the
	// 1KB default would truncate the very hint/fields AG-02 requires the
	// agent to see. notice_list has no pagination params.
	noticeListInlineBytes = 16 * 1024
	// taskReadInlineBytes is the inline budget for task_read. The default
	// payload carries the Brief, completion criteria, project and issue
	// summary; the 1KB generic cap would otherwise spill a representative
	// Brief to node-local tmp. The full Playbook is not inlined by default
	// (playbookInfo + playbook_read instead), so this budget is spent on the
	// task's own content.
	taskReadInlineBytes = 8 * 1024
	// roomSayInlineBytes is the inline budget for room_say. Every accepted
	// send returns the created message(s) plus optional thread-task advisories
	// (T1/T3); the 1KB generic cap would spill the advisory past the 512B
	// preview so the sender would not see it. room_say has no pagination
	// params.
	roomSayInlineBytes = 4 * 1024
	// projectInlineBytes is the inline budget for project_create / project_read.
	// A project payload carries the starter Playbook (embedded template, ~1.2KB)
	// plus its issue summaries; the 1KB generic cap would spill a freshly
	// created project's own payload to node-local tmp, which fails for an agent
	// that has been created but not started yet (the Node does not own it, so
	// PersistToolOutput answers TOOL_FORBIDDEN and only a preview survives).
	// Neither tool has pagination params; both are small metadata surfaces.
	projectInlineBytes = 8 * 1024
)

// toolInlineByteBudget returns the inline byte cap for one tool. Every tool
// keeps the D3 §2.2 1KB default except the bounded member views, notice_list,
// task_read, room_say and node_list.
func toolInlineByteBudget(tool string) int {
	switch tool {
	case "whoami", "room_members":
		return memberViewInlineBytes
	case "notice_list":
		return noticeListInlineBytes
	case "task_read":
		return taskReadInlineBytes
	case "room_say":
		return roomSayInlineBytes
	case "node_list":
		return nodeListInlineBytes
	case "project_create", "project_read":
		return projectInlineBytes
	default:
		return maxInlineBytes
	}
}

func registerKnowledgeTools() {
	registerTool("kb_search", "检索项目知识库（FTS5 派生索引；2 字查询走 LIKE 兜底）。任意角色可读；与 knowledge_* 的 root=project 是同一项目知识库（kb_* 是项目知识快捷入口）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"query":{"type":"string"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"默认 20"}
		},"required":["projectId","query"],"additionalProperties":false}`, toolKBSearch)
	registerTool("kb_read", "读取知识库文件；默认返回完整内容（超过内联上限时写入执行节点本地 tmp，返回 tmpDir/file/preview/hint）；显式传 offsetLines/maxLines 时返回内联窗口与 nextOffset 分页。任意角色可读；与 knowledge_read root=project 是同一项目知识库（kb_* 是项目知识快捷入口）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string","description":"相对 projects/<id>/knowledge 的路径"},
			"offsetLines":{"type":"integer","minimum":0},
			"maxLines":{"type":"integer","minimum":1,"maximum":1000}
		},"required":["projectId","path"],"additionalProperties":false}`, toolKBRead)
	registerTool("kb_context", "按问题装配知识库上下文（search + 文件片段，带字符预算）。任意角色可读；与 knowledge_* 的 root=project 是同一项目知识库（kb_* 是项目知识快捷入口）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"query":{"type":"string"},
			"maxChars":{"type":"integer","minimum":500,"maximum":50000,"description":"默认 8000"}
		},"required":["projectId","query"],"additionalProperties":false}`, toolKBContext)
	registerTool("kb_write", "写入项目知识库 Markdown 文件（仅 Leader/CoS，路径规范化后相对 projects/<id>/knowledge，仅允许 .md/.markdown；append 原子追加；触发自动 git 语义）。与 knowledge_write root=project 是同一项目知识库（kb_* 是项目知识快捷入口）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string"},
			"content":{"type":"string"},
			"mode":{"type":"string","enum":["overwrite","append"],"description":"默认 overwrite"}
		},"required":["projectId","path","content"],"additionalProperties":false}`, toolKBWrite)
	registerTool("kb_delete", "删除项目知识库文件（仅 Leader/CoS；路径规范化后使用）。与 knowledge_delete root=project 是同一项目知识库（kb_* 是项目知识快捷入口）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string"}
		},"required":["projectId","path"],"additionalProperties":false}`, toolKBDelete)
	registerTool("kb_index", "重建项目知识库 FTS5 派生索引（仅 Leader/CoS；扫描 projects/<id>/knowledge 下全部 .md/.markdown 与 *.board.jsonl；白板只索引节点文字）。与 knowledge_* 的 root=project 是同一项目知识库。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolKBIndex)
	// M7 free knowledge documents (6 tools): knowledge_list/read/write/append/delete/search.
	registerKnowledgeDocsTools()
	registerImageTools()
}

// normalizedKnowledgePath returns the cleaned, slash-separated path that a
// generic knowledge write/delete would target (best-effort even when invalid).
func normalizedKnowledgePath(relPath string) string {
	rel := strings.TrimSpace(relPath)
	if clean, err := fileinfra.ValidateRelPath(rel); err == nil {
		return filepath.ToSlash(clean)
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

// canonicalKnowledgeRelPath validates one root-relative knowledge path with
// the shared files rule and returns the canonical slash-separated path used as
// the single key for disk, audit, FTS and tool responses.
func canonicalKnowledgeRelPath(relPath string) (string, *shared.Error) {
	clean, err := fileinfra.ValidateRelPath(relPath)
	if err != nil {
		return "", knowledgePathError(err, relPath)
	}
	return filepath.ToSlash(clean), nil
}

// knowledgeToolError maps a storage-layer error to a stable tool error,
// preserving structured errors (for example an append size BAD_ARG).
func knowledgeToolError(err error, rel string) *shared.Error {
	if se, ok := shared.AsError(err); ok {
		return se
	}
	return knowledgePathError(err, rel)
}

// lockKnowledgeMutation serializes mutations of one canonical knowledge file
// (write/append/delete plus their audit and FTS side effects) across kb_*,
// knowledge_* and the Boss PUT entry.
func (a *App) lockKnowledgeMutation(root fileinfra.DocRoot, rel string) func() {
	key := root.Kind + "\x00" + root.AgentID + "\x00" + root.ProjectID + "\x00" + rel
	a.knowledgeLocksMu.Lock()
	if a.knowledgeLocks == nil {
		a.knowledgeLocks = map[string]*sync.Mutex{}
	}
	mu := a.knowledgeLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		a.knowledgeLocks[key] = mu
	}
	a.knowledgeLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// isKnowledgeBoardPath reports whether relPath normalizes to a whiteboard file
// name (*.board.jsonl, case-insensitive). Whiteboards are only modified by
// board_edit / the board page editor, never by generic knowledge tools.
func isKnowledgeBoardPath(relPath string) bool {
	return strings.HasSuffix(strings.ToLower(normalizedKnowledgePath(relPath)), boards.ProjectBoardSuffix)
}

func rejectKnowledgeBoardMutation(relPath string) error {
	if isKnowledgeBoardPath(relPath) {
		return shared.BadArg("whiteboard files (*.board.jsonl) can only be modified via board_edit or the board page editor")
	}
	return nil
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
	// Project knowledge writes: leader + cos (M7: cos is boss-level);
	// reads/search remain open to every agent (existing kb_* permission).
	if write && agent.Role != shared.RoleLeader && agent.Role != shared.RoleCoS {
		return shared.Agent{}, shared.ForbiddenTool("this knowledge tool is only allowed for leaders and the cos")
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
		OffsetLines *int   `json:"offsetLines"`
		MaxLines    *int   `json:"maxLines"`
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
	rel, perr := canonicalKnowledgeRelPath(args.Path)
	if perr != nil {
		return nil, perr
	}
	data, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, rel)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, shared.NotFound("knowledge file not found: " + rel)
		}
		return nil, knowledgeToolError(err, rel)
	}
	if args.OffsetLines != nil || args.MaxLines != nil {
		// Explicit pagination: return a bounded inline window + nextOffset
		// even when the file is large, so a window that fits stays inline.
		return a.renderToolText(agentID, "kb_read", rel, string(data),
			intOrZero(args.OffsetLines), intOrZero(args.MaxLines), maxInlineBytes), nil
	}
	// Default read (no explicit window): return the full content so a small
	// document stays inline and a large one spills at limitToolResult to the
	// executing Node's local tmp (full JSON preserved).
	return renderFullToolText(rel, string(data)), nil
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
		builder   strings.Builder
		files     []string
		usedRunes int
	)
	for _, hit := range hits {
		remaining := budget - usedRunes
		if remaining <= 0 {
			break
		}
		raw, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, hit.Path)
		if err != nil {
			continue
		}
		text, _ := knowledgeSearchText(hit.Path, raw)
		section := "## " + hit.Path + "\n\n" + strings.TrimSpace(text) + "\n\n"
		sectionRunes := utf8.RuneCountInString(section)
		if sectionRunes > remaining {
			// Keep only a rune-safe prefix of the section; a tiny remainder
			// is skipped so files never lists a file absent from context.
			if remaining > 100 {
				partial := truncateRunes(section, remaining)
				builder.WriteString(partial)
				if strings.HasPrefix(partial, "## "+hit.Path+"\n") {
					files = append(files, hit.Path)
				}
			}
			break
		}
		builder.WriteString(section)
		usedRunes += sectionRunes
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
	if err := rejectKnowledgeBoardMutation(args.Path); err != nil {
		return nil, err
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
	mode := args.Mode
	if mode == "" {
		mode = "overwrite"
	}
	switch mode {
	case "overwrite", "append":
	default:
		return nil, shared.BadArg("mode must be overwrite|append")
	}
	rel, perr := canonicalKnowledgeRelPath(args.Path)
	if perr != nil {
		return nil, perr
	}
	if !isKnowledgeMarkdownPath(rel) {
		return nil, shared.BadArg("only .md or .markdown knowledge files can be written: " + rel)
	}
	root := fileinfra.DocRoot{Kind: "project", ProjectID: args.ProjectID}
	unlock := a.lockKnowledgeMutation(root, rel)
	defer unlock()
	bytes := len(args.Content)
	finalContent := args.Content
	switch mode {
	case "overwrite":
		if _, err := a.knowledge.WriteKnowledge(ctx, args.ProjectID, rel, args.Content); err != nil {
			return nil, knowledgeToolError(err, rel)
		}
	case "append":
		_, err := a.knowledge.UpdateKnowledge(ctx, args.ProjectID, rel, func(existing []byte) ([]byte, error) {
			merged := make([]byte, 0, len(existing)+len(args.Content))
			merged = append(merged, existing...)
			merged = append(merged, args.Content...)
			bytes = len(merged)
			finalContent = string(merged)
			return merged, nil
		})
		if err != nil {
			return nil, knowledgeToolError(err, rel)
		}
	}
	a.audit(ctx, a.store, agentID, "kb.write", rel, map[string]any{"projectId": args.ProjectID, "bytes": bytes})
	a.refreshKnowledgeIndex(ctx, args.ProjectID, rel)
	a.replaceKnowledgeDocImageRefs(ctx, root, rel, finalContent)
	a.gitTrigger("kb-write", rel)
	return map[string]any{"path": rel, "bytes": bytes}, nil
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
	if err := rejectKnowledgeBoardMutation(args.Path); err != nil {
		return nil, err
	}
	if _, err := requireKnowledge(ctx, a, agentID, true); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	rel, perr := canonicalKnowledgeRelPath(args.Path)
	if perr != nil {
		return nil, perr
	}
	root := fileinfra.DocRoot{Kind: "project", ProjectID: args.ProjectID}
	unlock := a.lockKnowledgeMutation(root, rel)
	defer unlock()
	if err := a.knowledge.DeleteKnowledge(ctx, args.ProjectID, rel); err != nil {
		if os.IsNotExist(err) {
			return nil, shared.NotFound("knowledge file not found: " + rel)
		}
		return nil, knowledgeToolError(err, rel)
	}
	a.audit(ctx, a.store, agentID, "kb.delete", rel, map[string]any{"projectId": args.ProjectID})
	a.clearKnowledgeDocImageRefs(ctx, root, rel)
	if err := a.store.KBIndexDelete(ctx, args.ProjectID, rel); err != nil {
		a.log.Warn("kb fts incremental delete failed", "path", rel, "error", err)
	}
	a.gitTrigger("kb-delete", rel)
	return map[string]any{"deleted": rel}, nil
}

func toolKBIndex(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	// Index rebuild is a write-side project knowledge operation: Leader and
	// CoS only, matching kb_write/kb_delete (Niuma remains read-only).
	if _, err := requireKnowledge(ctx, a, agentID, true); err != nil {
		return nil, err
	}
	if _, err := a.requireProject(ctx, args.ProjectID); err != nil {
		return nil, err
	}
	listed, err := a.docsStore().ListAll(ctx, fileinfra.DocRoot{Kind: "project", ProjectID: args.ProjectID}, "")
	if err != nil {
		return nil, internal(err)
	}
	docs := make([]shared.KBDoc, 0, len(listed))
	totalBytes := 0
	for _, file := range listed {
		if isProjectBoardPath(file.Path) {
			// Read whiteboards through the board store's canonical per-file
			// lock so a concurrent board_edit (file write + side effects) is
			// not observed as a half-written or stale snapshot.
			boardStore, berr := a.projectBoardStore()
			if berr != nil {
				return nil, berr
			}
			boardFile, berr := boardStore.ReadProjectBoard(ctx, args.ProjectID, file.Path)
			if berr != nil {
				continue
			}
			text, ok := boardSearchText(boardFile.Raw)
			if !ok {
				continue
			}
			docs = append(docs, shared.KBDoc{Path: file.Path, Text: text})
			totalBytes += len(boardFile.Raw)
			continue
		}
		if !isKnowledgeMarkdownPath(file.Path) {
			continue
		}
		raw, err := a.knowledge.ReadKnowledge(ctx, args.ProjectID, file.Path)
		if err != nil {
			continue
		}
		text, ok := knowledgeSearchText(file.Path, raw)
		if !ok {
			continue
		}
		docs = append(docs, shared.KBDoc{Path: file.Path, Text: text})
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

// intOrZero returns *p or 0 when p is nil (absent argument).
func intOrZero(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// renderFullToolText is the default (no offsetLines/maxLines requested) read
// shape: the complete content with no windowing or nextOffset, so
// limitToolResult either returns it inline (small doc) or spills the complete
// serialized JSON result to the executing Node's local tmp.
func renderFullToolText(name, content string) map[string]any {
	return map[string]any{
		"path":        name,
		"content":     content,
		"bytes":       len(content),
		"lines":       countContentLines(content),
		"offsetLines": 0,
		"truncated":   false,
	}
}

// countContentLines counts content lines the same way renderToolText slices
// them: a trailing newline does not add a line; empty content has 0 lines.
func countContentLines(content string) int {
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return len(lines)
}

// renderToolText renders an explicitly requested page (offsetLines and/or
// maxLines present in the raw tool arguments) as a bounded inline window with
// nextOffset when more lines remain. It is only used for explicit pagination:
// default reads return renderFullToolText so limitToolResult can spill the
// full result to node-local tmp instead of silently truncating it.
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

// truncateRunes returns s cut to at most max runes, never splitting a UTF-8
// sequence. A non-positive max returns "".
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}

// maxMessageRunes caps persisted error diagnostics and error-episode messages
// (counted in runes so multi-byte text is never cut mid-character).
const maxMessageRunes = 4000

// materializeOutput is the in-process/unit-test fallback for an oversized tool
// result: it writes <data>/tmp/<agentID>/.agent-groups/tmp/... on the Hub.
// Production node execution never calls it (limitToolResult relays the result
// to the owning Node for node-local persistence instead); it exists so tests
// with an injected fake runtime and no Node broker keep working. It is
// deliberately not under <data>/agents/ so the hub never materializes a
// per-agent runtime directory.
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

// limitToolResult enforces the D3 §2.2 inline cap (1KB or 100 lines, except the
// 4KB budget for the compact whoami/room_members member views) for every MCP
// tool result. In node execution mode (production) an oversized payload is
// relayed over the authenticated Hub↔Node channel and persisted to the owning
// agent's node-local tmp; the handler returns the compact envelope
// {truncated,tmpDir,file,bytes,lines,tool,preview,hint} pointing at that
// node-local path (readable with the agent's own read/bash tools). If the node
// is offline/old/silent the envelope carries preview + error + hint and NO
// Hub-local tmpDir.
//
// The execution-side persistence is the explicit runtime.AgentRuntime
// PersistToolOutput capability: nodeBroker relays it to the owning Node, while
// runtimes without an execution-side tmp (in-process Manager, legacy Port)
// return ErrUnsupported and keep the historical Hub-local tmp fallback. Any
// other relay error is surfaced as a failure envelope without a Hub-local path.
func (a *App) limitToolResult(ctx context.Context, agentID, tool string, data any) any {
	if data == nil {
		return data
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return data
	}
	lines := toolResultLines(data, raw)
	budget := toolInlineByteBudget(tool)
	// node_list has no pagination params and is the full machine/model catalog,
	// so it is exempt from the 100-line pretty-print cap as well.
	withinLines := lines <= maxInlineLines || tool == "node_list"
	if len(raw) <= budget && withinLines {
		return data
	}
	budgetLabel := "1KB"
	if budget != maxInlineBytes {
		budgetLabel = fmt.Sprintf("%dKB", budget/1024)
	}
	preview := truncateUTF8(string(raw), maxPreviewBytes)
	if a.runtime != nil {
		res, perr := a.runtime.PersistToolOutput(ctx, agentID, tool, string(raw))
		if perr == nil {
			a.log.Debug("tool output relayed to node-local tmp", "agentId", agentID, "tool", tool,
				"bytes", len(raw), "lines", lines)
			return map[string]any{
				"truncated": true,
				"tmpDir":    res.TmpDir,
				"file":      res.File,
				"bytes":     len(raw),
				"lines":     lines,
				"tool":      tool,
				"preview":   preview,
				"hint": "结果超过内联上限（" + budgetLabel + "/100 行），preview 为开头片段；完整 JSON 已写入执行该 agent 的节点本地 tmpDir/" +
					res.File + "，可在该节点用 read/bash 直接读取：" + filepath.Join(res.TmpDir, res.File),
			}
		}
		if !errors.Is(perr, runtime.ErrUnsupported) {
			a.log.Warn("tool output relay failed", "agentId", agentID, "tool", tool,
				"bytes", len(raw), "error", toolOutputErrorCode(perr), "detail", perr.Error())
			return toolOutputFailureEnvelope(tool, raw, lines, preview, perr)
		}
	}
	// In-process/legacy runtimes without an execution-side tmp: keep the old
	// Hub-local tmp fallback. Production node mode never reaches this branch.
	out, merr := a.materializeOutput(agentID, tool, string(raw))
	if merr != nil {
		return toolOutputFailureEnvelope(tool, raw, lines, preview, merr)
	}
	out["lines"] = lines
	out["tool"] = tool
	out["preview"] = preview
	file, _ := out["file"].(string)
	out["hint"] = "结果超过内联上限（" + budgetLabel + "/100 行），preview 为开头片段；完整 JSON 已保存到 tmpDir/" + file + "，可用 read/bash 读取"
	return out
}

// toolResultLines returns the effective line count used by the D3 §2.2 inline
// cap (1KB or 100 lines) and carried in the envelope `lines` field:
//   - results with a string `content` (kb_read/knowledge_read and similar
//     text tools) use the content's real line count (same trailing-newline
//     rule as the read tools), so a >100-line document spills even when tiny;
//   - other results use the line count of the pretty-printed serialized JSON
//     (compact JSON has no literal newlines, so counting raw bytes would
//     always be 1 and leave the 100-line cap inert).
func toolResultLines(data any, raw []byte) int {
	if m, ok := data.(map[string]any); ok {
		if content, ok := m["content"].(string); ok {
			if n := countContentLines(content); n > 0 {
				return n
			}
			return 1
		}
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return strings.Count(string(raw), "\n") + 1
	}
	return strings.Count(buf.String(), "\n") + 1
}

// toolOutputErrorCode extracts the wire/app error code from a relay error.
func toolOutputErrorCode(err error) string {
	code := nodewire.CodeToolOutputFailed
	if se, ok := shared.AsError(err); ok && se.Code != "" {
		code = se.Code
	}
	return code
}

// toolOutputFailureEnvelope is returned when an oversized result could not be
// persisted on the executing Node: the agent still gets a bounded preview and
// an explicit error code/hint, but never a Hub-local tmpDir/file path.
func toolOutputFailureEnvelope(tool string, raw []byte, lines int, preview string, err error) map[string]any {
	code := toolOutputErrorCode(err)
	return map[string]any{
		"truncated": true,
		"bytes":     len(raw),
		"lines":     lines,
		"tool":      tool,
		"preview":   preview,
		"error":     code,
		"hint": "结果超过内联上限（1KB/100 行），preview 为开头片段；完整 JSON 未能写入执行该 agent 的节点本地 tmp（" +
			code + "），未返回 Hub 本地路径。请缩小请求或使用 offsetLines/maxLines 分页，待节点在线/升级后重试",
	}
}

// refreshKnowledgeIndex updates the derived FTS row for one written knowledge
// file so kb_search stays fresh without a full kb_index (X7/D4 §2.4).
func (a *App) refreshKnowledgeIndex(ctx context.Context, projectID, relPath string) {
	if a.knowledge == nil {
		return
	}
	rel, perr := canonicalKnowledgeRelPath(relPath)
	if perr != nil {
		a.log.Warn("kb fts incremental refresh rejected path", "path", relPath, "error", perr)
		return
	}
	raw, err := a.knowledge.ReadKnowledge(ctx, projectID, rel)
	if err != nil {
		a.log.Warn("kb fts incremental read failed", "path", rel, "error", err)
		return
	}
	text, ok := knowledgeSearchText(rel, raw)
	if !ok {
		if err := a.store.KBIndexDelete(ctx, projectID, rel); err != nil {
			a.log.Warn("kb fts incremental delete failed", "path", rel, "error", err)
		}
		return
	}
	if err := a.store.KBIndexUpsert(ctx, projectID, rel, text); err != nil {
		a.log.Warn("kb fts incremental upsert failed", "path", rel, "error", err)
	}
}
