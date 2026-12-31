package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
)

// M7 knowledge free documents (D3 §13.6): six MCP tools over three roots:
//   - agent   → knowledge/agents/<callerId>/ (own dir only, any agent)
//   - boss    → knowledge/boss/ (read: boss|leader|cos; write: leader|cos)
//   - project → projects/<projectId>/knowledge/ (same truth as kb_*; write
//     leader|cos, read any agent)
//
// No FTS table is created for agent/boss roots (file traversal search); the
// project root delegates search to the derived kb FTS index.
const knowledgeMaxBytes = 256 * 1024

func registerKnowledgeDocsTools() {
	registerTool("knowledge_list", "列出自由知识文档（root=agent 本人目录 / project / 共享根；共享根的枚举值见 schema）。权限：agent 根任意角色可读写本人目录；共享根 Niuma 不可读（仅 Leader/CoS），写/删仅 Leader/CoS；project 根任意角色可读，写/删仅 Leader/CoS。root=project 与 kb_* 是同一项目知识库，kb_* 是项目知识快捷入口。", `{
		"type":"object","properties":{
			"root":{"type":"string","enum":["agent","boss","project"]},
			"projectId":{"type":"string","description":"root=project 时必填"},
			"path":{"type":"string","description":"相对子目录（可选）"},
			"limit":{"type":"integer","minimum":1,"maximum":1000,"description":"默认 200"}
		},"required":["root"],"additionalProperties":false}`, toolKnowledgeList)
	registerTool("knowledge_read", "读取自由知识文档（相对路径；默认返回完整内容，超过内联上限时写入执行节点本地 tmp 并返回 tmpDir/file/preview/hint；显式传 offsetLines/maxLines 时返回内联窗口与 nextOffset 分页）。权限：agent 根读本人目录（任意角色）；共享根 Niuma 不可读（仅 Leader/CoS）；project 根任意角色可读。root=project 与 kb_read 是同一项目知识库，kb_* 是项目知识快捷入口。", `{
		"type":"object","properties":{
			"root":{"type":"string","enum":["agent","boss","project"]},
			"projectId":{"type":"string","description":"root=project 时必填"},
			"path":{"type":"string","description":"相对 root 的路径"},
			"offsetLines":{"type":"integer","minimum":0},
			"maxLines":{"type":"integer","minimum":1,"maximum":1000}
		},"required":["root","path"],"additionalProperties":false}`, toolKnowledgeRead)
	registerTool("knowledge_write", "写入自由知识文档（≤256KB；相对路径；触发自动 git）。权限：agent 根任意角色可写本人目录；共享根/project 根仅 Leader/CoS 可写。root=project 与 kb_write 是同一项目知识库，kb_* 是项目知识快捷入口。", `{
		"type":"object","properties":{
			"root":{"type":"string","enum":["agent","boss","project"]},
			"projectId":{"type":"string","description":"root=project 时必填"},
			"path":{"type":"string","description":"相对 root 的路径"},
			"content":{"type":"string"},
			"mode":{"type":"string","enum":["overwrite","append"],"description":"默认 overwrite"}
		},"required":["root","path","content"],"additionalProperties":false}`, toolKnowledgeWrite)
	registerTool("knowledge_append", "向自由知识文档追加内容（文件不存在时创建；≤256KB；触发自动 git）。权限：agent 根任意角色可写本人目录；共享根/project 根仅 Leader/CoS 可写。root=project 与 kb_write 是同一项目知识库，kb_* 是项目知识快捷入口。", `{
		"type":"object","properties":{
			"root":{"type":"string","enum":["agent","boss","project"]},
			"projectId":{"type":"string","description":"root=project 时必填"},
			"path":{"type":"string","description":"相对 root 的路径"},
			"content":{"type":"string"}
		},"required":["root","path","content"],"additionalProperties":false}`, toolKnowledgeAppend)
	registerTool("knowledge_delete", "删除自由知识文档。权限：agent 根任意角色可删本人目录；共享根/project 根仅 Leader/CoS 可删。root=project 与 kb_delete 是同一项目知识库，kb_* 是项目知识快捷入口。", `{
		"type":"object","properties":{
			"root":{"type":"string","enum":["agent","boss","project"]},
			"projectId":{"type":"string","description":"root=project 时必填"},
			"path":{"type":"string","description":"相对 root 的路径"}
		},"required":["root","path"],"additionalProperties":false}`, toolKnowledgeDelete)
	registerTool("knowledge_search", "搜索自由知识文档（agent 根与共享根为文件遍历匹配，不建 FTS；project 根走项目知识 FTS5）。权限：agent 根搜索本人目录（任意角色）；共享根 Niuma 不可读（仅 Leader/CoS）；project 根任意角色可读。root=project 与 kb_search 是同一项目知识库，kb_* 是项目知识快捷入口。", `{
		"type":"object","properties":{
			"root":{"type":"string","enum":["agent","boss","project"]},
			"projectId":{"type":"string","description":"root=project 时必填"},
			"query":{"type":"string"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"默认 20"}
		},"required":["root","query"],"additionalProperties":false}`, toolKnowledgeSearch)
}

