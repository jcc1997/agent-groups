package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/platform/id"
)

// BoardNodeView is one valid .board.jsonl node returned by board_read/HTTP.
type BoardNodeView struct {
	ID   string `json:"id"`
	Rev  int    `json:"rev"`
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
	Href string `json:"href"`
}

// BoardBadLineView is one preserved malformed/unknown-type line returned to
// clients; the file content still keeps the original raw bytes.
type BoardBadLineView struct {
	Line  int    `json:"line"`
	Index int    `json:"index,omitempty"`
	Raw   string `json:"raw"`
	Error string `json:"error"`
	Kind  string `json:"kind,omitempty"`
}

// BoardReadResult is the shared shape of board_read / GET project board.
type BoardReadResult struct {
	ProjectID string             `json:"projectId"`
	Path      string             `json:"path"`
	Nodes     []BoardNodeView    `json:"nodes"`
	BadLines  []BoardBadLineView `json:"badLines"`
	Href      string             `json:"href"`
}

// BoardChangedNode is one node created/updated/moved/deleted by board_edit.
type BoardChangedNode struct {
	ID   string `json:"id"`
	Rev  int    `json:"rev"`
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
	Href string `json:"href"`
}

// BoardEditResult is the shared shape of board_edit / POST project board ops.
type BoardEditResult struct {
	ProjectID string             `json:"projectId"`
	Path      string             `json:"path"`
	Changed   []BoardChangedNode `json:"changed"`
}

func registerBoardTools() {
	registerTool("board_read", "读取项目白板（.board.jsonl，按项目知识根相对路径）；返回合法节点（含 href）和原样保留的坏行。任意角色可读；文件不存在返回空节点。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string","description":"相对 projects/<id>/knowledge 的 .board.jsonl 路径"},
			"ids":{"type":"array","items":{"type":"string"},"description":"可选：只返回这些节点 id"}
		},"required":["projectId","path"],"additionalProperties":false}`, toolBoardRead)
	registerTool("board_edit", "编辑项目白板（.board.jsonl）：一批 ops 原子应用（rev 冲突返回 CONFLICT + details.actual）；文件不存在则新建。CoS/Leader 可写，Niuma 只读。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"path":{"type":"string","description":"相对 projects/<id>/knowledge 的 .board.jsonl 路径"},
			"ops":{"type":"array","items":{
				"type":"object","properties":{
					"op":{"type":"string","enum":["update","insert","move","delete"]},
					"id":{"type":"string"},
					"rev":{"type":"integer"},
					"after":{"type":"string"},
					"before":{"type":"string"},
					"type":{"type":"string","enum":["markdown","mermaid","image","link"]},
					"text":{"type":"string"},
					"url":{"type":"string"}
				},"required":["op"],"additionalProperties":false
			}}
		},"required":["projectId","path","ops"],"additionalProperties":false}`, toolBoardEdit)
}

func toolBoardRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string   `json:"projectId"`
		Path      string   `json:"path"`
		IDs       []string `json:"ids"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	return a.ReadBoardDocument(ctx, args.ProjectID, args.Path, args.IDs)
}

func toolBoardEdit(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string          `json:"projectId"`
		Path      string          `json:"path"`
		Ops       []whiteboard.Op `json:"ops"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	return a.EditBoardDocument(ctx, agentID, args.ProjectID, args.Path, args.Ops)
}

func (a *App) projectBoardStore() (*boards.Store, error) {
	store, ok := a.boards.(*boards.Store)
	if !ok || store == nil {
		return nil, shared.InternalErr("whiteboard store is not configured")
	}
	return store, nil
}

func boardDocHref(projectID, relPath string) string {
	return "/projects/" + projectID + "/docs/" + relPath
}

func boardNodeHref(projectID, relPath, id string) string {
	return boardDocHref(projectID, relPath) + "#" + id
}

func boardNodeView(n whiteboard.Node, projectID, relPath string) BoardNodeView {
	return BoardNodeView{
		ID: n.ID, Rev: n.Rev, Type: n.Type, Text: n.Text, URL: n.URL,
		Href: boardNodeHref(projectID, relPath, n.ID),
	}
}

