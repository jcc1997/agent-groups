package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
	"agent-groups/internal/domain/work"
)

// defaultPageID is the implicit whiteboard page when the tool omits pageId.
const defaultPageID = "main"

// validatePageID rejects malformed page ids with BAD_ARG (D3 §4; X4 fix).
func validatePageID(pageID string) *shared.Error {
	if pageID != "" && !whiteboard.ValidPageID(pageID) {
		return shared.BadArg("invalid pageId (want [a-z0-9][a-z0-9_-]{0,63})")
	}
	return nil
}

func registerBoardTools() {
	registerTool("board_read", "读取需求白板（页/块 + 失效引用警告）。", `{
		"type":"object","properties":{"requirementId":{"type":"string"}},"required":["requirementId"],"additionalProperties":false}`, toolBoardRead)
	registerTool("block_read", "读取一个白板块（blockId 省略时列出该页全部块）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string"},
			"blockId":{"type":"string"}
		},"required":["requirementId"],"additionalProperties":false}`, toolBlockRead)
	registerTool("block_insert", "在白板页中插入一块（afterBlockId 为空时追加到末尾）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string","description":"默认 main"},
			"afterBlockId":{"type":"string"},
			"text":{"type":"string"}
		},"required":["requirementId","text"],"additionalProperties":false}`, toolBlockInsert)
	registerTool("block_patch", "修改白板块内容（块 id 不变）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string"},
			"blockId":{"type":"string"},
			"text":{"type":"string"}
		},"required":["requirementId","blockId","text"],"additionalProperties":false}`, toolBlockPatch)
	registerTool("block_move", "移动白板块（可在页内或跨页移动）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string"},
			"blockId":{"type":"string"},
			"targetPageId":{"type":"string"},
			"afterBlockId":{"type":"string"}
		},"required":["requirementId","blockId"],"additionalProperties":false}`, toolBlockMove)
	registerTool("block_delete", "删除白板块；若有跨页引用指向它则拒绝。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string"},
			"blockId":{"type":"string"}
		},"required":["requirementId","blockId"],"additionalProperties":false}`, toolBlockDelete)
	registerTool("page_create", "创建白板页。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"title":{"type":"string"},
			"pageId":{"type":"string","description":"可选；默认由标题生成"}
		},"required":["requirementId","title"],"additionalProperties":false}`, toolPageCreate)
	registerTool("page_update", "重命名白板页标题（pageId 不变）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string"},
			"title":{"type":"string"}
		},"required":["requirementId","pageId","title"],"additionalProperties":false}`, toolPageUpdate)
	registerTool("page_delete", "删除白板页；若有跨页引用指向该页则拒绝。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"pageId":{"type":"string"}
		},"required":["requirementId","pageId"],"additionalProperties":false}`, toolPageDelete)
}

// BoardRead returns the whole requirement board (agent tool).
func (a *App) BoardRead(ctx context.Context, agentID, requirementID string) (shared.Board, error) {
	req, _, err := a.boardRequirement(ctx, agentID, requirementID)
	if err != nil {
		return shared.Board{}, err
	}
	return a.readBoard(ctx, req)
}

func (a *App) readBoard(ctx context.Context, req shared.Requirement) (shared.Board, error) {
	if a.boards == nil {
		return shared.Board{}, shared.InternalErr("whiteboard store is not configured")
	}
	pages, err := a.boards.ListPages(ctx, req.ProjectID, req.ID)
	if err != nil {
		return shared.Board{}, internal(err)
	}
	if pages == nil {
		pages = []shared.BoardPage{}
	}
	return shared.Board{
		RequirementID: req.ID,
		ReadOnly:      work.RequirementClosed(req.Status),
		Pages:         pages,
		Warnings:      boardWarnings(pages),
	}, nil
}

// BossBoard implements GET /api/v1/boards/{requirementId} (boss read-only view).
func (a *App) BossBoard(ctx context.Context, requirementID string) (shared.Board, error) {
	req, found, err := a.store.GetRequirement(ctx, requirementID)
	if err != nil {
		return shared.Board{}, internal(err)
	}
	if !found {
		return shared.Board{}, mapNotFound("requirement not found")
	}
	board, berr := a.readBoard(ctx, req)
	if berr != nil {
		return shared.Board{}, berr
	}
	board.ReadOnly = true // boss UI renders the board read-only in M4
	return board, nil
}