func (a *App) docsStore() *files.DocsStore { return files.NewDocsStore(a.dataDir) }

// knowledgeDocRoot validates root/projectId and returns the filesystem root
// descriptor (permissions are checked separately by knowledgeRootAllowed).
func (a *App) knowledgeDocRoot(ctx context.Context, root, projectID string) (files.DocRoot, *shared.Error) {
	switch strings.ToLower(strings.TrimSpace(root)) {
	case "agent":
		return files.DocRoot{Kind: "agent"}, nil
	case "boss":
		return files.DocRoot{Kind: "boss"}, nil
	case "project":
		projectID = strings.TrimSpace(projectID)
		if projectID == "" {
			return files.DocRoot{}, shared.BadArg("projectId is required for root=project")
		}
		if _, err := a.requireProject(ctx, projectID); err != nil {
			if se, ok := shared.AsError(err); ok {
				return files.DocRoot{}, se
			}
			return files.DocRoot{}, internal(err)
		}
		return files.DocRoot{Kind: "project", ProjectID: projectID}, nil
	default:
		return files.DocRoot{}, shared.BadArg("root must be agent|boss|project")
	}
}

// knowledgeRootAllowed enforces the D3 §13.6 permission matrix for one root.
// M9: the boss root is writable by leaders as well as the cos.
func knowledgeRootAllowed(actor shared.Agent, root string, write bool) *shared.Error {
	switch root {
	case "agent":
		// Root maps to the caller's own directory; no cross-agent access exists.
		return nil
	case "boss":
		if actor.Role == shared.RoleNiuma {
			return shared.NewError(shared.CodeKnowledgeRootForbidden, "niuma cannot access the shared knowledge root")
		}
		if write && actor.Role != shared.RoleLeader && actor.Role != shared.RoleCoS {
			return shared.NewError(shared.CodeKnowledgeRootForbidden, "only leaders and the cos can write or delete the shared knowledge root")
		}
		return nil
	case "project":
		if write && actor.Role != shared.RoleLeader && actor.Role != shared.RoleCoS {
			return shared.NewError(shared.CodeKnowledgeRootForbidden, "only leaders and the cos can write or delete project knowledge")
		}
		return nil
	}
	return shared.BadArg("root must be agent|boss|project")
}

// logicalKnowledgePath is the data-dir-relative path used for audit targets and
// auto-git summaries.
func logicalKnowledgePath(root files.DocRoot, actorID, rel string) string {
	rel = filepath.ToSlash(rel)
	switch root.Kind {
	case "agent":
		return "knowledge/agents/" + actorID + "/" + rel
	case "boss":
		return "knowledge/boss/" + rel
	case "project":
		return "projects/" + root.ProjectID + "/knowledge/" + rel
	}
	return rel
}

// knowledgePathError maps files.DocsStore errors to the M7 knowledge error codes.
func knowledgePathError(err error, rel string) *shared.Error {
	switch {
	case errors.Is(err, files.ErrPathInvalid), errors.Is(err, files.ErrPathEscape):
		return shared.NewError(shared.CodeKnowledgePathInvalid, "invalid knowledge path: "+rel).
			WithHint("path is relative to the root, must not be absolute, contain '..', or escape via a symlink")
	case errors.Is(err, files.ErrIsDir):
		return shared.BadArg("knowledge path is a directory: " + rel)
	case os.IsNotExist(err):
		return shared.NotFound("knowledge file not found: " + rel)
	default:
		return internal(err)
	}
}