func boardChangedNode(n whiteboard.Node, projectID, relPath string) BoardChangedNode {
	return BoardChangedNode{
		ID: n.ID, Rev: n.Rev, Type: n.Type, Text: n.Text, URL: n.URL,
		Href: boardNodeHref(projectID, relPath, n.ID),
	}
}

// safeBoardRelPath returns a user-visible project-relative path for error
// messages; absolute paths and traversal input are omitted.
func safeBoardRelPath(relPath string) string {
	rel := strings.TrimSpace(relPath)
	if rel == "" {
		return ""
	}
	slash := filepath.ToSlash(rel)
	if strings.HasPrefix(slash, "/") || strings.HasPrefix(slash, "\\") || filepath.IsAbs(rel) || strings.ContainsRune(slash, '\x00') {
		return ""
	}
	for _, segment := range strings.Split(strings.ReplaceAll(slash, "\\", "/"), "/") {
		if segment == ".." {
			return ""
		}
	}
	return slash
}

func boardBadPath(relPath, reason string) error {
	if rel := safeBoardRelPath(relPath); rel != "" {
		return shared.BadArg("invalid board path " + rel + ": " + reason)
	}
	return shared.BadArg("invalid board path: " + reason)
}

// boardPathErr maps storage path errors to stable app errors. Path-shape and
// filesystem errors never echo the Hub data-dir absolute path.
func boardPathErr(relPath string, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, boards.ErrBoardPathNotDir):
		return boardBadPath(relPath, "path component is not a directory")
	case errors.Is(err, boards.ErrBoardPathNotRegular):
		return boardBadPath(relPath, "path is not a regular file")
	case errors.Is(err, boards.ErrBoardIsDir):
		return boardBadPath(relPath, "path is a directory")
	case errors.Is(err, boards.ErrBoardPathEscape):
		return boardBadPath(relPath, "escapes project knowledge root")
	case errors.Is(err, boards.ErrBoardPathInvalid):
		return boardBadPath(relPath, "invalid path")
	}
	if _, ok := shared.AsError(err); ok {
		return err
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		reason := "filesystem error"
		if pe.Err != nil {
			reason = pe.Err.Error()
		}
		if rel := safeBoardRelPath(relPath); rel != "" {
			return internal(fmt.Errorf("project board file operation failed for %s: %s", rel, reason))
		}
		return internal(fmt.Errorf("project board file operation failed: %s", reason))
	}
	return internal(err)
}

// ReadBoardDocument is the shared read path for board_read and Boss HTTP. A
// missing file is an empty board (no file is created).
func (a *App) ReadBoardDocument(ctx context.Context, projectID, relPath string, ids []string) (BoardReadResult, error) {
	if _, err := a.requireProject(ctx, projectID); err != nil {
		return BoardReadResult{}, err
	}
	store, err := a.projectBoardStore()
	if err != nil {
		return BoardReadResult{}, err
	}
	file, err := store.ReadProjectBoard(ctx, projectID, relPath)
	if err != nil {
		return BoardReadResult{}, boardPathErr(relPath, err)
	}
	var want map[string]bool
	if len(ids) > 0 {
		want = make(map[string]bool, len(ids))
		for _, id := range ids {
			want[id] = true
		}
	}
	result := BoardReadResult{
		ProjectID: projectID,
		Path:      file.Path,
		Nodes:     []BoardNodeView{},
		BadLines:  []BoardBadLineView{},
		Href:      boardDocHref(projectID, file.Path),
	}
	for _, n := range file.Nodes() {
		if want != nil && !want[n.ID] {
			continue
		}
		result.Nodes = append(result.Nodes, boardNodeView(n, projectID, file.Path))
	}
	for _, b := range file.BadLines() {
		result.BadLines = append(result.BadLines, BoardBadLineView{
			Line: b.Line, Index: b.Index, Raw: b.Raw, Error: b.Reason, Kind: b.Kind,
		})
	}
	return result, nil
}