// boardRequirement loads + authorizes the requirement for an agent.
func (a *App) boardRequirement(ctx context.Context, agentID, requirementID string) (shared.Requirement, shared.Agent, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return shared.Requirement{}, shared.Agent{}, err
	}
	req, found, err := a.store.GetRequirement(ctx, strings.TrimSpace(requirementID))
	if err != nil {
		return shared.Requirement{}, shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Requirement{}, shared.Agent{}, shared.NotFound("requirement not found")
	}
	if aerr := boardAccessAllowed(agent, req); aerr != nil {
		return shared.Requirement{}, shared.Agent{}, aerr
	}
	return req, agent, nil
}

// boardAccessAllowed applies the whiteboard permission rule: the secretary has
// boss-level project/requirement access (D3 §13.6); otherwise an owned
// requirement is limited to its leader (and that leader's niuma).
func boardAccessAllowed(agent shared.Agent, req shared.Requirement) *shared.Error {
	if agent.Role == shared.RoleSecretary {
		return nil
	}
	if req.OwnerAgentID == "" {
		return nil
	}
	allowed := agent.Role == shared.RoleLeader && agent.ID == req.OwnerAgentID
	if !allowed && agent.Role == shared.RoleNiuma {
		allowed = agent.LeaderID == req.OwnerAgentID
	}
	if !allowed {
		return shared.Forbidden("agent does not belong to this requirement's leader")
	}
	return nil
}

// ensureBoardWritable rejects mutations on closed requirements (D1: 需求关闭后只读).
func ensureBoardWritable(req shared.Requirement) *shared.Error {
	if work.RequirementClosed(req.Status) {
		return shared.Conflict("requirement is closed; whiteboard is read-only")
	}
	return nil
}

func boardWarnings(pages []shared.BoardPage) []shared.BoardWarning {
	warnings := []shared.BoardWarning{}
	pageIndex := map[string]map[string]bool{}
	for _, page := range pages {
		ids := map[string]bool{}
		for _, b := range page.Blocks {
			ids[b.ID] = true
		}
		pageIndex[page.ID] = ids
	}
	for _, page := range pages {
		for _, block := range page.Blocks {
			for _, ref := range whiteboard.RefsIn(block.Text) {
				target, ok := pageIndex[ref.PageID]
				if !ok {
					warnings = append(warnings, shared.BoardWarning{
						Kind: "missingPage", PageID: page.ID, BlockID: block.ID,
						TargetPageID: ref.PageID, TargetBlockID: ref.BlockID,
						Message: "引用的白板页不存在",
					})
					continue
				}
				if !target[ref.BlockID] {
					warnings = append(warnings, shared.BoardWarning{
						Kind: "missingBlock", PageID: page.ID, BlockID: block.ID,
						TargetPageID: ref.PageID, TargetBlockID: ref.BlockID,
						Message: "引用的白板块不存在",
					})
				}
			}
		}
	}
	return warnings
}

func (a *App) loadPage(ctx context.Context, req shared.Requirement, pageID string, create bool) (shared.BoardPage, *shared.Error) {
	page, found, err := a.boards.ReadPage(ctx, req.ProjectID, req.ID, pageID)
	if err != nil {
		return shared.BoardPage{}, internal(err)
	}
	if found {
		return page, nil
	}
	if !create {
		return shared.BoardPage{}, shared.NotFound("whiteboard page not found: " + pageID)
	}
	return shared.BoardPage{ID: pageID, Title: pageID, Blocks: []shared.BoardBlock{}}, nil
}

func blockIndex(page shared.BoardPage, blockID string) int {
	for i, b := range page.Blocks {
		if b.ID == blockID {
			return i
		}
	}
	return -1
}

func insertAfter(blocks []shared.BoardBlock, afterBlockID string, block shared.BoardBlock) []shared.BoardBlock {
	pos := len(blocks)
	if afterBlockID != "" {
		if idx := blockIndex(shared.BoardPage{Blocks: blocks}, afterBlockID); idx >= 0 {
			pos = idx + 1
		}
	}
	out := make([]shared.BoardBlock, 0, len(blocks)+1)
	out = append(out, blocks[:pos]...)
	out = append(out, block)
	out = append(out, blocks[pos:]...)
	return out
}

func reindex(blocks []shared.BoardBlock) {
	for i := range blocks {
		blocks[i].Index = i
	}
}

// ----- tools -----

func toolBoardRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	return a.BoardRead(ctx, agentID, args.RequirementID)
}

func toolBlockRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
		BlockID       string `json:"blockId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	pageID := firstNonEmpty(args.PageID, defaultPageID)
	page, perr := a.loadPage(ctx, req, pageID, false)
	if perr != nil {
		return nil, perr
	}
	if args.BlockID == "" {
		return map[string]any{"pageId": page.ID, "title": page.Title, "blocks": page.Blocks}, nil
	}
	idx := blockIndex(page, args.BlockID)
	if idx < 0 {
		return nil, shared.NotFound("block not found: " + args.BlockID)
	}
	return map[string]any{"pageId": page.ID, "block": page.Blocks[idx]}, nil
}

func toolBlockInsert(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
		AfterBlockID  string `json:"afterBlockId"`
		Text          string `json:"text"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Text) == "" {
		return nil, shared.BadArg("text is required")
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	pageID := firstNonEmpty(args.PageID, defaultPageID)
	page, perr := a.loadPage(ctx, req, pageID, true)
	if perr != nil {
		return nil, perr
	}
	block := shared.BoardBlock{ID: whiteboard.NewBlockID(), Text: strings.TrimSpace(args.Text)}
	page.Blocks = insertAfter(page.Blocks, args.AfterBlockID, block)
	reindex(page.Blocks)
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, page); err != nil {
		return nil, internal(err)
	}
	block = page.Blocks[blockIndex(page, block.ID)]
	a.audit(ctx, a.store, agentID, "board.block_insert", req.ID, map[string]any{"pageId": page.ID, "blockId": block.ID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"pageId": page.ID, "block": block}, nil
}

func toolBlockPatch(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
		BlockID       string `json:"blockId"`
		Text          string `json:"text"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	page, perr := a.loadPage(ctx, req, firstNonEmpty(args.PageID, defaultPageID), false)
	if perr != nil {
		return nil, perr
	}
	idx := blockIndex(page, args.BlockID)
	if idx < 0 {
		return nil, shared.NotFound("block not found: " + args.BlockID)
	}
	page.Blocks[idx].Text = strings.TrimSpace(args.Text)
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, page); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "board.block_patch", req.ID, map[string]any{"pageId": page.ID, "blockId": args.BlockID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"pageId": page.ID, "block": page.Blocks[idx]}, nil
}

func toolBlockMove(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
		BlockID       string `json:"blockId"`
		TargetPageID  string `json:"targetPageId"`
		AfterBlockID  string `json:"afterBlockId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	if verr := validatePageID(args.TargetPageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	sourcePageID := firstNonEmpty(args.PageID, defaultPageID)
	targetPageID := firstNonEmpty(args.TargetPageID, sourcePageID)
	source, perr := a.loadPage(ctx, req, sourcePageID, false)
	if perr != nil {
		return nil, perr
	}
	idx := blockIndex(source, args.BlockID)
	if idx < 0 {
		return nil, shared.NotFound("block not found: " + args.BlockID)
	}
	block := source.Blocks[idx]
	if sourcePageID == targetPageID {
		source.Blocks = append(source.Blocks[:idx], source.Blocks[idx+1:]...)
		source.Blocks = insertAfter(source.Blocks, args.AfterBlockID, block)
		reindex(source.Blocks)
		if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, source); err != nil {
			return nil, internal(err)
		}
		return map[string]any{"pageId": source.ID, "block": block}, nil
	}
	target, perr := a.loadPage(ctx, req, targetPageID, false)
	if perr != nil {
		return nil, perr
	}
	// Reference validation: moving a referenced block to another page would
	// invalidate other pages' ((pageId#blockId)) references (X8).
	if pages, lerr := a.boards.ListPages(ctx, req.ProjectID, req.ID); lerr == nil {
		if refs := refsToTarget(pages, sourcePageID, block.ID); len(refs) > 0 {
			return nil, shared.Conflict("block is referenced by other pages; update the references before moving it across pages").
				WithHint(refsHint(refs))
		}
	}
	sourceOriginal := source
	targetOriginal := target
	source.Blocks = append(source.Blocks[:idx], source.Blocks[idx+1:]...)
	reindex(source.Blocks)
	target.Blocks = insertAfter(target.Blocks, args.AfterBlockID, block)
	reindex(target.Blocks)
	// Two-file update with rollback: if the second write fails, restore the
	// first file so the move is not half-applied (filesystem has no txn; X8).
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, target); err != nil {
		return nil, internal(err)
	}
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, source); err != nil {
		_ = a.boards.WritePage(ctx, req.ProjectID, req.ID, targetOriginal)
		_ = sourceOriginal
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "board.block_move", req.ID, map[string]any{"from": sourcePageID, "to": targetPageID, "blockId": block.ID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"pageId": target.ID, "block": block}, nil
}