// isKnowledgeMarkdownPath reports whether rel is an ordinary project
// markdown document (not a whiteboard file). Shared by tree-adjacent write
// validation, kb_index and incremental FTS refresh.
func isKnowledgeMarkdownPath(rel string) bool {
	return files.IsKnowledgeMarkdownPath(rel)
}

// bossKnowledgeWriteError maps path/write failures to stable app errors
// without echoing the absolute data-dir path.
func bossKnowledgeWriteError(relPath string, err error) *shared.Error {
	safe := safeBoardRelPath(relPath)
	label := ""
	if safe != "" {
		label = " " + safe
	}
	switch {
	case errors.Is(err, files.ErrPathInvalid):
		return shared.BadArg("invalid knowledge path" + label + ": path must be relative and must not contain '..' or NUL")
	case errors.Is(err, files.ErrPathEscape):
		return shared.BadArg("invalid knowledge path" + label + ": escapes the project knowledge root")
	case errors.Is(err, files.ErrIsDir):
		return shared.BadArg("knowledge path" + label + " is a directory")
	case errors.Is(err, syscall.ENOTDIR):
		return shared.BadArg("invalid knowledge path" + label + ": path component is not a directory")
	case errors.Is(err, syscall.ELOOP):
		return shared.BadArg("invalid knowledge path" + label + ": too many levels of symbolic links")
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		reason := "filesystem error"
		if pe.Err != nil {
			reason = pe.Err.Error()
		}
		if safe != "" {
			return shared.InternalErr("knowledge file write failed for " + safe + ": " + reason)
		}
		return shared.InternalErr("knowledge file write failed: " + reason)
	}
	return shared.InternalErr("knowledge file write failed")
}

// checkKnowledgeWriteSymlinks rejects any symlink at the knowledge root or
// along the relative path, including dangling links whose target does not
// exist yet (filepath.EvalSymlinks cannot resolve those).
func checkKnowledgeWriteSymlinks(rootDir, rel string) error {
	if info, err := os.Lstat(rootDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return files.ErrPathEscape
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	cur := rootDir
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return files.ErrPathEscape
		}
	}
	return nil
}

// BossWriteKnowledgeFile overwrites or creates one ordinary project markdown
// document for Boss HTTP PUT /api/v1/projects/{id}/knowledge/file. Whiteboard
// *.board.jsonl files are rejected here and must use board_edit / board ops.
func (a *App) BossWriteKnowledgeFile(ctx context.Context, projectID, relPath, content string) (map[string]any, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, shared.BadArg("projectId is required")
	}
	if _, err := a.requireProject(ctx, projectID); err != nil {
		if se, ok := shared.AsError(err); ok {
			return nil, se
		}
		return nil, internal(err)
	}
	if strings.TrimSpace(relPath) == "" {
		return nil, shared.BadArg("path is required")
	}
	clean, verr := files.ValidateRelPath(relPath)
	if verr != nil {
		return nil, bossKnowledgeWriteError(relPath, verr)
	}
	rel := filepath.ToSlash(clean)
	if isKnowledgeBoardPath(rel) {
		return nil, shared.BadArg("whiteboard files (*.board.jsonl) can only be modified via board_edit or the /projects/{id}/board/ops ops API: " + rel)
	}
	if !isKnowledgeMarkdownPath(rel) {
		return nil, shared.BadArg("only .md or .markdown knowledge files can be written: " + rel)
	}
	if len(content) > knowledgeMaxBytes {
		return nil, shared.BadArg("content is too large (max 256KB)")
	}
	if a.knowledge == nil {
		return nil, shared.InternalErr("knowledge store is not configured")
	}
	root := files.DocRoot{Kind: "project", ProjectID: projectID}
	store := a.docsStore()
	rootDir, rerr := store.RootDir(root)
	if rerr != nil {
		return nil, bossKnowledgeWriteError(rel, rerr)
	}
	if serr := checkKnowledgeWriteSymlinks(rootDir, rel); serr != nil {
		return nil, bossKnowledgeWriteError(rel, serr)
	}
	unlock := a.lockKnowledgeMutation(root, rel)
	defer unlock()
	abs, werr := store.Write(ctx, root, clean, content)
	if werr != nil {
		return nil, bossKnowledgeWriteError(rel, werr)
	}
	updatedAt := time.Now().UTC().Format(time.RFC3339)
	if info, serr := os.Stat(abs); serr == nil {
		updatedAt = info.ModTime().UTC().Format(time.RFC3339)
	}
	a.audit(ctx, a.store, shared.BossMemberID, "knowledge.write", projectID+":"+rel, map[string]any{
		"projectId": projectID, "path": rel, "bytes": len(content), "mode": "overwrite",
	})
	a.refreshKnowledgeIndex(ctx, projectID, rel)
	a.replaceKnowledgeDocImageRefs(ctx, root, rel, content)
	a.gitTrigger("knowledge-write", logicalKnowledgePath(root, shared.BossMemberID, rel))
	a.publish("knowledge.updated", map[string]any{
		"projectId": projectID, "path": rel, "action": "write", "updatedAt": updatedAt,
	})
	return map[string]any{
		"projectId": projectID, "path": rel, "content": content, "bytes": len(content), "updatedAt": updatedAt,
	}, nil
}