// EditBoardDocument is the shared write path for board_edit and Boss HTTP.
// It validates permissions, applies all ops atomically through the storage
// lock, and after a successful write emits audit/FTS/git/SSE/CoS-notice side
// effects. Any failure returns before side effects or file creation.
func (a *App) EditBoardDocument(ctx context.Context, actorID, projectID, relPath string, ops []whiteboard.Op) (BoardEditResult, error) {
	if len(ops) == 0 {
		return BoardEditResult{}, shared.BadArg("ops is required")
	}
	if actorID != shared.BossMemberID {
		agent, err := loadAgent(ctx, a, actorID)
		if err != nil {
			return BoardEditResult{}, err
		}
		switch agent.Role {
		case shared.RoleCoS, shared.RoleLeader:
		default:
			if agent.Role == shared.RoleNiuma {
				return BoardEditResult{}, shared.Forbidden("niuma is read-only on project whiteboards")
			}
			return BoardEditResult{}, shared.Forbidden("only the cos and leaders can edit project whiteboards")
		}
	}
	if _, err := a.requireProject(ctx, projectID); err != nil {
		return BoardEditResult{}, err
	}
	store, err := a.projectBoardStore()
	if err != nil {
		return BoardEditResult{}, err
	}
	var cleanPath string
	var changed []BoardChangedNode
	// Run the post-write side effects inside the storage post-apply callback
	// (still holding the per-file lock), so for concurrent writes to the same
	// board the FTS row, audit rows, SSE events and Boss notices are committed
	// in the same order as the file writes and cannot overwrite newer state.
	_, err = store.ApplyProjectBoardOpsWithPostApply(ctx, projectID, relPath, ops, func(snap boards.ProjectBoardApplyResult) {
		cleanPath, changed = a.commitBoardEdit(ctx, actorID, projectID, snap, ops)
	})
	if err != nil {
		return BoardEditResult{}, boardPathErr(relPath, err)
	}
	if changed == nil {
		changed = []BoardChangedNode{}
	}
	return BoardEditResult{ProjectID: projectID, Path: cleanPath, Changed: changed}, nil
}

// commitBoardEdit emits the post-write side effects for one successful locked
// board apply. It is invoked from the storage layer while the board's
// per-file lock is held, so concurrent writes commit these effects serially in
// commit order (and FTS sync reflects snap.After, never an older snapshot).
func (a *App) commitBoardEdit(ctx context.Context, actorID, projectID string, snap boards.ProjectBoardApplyResult, ops []whiteboard.Op) (string, []BoardChangedNode) {
	cleanPath := snap.Before.Path
	action := "edit"
	if snap.Created {
		action = "create"
	}
	changed, changedIDs := boardDiffChanged(snap.Before.Document, snap.After, projectID, cleanPath, ops)
	if changed == nil {
		changed = []BoardChangedNode{}
	}
	if changedIDs == nil {
		changedIDs = []string{}
	}

	opNames := make([]string, 0, len(ops))
	for _, op := range ops {
		opNames = append(opNames, op.Op)
	}
	a.audit(ctx, a.store, actorID, "board.edit", projectID+":"+cleanPath, map[string]any{
		"projectId": projectID, "path": cleanPath, "action": action,
		"ops": opNames, "changedIds": changedIDs,
	})
	a.syncBoardSearchIndex(ctx, projectID, cleanPath, snap.After)
	a.gitTrigger("board-edit", projectID+":"+cleanPath)
	a.publish("board.updated", map[string]any{
		"projectId":  projectID,
		"path":       cleanPath,
		"changed":    changed,
		"changedIds": changedIDs,
		"action":     action,
		"actorId":    actorID,
		"href":       boardDocHref(projectID, cleanPath),
	})
	if actorID == shared.BossMemberID {
		a.notifyBoardChangedToCoS(ctx, projectID, cleanPath, changed)
	}
	return cleanPath, changed
}