func toolBlockDelete(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
		BlockID       string `json:"blockId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	pageID := firstNonEmpty(args.PageID, defaultPageID)
	pages, lerr := a.boards.ListPages(ctx, req.ProjectID, req.ID)
	if lerr != nil {
		return nil, internal(lerr)
	}
	if refs := refsToTarget(pages, pageID, args.BlockID); len(refs) > 0 {
		return nil, shared.Conflict("block is referenced by other pages; remove the references first").
			WithHint(refsHint(refs))
	}
	page, perr := a.loadPage(ctx, req, pageID, false)
	if perr != nil {
		return nil, perr
	}
	idx := blockIndex(page, args.BlockID)
	if idx < 0 {
		return nil, shared.NotFound("block not found: " + args.BlockID)
	}
	page.Blocks = append(page.Blocks[:idx], page.Blocks[idx+1:]...)
	reindex(page.Blocks)
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, page); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "board.block_delete", req.ID, map[string]any{"pageId": page.ID, "blockId": args.BlockID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"deleted": args.BlockID, "pageId": page.ID}, nil
}

func toolPageCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		Title         string `json:"title"`
		PageID        string `json:"pageId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Title) == "" {
		return nil, shared.BadArg("title is required")
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	pageID := strings.TrimSpace(args.PageID)
	if pageID == "" {
		pageID = whiteboard.NewPageID(args.Title)
	}
	if !whiteboard.ValidPageID(pageID) {
		return nil, shared.BadArg("invalid pageId")
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	if _, found, err := a.boards.ReadPage(ctx, req.ProjectID, req.ID, pageID); err != nil {
		return nil, internal(err)
	} else if found {
		return nil, shared.Conflict("page already exists: " + pageID)
	}
	page := shared.BoardPage{ID: pageID, Title: strings.TrimSpace(args.Title), Blocks: []shared.BoardBlock{}}
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, page); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "board.page_create", req.ID, map[string]any{"pageId": pageID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"pageId": page.ID, "title": page.Title}, nil
}

func toolPageUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
		Title         string `json:"title"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.Title) == "" {
		return nil, shared.BadArg("title is required")
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	page, perr := a.loadPage(ctx, req, args.PageID, false)
	if perr != nil {
		return nil, perr
	}
	page.Title = strings.TrimSpace(args.Title)
	if err := a.boards.WritePage(ctx, req.ProjectID, req.ID, page); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "board.page_update", req.ID, map[string]any{"pageId": page.ID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"pageId": page.ID, "title": page.Title}, nil
}

func toolPageDelete(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		PageID        string `json:"pageId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if verr := validatePageID(args.PageID); verr != nil {
		return nil, verr
	}
	req, _, err := a.boardRequirement(ctx, agentID, args.RequirementID)
	if err != nil {
		return nil, err
	}
	if werr := ensureBoardWritable(req); werr != nil {
		return nil, werr
	}
	a.boardMu.Lock()
	defer a.boardMu.Unlock()
	pages, lerr := a.boards.ListPages(ctx, req.ProjectID, req.ID)
	if lerr != nil {
		return nil, internal(lerr)
	}
	if refs := refsToPage(pages, args.PageID); len(refs) > 0 {
		return nil, shared.Conflict("page is referenced by other pages; remove the references first").
			WithHint(refsHint(refs))
	}
	if _, found, err := a.boards.ReadPage(ctx, req.ProjectID, req.ID, args.PageID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, shared.NotFound("whiteboard page not found: " + args.PageID)
	}
	if err := a.boards.DeletePage(ctx, req.ProjectID, req.ID, args.PageID); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "board.page_delete", req.ID, map[string]any{"pageId": args.PageID})
	a.gitTrigger("board-write", req.ID)
	return map[string]any{"deleted": args.PageID}, nil
}

func refsToTarget(pages []shared.BoardPage, pageID, blockID string) []string {
	out := []string{}
	for _, page := range pages {
		for _, block := range page.Blocks {
			for _, ref := range whiteboard.RefsIn(block.Text) {
				if ref.PageID == pageID && ref.BlockID == blockID {
					out = append(out, page.ID+"/"+block.ID)
				}
			}
		}
	}
	return out
}

func refsToPage(pages []shared.BoardPage, pageID string) []string {
	out := []string{}
	for _, page := range pages {
		for _, block := range page.Blocks {
			for _, ref := range whiteboard.RefsIn(block.Text) {
				if ref.PageID == pageID {
					out = append(out, page.ID+"/"+block.ID)
				}
			}
		}
	}
	return out
}

func refsHint(refs []string) string {
	return "referenced by: " + strings.Join(refs, ", ")
}