// knowledgeActor loads the calling agent (root=agent uses its id).
func (a *App) knowledgeActor(ctx context.Context, agentID string) (shared.Agent, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	return agent, nil
}

func toolKnowledgeList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Root      string `json:"root"`
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
		Limit     int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := a.knowledgeActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	root, rerr := a.knowledgeDocRoot(ctx, args.Root, args.ProjectID)
	if rerr != nil {
		return nil, rerr
	}
	if root.Kind == "agent" {
		root.AgentID = actor.ID
	}
	if perr := knowledgeRootAllowed(actor, root.Kind, false); perr != nil {
		return nil, perr
	}
	sub := ""
	if strings.TrimSpace(args.Path) != "" {
		clean, perr := canonicalKnowledgeRelPath(args.Path)
		if perr != nil {
			return nil, perr
		}
		sub = clean
	}
	items, lerr := a.docsStore().List(ctx, root, sub, args.Limit)
	if lerr != nil {
		return nil, knowledgePathError(lerr, args.Path)
	}
	return map[string]any{"root": root.Kind, "path": sub, "files": items, "count": len(items)}, nil
}

func toolKnowledgeRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Root        string `json:"root"`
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
	actor, err := a.knowledgeActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	root, rerr := a.knowledgeDocRoot(ctx, args.Root, args.ProjectID)
	if rerr != nil {
		return nil, rerr
	}
	if root.Kind == "agent" {
		root.AgentID = actor.ID
	}
	if perr := knowledgeRootAllowed(actor, root.Kind, false); perr != nil {
		return nil, perr
	}
	rel, perr := canonicalKnowledgeRelPath(args.Path)
	if perr != nil {
		return nil, perr
	}
	data, rerr2 := a.docsStore().Read(ctx, root, rel)
	if rerr2 != nil {
		return nil, knowledgePathError(rerr2, rel)
	}
	var out map[string]any
	if args.OffsetLines != nil || args.MaxLines != nil {
		// Explicit pagination: bounded inline window + nextOffset. Leave room
		// for the root field added below so a window that fits the inline cap
		// stays inline instead of being spilled by limitToolResult.
		out = a.renderToolText(agentID, "knowledge_read", rel, string(data),
			intOrZero(args.OffsetLines), intOrZero(args.MaxLines), maxInlineBytes-knowledgeReadRootReserve)
	} else {
		// Default read: full content; small docs stay inline, large docs spill
		// to the executing Node's local tmp with the complete JSON preserved.
		out = renderFullToolText(rel, string(data))
	}
	out["root"] = root.Kind
	return out, nil
}

func toolKnowledgeWrite(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Root      string `json:"root"`
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
		Content   string `json:"content"`
		Mode      string `json:"mode"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	return a.knowledgeWrite(ctx, agentID, args.Root, args.ProjectID, args.Path, args.Content, args.Mode)
}

func toolKnowledgeAppend(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Root      string `json:"root"`
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
		Content   string `json:"content"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	return a.knowledgeWrite(ctx, agentID, args.Root, args.ProjectID, args.Path, args.Content, "append")
}