func boardDiffChanged(before, after *whiteboard.Document, projectID, relPath string, ops []whiteboard.Op) ([]BoardChangedNode, []string) {
	beforeNodes := map[string]bool{}
	beforeDoc := whiteboard.ParseBoard(nil)
	if before != nil {
		beforeDoc = before
		for _, n := range before.Nodes() {
			beforeNodes[n.ID] = true
		}
	}
	afterDoc := whiteboard.ParseBoard(nil)
	if after != nil {
		afterDoc = after
	}
	ordered := make([]string, 0, len(ops))
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ordered = append(ordered, id)
		}
	}
	for _, op := range ops {
		if op.Op == "insert" {
			continue
		}
		add(op.ID)
	}
	for _, n := range afterDoc.Nodes() {
		if !beforeNodes[n.ID] {
			add(n.ID)
		}
	}
	changed := make([]BoardChangedNode, 0, len(ordered))
	ids := make([]string, 0, len(ordered))
	for _, id := range ordered {
		n, ok := afterDoc.NodeByID(id)
		if !ok {
			n, ok = beforeDoc.NodeByID(id)
		}
		if !ok {
			continue
		}
		changed = append(changed, boardChangedNode(n, projectID, relPath))
		ids = append(ids, id)
	}
	return changed, ids
}

func (a *App) syncBoardSearchIndex(ctx context.Context, projectID, relPath string, doc *whiteboard.Document) {
	if a.store == nil {
		return
	}
	if doc == nil || len(doc.Nodes()) == 0 {
		if err := a.store.KBIndexDelete(ctx, projectID, relPath); err != nil {
			a.log.Warn("kb fts incremental delete failed", "path", relPath, "error", err)
		}
		return
	}
	if err := a.store.KBIndexUpsert(ctx, projectID, relPath, whiteboard.ExtractText(doc)); err != nil {
		a.log.Warn("kb fts incremental upsert failed", "path", relPath, "error", err)
	}
}

func isProjectBoardPath(relPath string) bool {
	return strings.HasSuffix(relPath, boards.ProjectBoardSuffix)
}

func boardSearchText(raw []byte) (string, bool) {
	doc := whiteboard.ParseBoard(raw)
	if len(doc.Nodes()) == 0 {
		return "", false
	}
	return whiteboard.ExtractText(doc), true
}

// knowledgeSearchText extracts indexable text for one project knowledge file:
// board files contribute only node text (never JSON keys/ids/bad lines);
// ordinary markdown remains raw content; other extensions are not indexed.
func knowledgeSearchText(relPath string, raw []byte) (string, bool) {
	if isProjectBoardPath(relPath) {
		return boardSearchText(raw)
	}
	if !isKnowledgeMarkdownPath(relPath) {
		return "", false
	}
	return string(raw), true
}

// notifyBoardChangedToCoS inserts the system notice shown to the CoS after a
// Boss board write. Tool writes never call this; only actor=boss.
func (a *App) notifyBoardChangedToCoS(ctx context.Context, projectID, relPath string, changed []BoardChangedNode) {
	cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil || !found || strings.TrimSpace(cos.ID) == "" {
		return
	}
	title := boardChangedTitle(changed, relPath)
	message := fmt.Sprintf("Boss 改了 %s 的『%s』", path.Base(relPath), title)
	nodeID := ""
	if len(changed) > 0 {
		nodeID = changed[0].ID
	}
	payload, err := json.Marshal(map[string]any{
		"message": message, "projectId": projectID, "path": relPath, "nodeId": nodeID,
	})
	if err != nil {
		return
	}
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   cos.ID,
		Kind:      "work.changed",
		Payload:   payload,
		Priority:  0,
		Status:    shared.NoticePending,
		CreatedAt: nowString(),
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("board change notice insert failed", "error", err)
		return
	}
	if a.dispatcher != nil {
		a.dispatcher.enqueueNotices(cos.ID)
	}
}

func boardChangedTitle(changed []BoardChangedNode, relPath string) string {
	for _, n := range changed {
		text := n.Text
		if strings.TrimSpace(text) == "" {
			text = n.URL
		}
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
			if line == "" {
				continue
			}
			runes := []rune(line)
			if len(runes) > 40 {
				return string(runes[:39]) + "…"
			}
			return line
		}
	}
	if base := path.Base(relPath); base != "" && base != "." {
		return base
	}
	return "白板"
}