func (a *App) knowledgeWrite(ctx context.Context, agentID, rootName, projectID, path, content, mode string) (any, error) {
	if strings.TrimSpace(path) == "" {
		return nil, shared.BadArg("path is required")
	}
	if err := rejectKnowledgeBoardMutation(path); err != nil {
		return nil, err
	}
	if mode == "" {
		mode = "overwrite"
	}
	if mode != "overwrite" && mode != "append" {
		return nil, shared.BadArg("mode must be overwrite|append")
	}
	if len(content) > knowledgeMaxBytes {
		return nil, shared.BadArg("content is too large (max 256KB)")
	}
	actor, err := a.knowledgeActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	root, rerr := a.knowledgeDocRoot(ctx, rootName, projectID)
	if rerr != nil {
		return nil, rerr
	}
	if root.Kind == "agent" {
		root.AgentID = actor.ID
	}
	if perr := knowledgeRootAllowed(actor, root.Kind, true); perr != nil {
		return nil, perr
	}
	rel, perr := canonicalKnowledgeRelPath(path)
	if perr != nil {
		return nil, perr
	}
	if root.Kind == "project" && !isKnowledgeMarkdownPath(rel) {
		return nil, shared.BadArg("only .md or .markdown knowledge files can be written: " + rel)
	}
	unlock := a.lockKnowledgeMutation(root, rel)
	defer unlock()
	store := a.docsStore()
	body := content
	if mode == "append" {
		uerr := store.Update(ctx, root, rel, func(existing []byte) ([]byte, error) {
			if len(existing)+len(content) > knowledgeMaxBytes {
				return nil, shared.BadArg("content is too large (max 256KB after append)")
			}
			merged := make([]byte, 0, len(existing)+len(content))
			merged = append(merged, existing...)
			merged = append(merged, content...)
			body = string(merged)
			return merged, nil
		})
		if uerr != nil {
			return nil, knowledgeToolError(uerr, rel)
		}
	} else if _, werr := store.Write(ctx, root, rel, content); werr != nil {
		return nil, knowledgeToolError(werr, rel)
	}
	logical := logicalKnowledgePath(root, actor.ID, rel)
	action := "knowledge.write"
	if mode == "append" {
		action = "knowledge.append"
	}
	a.auditWith(ctx, a.store, agentID, action, logical, "", "", map[string]any{
		"root": root.Kind, "path": rel, "projectId": root.ProjectID, "bytes": len(body), "mode": mode,
	})
	a.replaceKnowledgeDocImageRefs(ctx, root, rel, body)
	if root.Kind == "project" {
		// Project knowledge shares the kb FTS derived index with kb_write.
		a.refreshKnowledgeIndex(ctx, root.ProjectID, rel)
	}
	a.gitTrigger("knowledge-write", logical)
	return map[string]any{
		"root": root.Kind, "path": rel, "bytes": len(body), "mode": mode,
	}, nil
}

func toolKnowledgeDelete(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Root      string `json:"root"`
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
	actor, err := a.knowledgeActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	root, rerr := a.knowledgeDocRoot(ctx, args.Root, args.ProjectID)
	if rerr != nil {
		return nil, rerr
	}
	if root.Kind == "agent" {
		root.AgentID = actor.ID
	}
	if perr := knowledgeRootAllowed(actor, root.Kind, true); perr != nil {
		return nil, perr
	}
	rel, perr := canonicalKnowledgeRelPath(args.Path)
	if perr != nil {
		return nil, perr
	}
	unlock := a.lockKnowledgeMutation(root, rel)
	defer unlock()
	if derr := a.docsStore().Delete(ctx, root, rel); derr != nil {
		return nil, knowledgeToolError(derr, rel)
	}
	logical := logicalKnowledgePath(root, actor.ID, rel)
	a.auditWith(ctx, a.store, agentID, "knowledge.delete", logical, "", "", map[string]any{
		"root": root.Kind, "path": rel, "projectId": root.ProjectID,
	})
	a.clearKnowledgeDocImageRefs(ctx, root, rel)
	if root.Kind == "project" {
		if kerr := a.store.KBIndexDelete(ctx, root.ProjectID, rel); kerr != nil {
			a.log.Warn("kb fts incremental delete failed", "path", rel, "error", kerr)
		}
	}
	a.gitTrigger("knowledge-delete", logical)
	return map[string]any{"root": root.Kind, "deleted": rel}, nil
}

func toolKnowledgeSearch(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Root      string `json:"root"`
		ProjectID string `json:"projectId"`
		Query     string `json:"query"`
		Limit     int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return nil, shared.BadArg("query is required")
	}
	actor, err := a.knowledgeActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	root, rerr := a.knowledgeDocRoot(ctx, args.Root, args.ProjectID)
	if rerr != nil {
		return nil, rerr
	}
	if root.Kind == "agent" {
		root.AgentID = actor.ID
	}
	if perr := knowledgeRootAllowed(actor, root.Kind, false); perr != nil {
		return nil, perr
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if root.Kind == "project" {
		// Project knowledge search prefers the existing FTS5 index (kb_search).
		hits, serr := a.store.KBSearch(ctx, root.ProjectID, query, limit)
		if serr != nil {
			return nil, internal(serr)
		}
		if hits == nil {
			hits = []shared.KBSearchHit{}
		}
		return map[string]any{"root": "project", "query": query, "hits": hits}, nil
	}
	hits, serr := a.docsStore().Search(ctx, root, query, limit)
	if serr != nil {
		if errors.Is(serr, files.ErrPathInvalid) {
			return nil, knowledgePathError(serr, "")
		}
		return nil, internal(serr)
	}
	if hits == nil {
		hits = []files.DocHit{}
	}
	return map[string]any{"root": root.Kind, "query": query, "hits": hits}, nil
}

// ----- Boss read-only API for one agent's private knowledge root -----

// requireAgentExists validates the {id} path parameter of the Boss agent
// knowledge API: an unknown agent is NOT_FOUND, not an empty tree.
func (a *App) requireAgentExists(ctx context.Context, agentID string) error {
	if _, found, err := a.store.GetAgent(ctx, agentID); err != nil {
		return internal(err)
	} else if !found {
		return mapNotFound("agent not found")
	}
	return nil
}

// AgentKnowledgeTree returns one agent's private knowledge file tree for the
// Boss UI (GET /api/v1/agents/{id}/knowledge/tree). Read-only: the caller
// never sees a Hub-local path, and a missing agent root dir is an empty tree.
func (a *App) AgentKnowledgeTree(ctx context.Context, agentID string) (map[string]any, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, shared.BadArg("agentId is required")
	}
	if err := a.requireAgentExists(ctx, agentID); err != nil {
		return nil, err
	}
	list, err := a.docsStore().ListAll(ctx, files.DocRoot{Kind: "agent", AgentID: agentID}, "")
	if err != nil {
		return nil, knowledgePathError(err, "")
	}
	if list == nil {
		list = []shared.KnowledgeFile{}
	}
	return map[string]any{"agentId": agentID, "files": list}, nil
}

// AgentKnowledgeFile reads one document from an agent's private knowledge root
// for the Boss UI (GET /api/v1/agents/{id}/knowledge/file?path=...). Path
// validation reuses files.ValidateRelPath and DocsStore's escape checks.
func (a *App) AgentKnowledgeFile(ctx context.Context, agentID, relPath string) (map[string]any, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, shared.BadArg("agentId is required")
	}
	if err := a.requireAgentExists(ctx, agentID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(relPath) == "" {
		return nil, shared.BadArg("path is required")
	}
	clean, verr := files.ValidateRelPath(relPath)
	if verr != nil {
		return nil, knowledgePathError(verr, relPath)
	}
	rel := filepath.ToSlash(clean)
	raw, err := a.docsStore().Read(ctx, files.DocRoot{Kind: "agent", AgentID: agentID}, rel)
	if err != nil {
		return nil, knowledgePathError(err, rel)
	}
	return map[string]any{"path": rel, "content": string(raw), "bytes": len(raw)}, nil
}

// AgentKnowledgeSearch full-text searches one agent's private knowledge root
// for the Boss UI (GET /api/v1/agents/{id}/knowledge/search?q=...&limit=...),
// reusing files.DocsStore.Search.
func (a *App) AgentKnowledgeSearch(ctx context.Context, agentID, query string, limit int) (map[string]any, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, shared.BadArg("agentId is required")
	}
	if err := a.requireAgentExists(ctx, agentID); err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, shared.BadArg("q is required")
	}
	hits, err := a.docsStore().Search(ctx, files.DocRoot{Kind: "agent", AgentID: agentID}, query, limit)
	if err != nil {
		return nil, knowledgePathError(err, "")
	}
	if hits == nil {
		hits = []files.DocHit{}
	}
	return map[string]any{"agentId": agentID, "query": query, "hits": hits}, nil
}
