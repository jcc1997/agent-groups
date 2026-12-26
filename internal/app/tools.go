package app

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// ToolSpec is one MCP tool declaration (D3 §1.5 tools/list).
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type toolHandler func(ctx context.Context, a *App, agentID string, args json.RawMessage) (any, error)

type toolDef struct {
	spec    ToolSpec
	handler toolHandler
}

var toolRegistry = map[string]toolDef{}

func registerTool(name, description, schema string, h toolHandler) {
	toolRegistry[name] = toolDef{
		spec:    ToolSpec{Name: name, Description: description, InputSchema: json.RawMessage(schema)},
		handler: h,
	}
}

func init() {
	registerTool("whoami", "返回当前 agent 的身份、角色、当前房间、当前房间成员（currentRoomMembers）与 boss 直聊房间 id。", `{"type":"object","properties":{},"additionalProperties":false}`,
		toolWhoAmI)
	registerTool("room_read", "读取房间（或线程）消息，返回消息列表与 latestSeq。默认返回未读消息并推进已读位置（看过就算已读）；显式 afterSeq 为历史回看不回退已读位置；带 thread（或兼容 threadRootId，根或回复 id）只读该 thread 的根与回复并记录 thread 读位置。room 沿用 roomId 别名。", `{
		"type":"object",
		"properties":{
			"room":{"type":"string","description":"房间 id；省略时用当前直聊房间（兼容 roomId）"},
			"thread":{"type":"string","description":"线程根或回复消息 id（可选；兼容 threadRootId）"},
			"roomId":{"type":"string","description":"兼容旧参数名（room 优先）"},
			"threadRootId":{"type":"string","description":"兼容旧参数名（thread 优先）"},
			"afterSeq":{"type":"integer","minimum":0,"description":"只返回 seq 大于该值的消息"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"分页大小，默认 10"}
		},
		"additionalProperties":false}`, toolRoomRead)
	registerTool("room_say", "在房间发言；支持一次多条消息与卡片 kind（text|notice|approval_request，cos 可单条 kind=decision）。每条消息的内容用 content 数组：文字是字符串，卡片是带 type 的对象（image|link|request|decision）；不再使用 text 字段。text 消息的 data.ref 可带知识库文档/文件引用卡片（项目白板 .board.jsonl 走 knowledge 引用；服务端校验目标存在与读权限并规范化，只存引用）；发送成功后 Leader 的 site=房间（CoS 固定 CoS Chat，Niuma 固定团队房间）；mentions 仅由 boss/cos 触发强制召回 Leader。reply_to 回复消息并进入其 thread（兼容 threadRootId）；interrupt 仅 CoS 在 Leader 房或 Leader 在团队房可用，整批消息打标并强制召回对方。", `{
		"type":"object",
		"properties":{
			"roomId":{"type":"string","description":"房间 id；省略时用当前 site 房间"},
			"reply_to":{"type":"string","description":"回复哪条消息 id（根或 thread 内的回复均可，整批生效）；优先于旧 threadRootId"},
			"threadRootId":{"type":"string","description":"兼容旧参数名（reply_to 优先，整批生效）"},
			"interrupt":{"type":"boolean","description":"立刻打断对方（仅 CoS 在 Leader 房、Leader 在团队房可用；整批消息生效）"},
			"mentions":{"type":"array","items":{"type":"string"},"description":"要强制召回进本房间的 Leader agentId 列表（仅 boss/cos 的 mention 生效；CoS/Niuma 固定 site，非成员忽略）"},
			"messages":{"type":"array","minItems":1,"maxItems":10,"items":{
				"type":"object",
				"properties":{
					"kind":{"type":"string","enum":["text","notice","approval_request","decision"]},
					"content":{"type":"array","description":"消息内容数组：文字为字符串；卡片为对象 {type:image|link|request|decision,...}","items":{"type":["string","object"]}},
					"data":{"type":"object","description":"卡片载荷；approval_request 需要 action（可选 summary/risk/options）；decision 需要 refMessageId/decision；text 可带 ref={type:knowledge|file,...} 引用知识库文档（含项目 .board.jsonl 白板）或附件（服务端校验存在与权限并规范化）"},
					"reply_to":{"type":"string","description":"兼容逐条 reply_to（reply_to 优先于 threadRootId）"},
					"threadRootId":{"type":"string","description":"兼容旧逐条参数名"}
				},
				"required":["content"],
				"additionalProperties":false}},
			"clientRequestId":{"type":"string","description":"幂等键：整批消息共用，重放返回同一批结果"}
		},
		"required":["messages"],
		"additionalProperties":false}`, toolRoomSay)
	registerTool("no_reply", "显式声明本回合无需回复（只对本回合生效）。", `{
		"type":"object",
		"properties":{"reason":{"type":"string","description":"无需回复的原因"}},
		"additionalProperties":false}`, toolNoReply)
	registerTool("notice_list", "查看当前 notice：有未读的房间（按等待最久的在前，含未读条数与最新一条纯文字摘要）和系统通知（一句话）。看到即视为已通知；拉取会推进房间 notified_seq 并把系统通知标为已送达（未读仍以 room_read 为准）。status/limit 兼容保留但不再使用。", `{
		"type":"object",
		"properties":{
			"status":{"type":"string","enum":["pending","delivered"],"description":"兼容保留，忽略"},
			"limit":{"type":"integer","minimum":1,"maximum":200,"description":"兼容保留，忽略"}
		},
		"additionalProperties":false}`, toolNoticeList)
	registerTool("acceptance_submit", "提交验收：在 leader 房间对话流发验收卡（leader 专用；cos 不建验收，可用 room_say kind=decision 代 boss 裁决，由负责 leader 提交）。一张卡可关联多个 issue（issueIds，兼容单 issueId）。", `{
		"type":"object",
		"properties":{
			"issueId":{"type":"string","description":"主 issue（兼容单 issue；与 issueIds 二选一）"},
			"issueIds":{"type":"array","items":{"type":"string"},"description":"关联的多个 issue（n:1；首项为主 issue，须同项目）"},
			"branch":{"type":"string","description":"任务分支（记录证据）"},
			"summary":{"type":"string","description":"做了什么（一句话）"},
			"howVerified":{"type":"string","description":"怎么验证的"},
			"evidence":{"type":"array","items":{"type":"string"},"description":"证据列表，如 commit:abc123 / cmd:go test ./..."},
			"knownLimits":{"type":"string","description":"已知限制"}
		},
		"required":["summary"],
		"additionalProperties":false}`, toolAcceptanceSubmit)
	registerTool("acceptance_withdraw", "撤回自己提交的待验收卡（仅提交该验收的 leader；房间关闭、 issue 回到可继续状态，卡状态 withdrawn；写 acceptance.withdraw 审计）。", `{
		"type":"object",
		"properties":{"acceptanceId":{"type":"string","description":"验收卡 / acceptance id（acceptance_submit 返回的 acceptanceId）"}},
		"required":["acceptanceId"],
		"additionalProperties":false}`, toolAcceptanceWithdraw)
	registerTool("acceptance_supersede", "把待验收卡标记为已被替代（仅 cos；boss 走 HTTP POST /api/v1/acceptances/{id}/supersede；必填 reason，可选 supersededBy 新 issue id；写 acceptance.supersede 审计）。", `{
		"type":"object",
		"properties":{
			"acceptanceId":{"type":"string","description":"验收卡 / acceptance id"},
			"reason":{"type":"string","description":"替代原因（必填）"},
			"supersededBy":{"type":"string","description":"替代 issue id（可选，须同项目）"}
		},
		"required":["acceptanceId","reason"],
		"additionalProperties":false}`, toolAcceptanceSupersede)
	registerWorkTools()
	registerPageRouterTools()
	registerBoardTools()
	registerKnowledgeTools()
	registerMeetingTools()
	registerWorkerTools()
	registerSkillTools()
	registerRoomEnterTool()
	registerRoomMembersTool()
	// B3 implements these in agent_tools_m7.go / settings_tools_m7.go and
	// removes app/m7_tools_stub.go. Reserved here so the final tool surface is
	// 65 (52 - 4 memory + 6 knowledge + 2 meeting + 7 agent_* + 2 settings_*).
	registerAgentAdminTools()
	registerSettingsTools()
	registerNodeTools()
}

// ToolSpecs returns the MCP tools in a stable order (D3 §1.5 tools/list).
func (a *App) ToolSpecs() []ToolSpec {
	order := []string{"whoami", "room_read", "room_say", "no_reply", "notice_list", "acceptance_submit", "acceptance_withdraw", "acceptance_supersede"}
	seen := map[string]bool{}
	out := make([]ToolSpec, 0, len(toolRegistry))
	for _, name := range order {
		if def, ok := toolRegistry[name]; ok {
			out = append(out, def.spec)
			seen[name] = true
		}
	}
	for name, def := range toolRegistry {
		if !seen[name] {
			out = append(out, def.spec)
		}
	}
	return out
}

// Defaults from D3 §1.6.
const (
	defaultMCPToolTimeout = 30 * time.Second
	defaultMCPQPS         = 10
)

// CallTool executes one MCP tool call for the authenticated agent (D3 §1.5).
// It enforces the per-agent QPS limit (D3 §1.6) and the sync-tool timeout.
func (a *App) CallTool(ctx context.Context, agentID, name string, args json.RawMessage) (any, error) {
	def, ok := toolRegistry[name]
	if !ok {
		return nil, shared.NewError(shared.CodeToolNotFound, "unknown tool: "+name)
	}
	if agentID == "" {
		return nil, shared.NewError(shared.CodeUnauthorized, "agent token is not bound to an agent")
	}
	if !a.allowToolCall(agentID) {
		return nil, shared.NewError(shared.CodeRateLimited, "tool call rate limit exceeded (per-agent QPS)").
			WithRetryable().WithHint("slow down and retry shortly")
	}
	timeout := a.mcpToolTimeout
	if timeout <= 0 {
		timeout = defaultMCPToolTimeout
	}
	toolCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	spanAttrs := map[string]any{"agent.id": agentID, "tool.name": name}
	toolCtx, span := a.startSpan(toolCtx, "tool.call", spanAttrs)
	data, err := def.handler(toolCtx, a, agentID, args)
	a.recordToolCall(agentID, name, args, started, err)
	endSpan(span, map[string]any{
		"status":      toolCallStatus(err),
		"error.code":  toolCallErrorCode(err),
		"duration_ms": time.Since(started).Milliseconds(),
	})
	if err != nil {
		if toolCtx.Err() != nil {
			return nil, shared.NewError(shared.CodeToolFailed,
				"tool "+name+" timed out after "+timeout.String()).WithRetryable().
				WithHint("narrow the request (pagination/range) and retry")
		}
		return nil, err
	}
	return a.limitToolResult(toolCtx, agentID, name, data), nil
}

func toolCallStatus(err error) string {
	if err != nil {
		return "error"
	}
	return "ok"
}

func toolCallErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if e, ok := shared.AsError(err); ok {
		return e.Code
	}
	return shared.CodeInternal
}

// recordToolCall keeps the turn-record tool summary + error counter (obs §4/§5).
func (a *App) recordToolCall(agentID, name string, args json.RawMessage, started time.Time, err error) {
	summary := toolCallSummary{
		Name:       name,
		Status:     "ok",
		DurationMs: time.Since(started).Milliseconds(),
		ArgsShort:  toolArgsSummary(args),
	}
	if err != nil {
		summary.Status = "error"
		summary.ErrorCode = shared.CodeInternal
		if e, ok := shared.AsError(err); ok {
			summary.ErrorCode = e.Code
		}
		a.countError()
	}
	a.noteToolCall(agentID, summary)
}

// allowToolCall implements the per-agent sliding-window QPS limit (D3 §1.6).
func (a *App) allowToolCall(agentID string) bool {
	limit := a.mcpQPS
	if limit <= 0 {
		limit = defaultMCPQPS
	}
	now := time.Now()
	a.rateMu.Lock()
	defer a.rateMu.Unlock()
	window := a.rateWindows[agentID]
	cut := now.Add(-time.Second)
	kept := window[:0]
	for _, ts := range window {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		a.rateWindows[agentID] = kept
		return false
	}
	a.rateWindows[agentID] = append(kept, now)
	return true
}

// ----- shared tool helpers -----

func loadAgent(ctx context.Context, a *App, agentID string) (shared.Agent, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	return agent, nil
}

func decodeArgs(raw json.RawMessage, dst any) *shared.Error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return shared.BadArg("invalid tool arguments: " + err.Error())
	}
	return nil
}

// rawArgKeys returns the top-level JSON object keys of tool arguments.
func rawArgKeys(raw json.RawMessage) map[string]bool {
	keys := map[string]bool{}
	var obj map[string]json.RawMessage
	if len(raw) > 0 && json.Unmarshal(raw, &obj) == nil {
		for k := range obj {
			keys[k] = true
		}
	}
	return keys
}

// rejectUnknownArgKeys rejects any top-level key that is not an exact JSON
// field of dst (case-sensitive: aliases like owner_agent_id / OWNERAGENTID are
// unknown and never silently dropped).
func rejectUnknownArgKeys(raw json.RawMessage, dst any) *shared.Error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		// Let decodeArgs report non-object/invalid JSON.
		return nil
	}
	typ := reflect.TypeOf(dst)
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	allowed := map[string]bool{}
	if typ.Kind() == reflect.Struct {
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if f.PkgPath != "" { // unexported
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name := strings.Split(tag, ",")[0]
			if name == "" {
				name = f.Name
			}
			if name != "" {
				allowed[name] = true
			}
		}
	}
	var unknown []string
	for k := range obj {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return shared.BadArg("unknown argument(s): " + strings.Join(unknown, ", "))
	}
	return nil
}

// decodeArgsStrict validates every top-level key against dst's JSON tags
// before decoding; unknown/alias keys fail with BAD_ARG.
func decodeArgsStrict(raw json.RawMessage, dst any) *shared.Error {
	if derr := rejectUnknownArgKeys(raw, dst); derr != nil {
		return derr
	}
	return decodeArgs(raw, dst)
}

// currentRoom resolves the room an agent is currently at (its site; M7). Falls
// back to the canonical home room / first joined room for legacy rows.
func (a *App) currentRoom(ctx context.Context, agent shared.Agent) (shared.Room, *shared.Error) {
	if roomID, _, ok, err := a.resolveSiteRoomID(ctx, a.store, agent.ID); err != nil {
		return shared.Room{}, internal(err)
	} else if ok {
		if room, found, rerr := a.store.GetRoom(ctx, roomID); rerr != nil {
			return shared.Room{}, internal(rerr)
		} else if found {
			return room, nil
		}
	}
	if agent.Role == shared.RoleLeader {
		if room, ok, err := a.store.LeaderRoomForAgent(ctx, agent.ID); err != nil {
			return shared.Room{}, internal(err)
		} else if ok {
			return room, nil
		}
	}
	if room, ok, err := a.teamRoomForAgent(ctx, agent.ID); err == nil && ok {
		return room, nil
	}
	if agent.Role == shared.RoleCoS {
		if room, ok, err := a.store.BossRoom(ctx); err == nil && ok {
			return room, nil
		}
	}
	list, err := a.store.ListRoomsByAgent(ctx, agent.ID)
	if err != nil {
		return shared.Room{}, internal(err)
	}
	if len(list) == 0 {
		return shared.Room{}, shared.NotFound("agent has no room")
	}
	return list[0], nil
}

func (a *App) resolveRoom(ctx context.Context, agent shared.Agent, roomID string) (shared.Room, *shared.Error) {
	if strings.TrimSpace(roomID) == "" {
		return a.currentRoom(ctx, agent)
	}
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Room{}, internal(err)
	}
	if !found {
		return shared.Room{}, shared.NotFound("room not found")
	}
	return room, nil
}

func (a *App) requireMember(ctx context.Context, roomID, agentID string) *shared.Error {
	if _, found, err := a.store.GetRoomMemberByAgent(ctx, roomID, agentID); err != nil {
		return internal(err)
	} else if !found {
		return shared.Forbidden("agent is not a member of this room")
	}
	return nil
}

// ----- whoami -----

func toolWhoAmI(ctx context.Context, a *App, agentID string, _ json.RawMessage) (any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	site, serr := a.CurrentSite(ctx, agentID)
	if serr != nil {
		return nil, serr
	}
	home, _, _ := a.homeRoom(ctx, a.store, agentID)
	rooms, _ := a.store.ListRoomsByAgent(ctx, agentID)
	roomList := make([]map[string]any, 0, len(rooms))
	for _, rr := range rooms {
		roomList = append(roomList, map[string]any{
			"id": rr.ID, "roomId": rr.ID, "kind": rr.Kind, "title": rr.Title, "status": rr.Status,
		})
	}
	currentRoomMembers, merr := a.roomMemberViews(ctx, site.CurrentRoomID)
	if merr != nil {
		return nil, merr
	}
	out := map[string]any{
		"agentId":            agent.ID,
		"role":               agent.Role,
		"displayName":        agent.Name,
		"leaderId":           agent.LeaderID,
		"currentRoomId":      site.CurrentRoomID,
		"currentRoom":        site.Room,
		"currentRoomMembers": currentRoomMembers,
		"homeRoomId":         home.ID,
		"roomId":             site.CurrentRoomID, // legacy alias for currentRoomId
		"rooms":              roomList,
		"runtime":            agent.Runtime,
		"model":              agent.Model,
		"status":             agent.Status,
	}
	if agent.Role != shared.RoleCoS {
		if sec, ok, _ := a.cosAgent(ctx); ok {
			out["cosId"] = sec.ID
		}
	}
	return out, nil
}

// ----- room_read -----

func toolRoomRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Room         string `json:"room"`
		Thread       string `json:"thread"`
		RoomID       string `json:"roomId"`
		ThreadRootID string `json:"threadRootId"`
		AfterSeq     *int64 `json:"afterSeq"`
		Limit        int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	args.RoomID = firstNonEmpty(args.Room, args.RoomID)
	args.ThreadRootID = firstNonEmpty(args.Thread, args.ThreadRootID)
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	room, rerr := a.resolveRoom(ctx, agent, args.RoomID)
	if rerr != nil {
		return nil, rerr
	}
	// CoS may read team rooms (PRD 4.4/4.8) even though it is not a member;
	// every other room/tool keeps the membership gate.
	if !(agent.Role == shared.RoleCoS && room.Kind == shared.RoomOffice) {
		if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
			return nil, merr
		}
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	if args.Limit > 100 {
		args.Limit = 100
	}
	now := nowString()
	var msgs []shared.Message
	if args.ThreadRootID != "" {
		root, rerr := a.resolveThreadRoot(ctx, a.store, room.ID, args.ThreadRootID)
		if rerr != nil {
			return nil, rerr
		}
		current, cerr := a.store.CursorGet(ctx, agentID, rooms.ThreadScope(root.ID))
		if cerr != nil {
			return nil, internal(cerr)
		}
		start := int64(0)
		if args.AfterSeq != nil {
			start = *args.AfterSeq
		}
		msgs, err = a.threadMessagesAfter(ctx, a.store, room, agent, root, start, args.Limit)
		if err != nil {
			return nil, internal(err)
		}
		// Thread reads record their own thread:<rootId> position and never move
		// the room cursor, so main/other-thread unread stays untouched. An
		// explicit afterSeq beyond the current read position is a skip read: it
		// must not mark the skipped (current, afterSeq] range read.
		if args.AfterSeq == nil || *args.AfterSeq <= current {
			if maxSeq := maxMessageSeq(msgs); maxSeq > 0 {
				if cerr := a.store.CursorSet(ctx, agentID, rooms.ThreadScope(root.ID), maxSeq, now); cerr != nil {
					return nil, internal(cerr)
				}
			}
		}
	} else {
		current, cerr := a.store.CursorGet(ctx, agentID, rooms.RoomScope(room.ID))
		if cerr != nil {
			return nil, internal(cerr)
		}
		if args.AfterSeq != nil {
			// Explicit afterSeq is a history view. It may advance the read
			// position only when it starts at or before the current cursor (so
			// no unread gap is skipped); a forward jump afterSeq > cursor must not
			// mark (cursor, afterSeq] read.
			msgs, err = a.visibleHistoryMessagesAfter(ctx, a.store, room, agent, *args.AfterSeq, args.Limit)
			if err != nil {
				return nil, internal(err)
			}
			if *args.AfterSeq <= current {
				if maxSeq := maxMessageSeq(msgs); maxSeq > 0 {
					if cerr := a.store.CursorSet(ctx, agentID, rooms.RoomScope(room.ID), maxSeq, now); cerr != nil {
						return nil, internal(cerr)
					}
				}
			}
		} else {
			// Default room_read returns unread visible messages; returning up to
			// limit marks only those returned as read (the rest stays unread).
			msgs, err = a.visibleMessagesAfter(ctx, a.store, room, agent, current, args.Limit)
			if err != nil {
				return nil, internal(err)
			}
			if maxSeq := maxMessageSeq(msgs); maxSeq > 0 {
				if cerr := a.store.CursorSet(ctx, agentID, rooms.RoomScope(room.ID), maxSeq, now); cerr != nil {
					return nil, internal(cerr)
				}
			}
		}
	}
	latest, err := a.store.LatestSeq(ctx, room.ID, "")
	if err != nil {
		return nil, internal(err)
	}
	// room_read never changes the caller's site (M7); messages carry derived cards.
	return map[string]any{"messages": a.DecorateMessagesForAgent(ctx, agent, msgs), "latestSeq": latest}, nil
}

// ----- room_say -----

func toolRoomSay(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}

	var batch rooms.SayBatch
	if derr := decodeArgs(raw, &batch); derr != nil {
		return nil, derr
	}
	if len(batch.Messages) == 0 {
		// Tolerate the single-message shorthand used by some runtimes:
		// {content: [...], kind?, data?, mentions?}.
		var single struct {
			Kind         string          `json:"kind"`
			Content      shared.Content  `json:"content"`
			Data         json.RawMessage `json:"data"`
			ReplyTo      string          `json:"reply_to"`
			ThreadRootID string          `json:"threadRootId"`
			Mentions     []string        `json:"mentions"`
		}
		if json.Unmarshal(raw, &single) == nil && (len(single.Content) > 0 || len(single.Data) > 0) {
			batch.Messages = []rooms.SayInput{{
				Kind: single.Kind, Content: single.Content, Data: single.Data,
				ReplyTo: single.ReplyTo, ThreadRootID: single.ThreadRootID,
			}}
			batch.Mentions = single.Mentions
		}
	}
	room, rerr := a.resolveRoom(ctx, agent, batch.RoomID)
	if rerr != nil {
		return nil, rerr
	}
	if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
		return nil, merr
	}
	if verr := rooms.ValidateSayBatch(room, agent.Role, batch); verr != nil {
		return nil, verr
	}

	// M7: `room_say kind=decision` is allowed for the cos only (single
	// message): it goes through the same decision path as boss HTTP, authoring
	// the message as cos (audit actor=cos, delegated_by=boss).
	if len(batch.Messages) == 1 && batch.Messages[0].Kind == shared.MessageDecision {
		if agent.Role != shared.RoleCoS {
			return nil, shared.ForbiddenTool("decision messages can only be sent by boss or cos")
		}
		if strings.TrimSpace(firstNonEmpty(batch.Messages[0].ReplyTo, batch.ReplyTo, batch.Messages[0].ThreadRootID, batch.ThreadRootID)) != "" {
			return nil, shared.BadArg("decision messages must be room-level (no reply_to/threadRootId)")
		}
		if batch.Interrupt {
			return nil, shared.BadArg("interrupt is not supported for decision messages")
		}
		msg, derr := a.decideByActor(ctx, agentActor(agent), room.ID, shared.BossMessageInput{
			Kind: shared.MessageDecision, Content: batch.Messages[0].Content, Data: batch.Messages[0].Data,
			ClientRequestID: batch.ClientRequestID,
		})
		if derr != nil {
			return nil, derr
		}
		return map[string]any{"messages": []shared.Message{a.DecorateMessageForAgent(ctx, agent, msg)}}, nil
	}
	for _, in := range batch.Messages {
		if in.Kind == shared.MessageDecision {
			return nil, shared.BadArg("decision must be a single room_say message")
		}
	}

	// Idempotent batch replay on clientRequestId (D3 §2.5). Replay must run
	// before the overlap gate: a previously accepted batch stays accepted even
	// if newer unread messages arrived afterwards.
	clientRequestID := strings.TrimSpace(batch.ClientRequestID)
	clientIDs := make([]string, 0, len(batch.Messages))
	if clientRequestID != "" {
		for i := range batch.Messages {
			clientIDs = append(clientIDs, scopedClientID(agentID, clientRequestID, i))
		}
		if existing, err := a.messagesByClientIDs(ctx, clientIDs); err != nil {
			return nil, err
		} else if len(existing) == len(clientIDs) {
			stripClientScope(existing, clientRequestID)
			return map[string]any{"messages": a.DecorateMessagesForAgent(ctx, agent, existing)}, nil
		}
	}

	// PRD 4.4 request/decision content planning: validates recipients and
	// decision targets/authorization before the overlap gate, and computes the
	// auto-thread target for a single-decision approval message. A blocked
	// batch still returns NOT_CAUGHT_UP with no side effects.
	actor := agentActor(agent)
	decisionPlans, perr := a.prepareSayBatchRequestDecisions(ctx, a.store, room, actor, batch)
	if perr != nil {
		if e, ok := shared.AsError(perr); ok {
			return nil, e
		}
		return nil, internal(perr)
	}
	autoRoots := make(map[int]string, len(decisionPlans))
	for i, p := range decisionPlans {
		if p.autoThreadRootID != "" {
			autoRoots[i] = p.autoThreadRootID
		}
	}

	// Posting gate: the agent must have caught up in the target conversation
	// scope (the same thread, or the main conversation for unthreaded sends);
	// other threads' unread messages neither block nor get swallowed. Blocking
	// new messages are returned in NOT_CAUGHT_UP details and marked read in
	// their scoped cursor so the sender can decide and call room_say again
	// without a separate room_read. Reading/backlog never changes site; the
	// send itself updates the site below. The gate applies to CoS in non-site
	// rooms too, but a successful off-site CoS send does not advance room:<id>
	// (CoS is not directly delivered there; advancing it would swallow earlier
	// unread outside the targeted scope).
	skipRoomCursorAdvance := false
	if agent.Role == shared.RoleCoS {
		if siteID, _, siteOK, serr := a.resolveSiteRoomID(ctx, a.store, agent.ID); serr == nil && siteOK && siteID != room.ID {
			skipRoomCursorAdvance = true
		}
	}
	// A dead-letter resolves a message without delivering it: cursor stays put,
	// so "caught up" is max(cursor, resolved watermark). See delivery_resolved.go.
	resolved, err := a.store.CursorGet(ctx, agentID, resolvedScope(room.ID))
	if err != nil {
		return nil, internal(err)
	}
	targets, terr := a.sayBatchTargets(ctx, a.store, room.ID, batch, autoRoots)
	if terr != nil {
		if e, ok := shared.AsError(terr); ok {
			return nil, e
		}
		return nil, internal(terr)
	}
	blockers, mainMaxSeq, threadMaxSeq, berr := a.collectSayBlockers(ctx, a.store, room, agent, targets, resolved)
	if berr != nil {
		if e, ok := shared.AsError(berr); ok {
			return nil, e
		}
		return nil, internal(berr)
	}
	if len(blockers) > 0 && !a.isInflight(agentID, room.ID) {
		// The whole batch is rejected (no inserts/site/recall/audit/notice),
		// but the blocking new messages become read for this sender in their
		// scoped cursors only; clientRequestId is not consumed.
		if merr := a.markSayBlockersRead(ctx, agentID, room.ID, mainMaxSeq, threadMaxSeq); merr != nil {
			return nil, internal(merr)
		}
		return nil, a.sayNotCaughtUpError(ctx, blockers)
	}

	// Mentions are agentIds; non-members are ordinary text (never pulled into
	// the room). Only boss/cos mentions trigger force-recall (below).
	mentionsJSON, _ := json.Marshal([]string{})
	validMentions := make([]string, 0, len(batch.Mentions))
	for _, rawID := range normalizeMentions(batch.Mentions) {
		if rawID == shared.BossMemberID {
			continue
		}
		if _, found, merr := a.store.GetRoomMemberByAgent(ctx, room.ID, rawID); merr != nil {
			return nil, internal(merr)
		} else if found {
			validMentions = append(validMentions, rawID)
		}
	}
	mentionsJSON, _ = json.Marshal(validMentions)

	var (
		createdMsgs   []shared.Message
		pendingInvite []pendingThreadInvite
		changes       []SiteChange
	)
	ctx, decisionEvents := withDecisionEventCollector(ctx)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		now := nowString()
		if len(decisionPlans) > 0 {
			if verr := a.validateSayBatchDecisionPlanTx(ctx, q, room, actor, decisionPlans); verr != nil {
				return verr
			}
		}
		decisionActor, aerr := a.requestActorForInfo(ctx, q, actor)
		if aerr != nil {
			return aerr
		}
		for i, in := range batch.Messages {
			kind := in.Kind
			if kind == "" {
				kind = shared.MessageText
			}
			threadRoot := firstNonEmpty(in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID)
			if threadRoot == "" && i < len(decisionPlans) && decisionPlans[i].autoThreadRootID != "" {
				threadRoot = decisionPlans[i].autoThreadRootID
			}
			var root shared.Message
			if threadRoot != "" {
				resolved, rerr := a.resolveThreadRoot(ctx, q, room.ID, threadRoot)
				if rerr != nil {
					return rerr
				}
				root = resolved
				threadRoot = root.ID
			}
			seq, err := q.LatestSeq(ctx, room.ID, "")
			if err != nil {
				return err
			}
			data, imageIDs, derr := a.normalizeMessageData(ctx, q, actor, &agent, rooms.NormalizeData(in.Data))
			if derr != nil {
				return derr
			}
			if batch.Interrupt {
				data = markMessageInterrupt(data)
			}
			msg := shared.Message{
				ID:           id.New("msg"),
				RoomID:       room.ID,
				ThreadRootID: threadRoot,
				Seq:          seq + 1,
				AuthorID:     agentID,
				AuthorKind:   agent.Role,
				Content:      in.Content,
				Kind:         kind,
				Data:         data,
				Mentions:     mentionsJSON,
				CreatedAt:    now,
			}
			if len(clientIDs) > 0 {
				msg.ClientMsgID = clientIDs[i]
			}
			if err := q.InsertMessage(ctx, msg); err != nil {
				return err
			}
			if err := a.bindImageReferences(ctx, q, imageIDs, room.ID, msg.ID); err != nil {
				return err
			}
			if i < len(decisionPlans) && len(decisionPlans[i].decisions) > 0 {
				reason := strings.TrimSpace(msg.Content.PlainText())
				for _, dp := range decisionPlans[i].decisions {
					status := shared.RequestStatusRejected
					if dp.dec.Approve {
						status = shared.RequestStatusApproved
					}
					rec := shared.RequestDecisionRecord{
						RequestMessageID:  dp.requestID,
						DecisionMessageID: msg.ID,
						Status:            status,
						Approve:           dp.dec.Approve,
						DecidedBy:         decisionActor,
						DecidedAt:         now,
						Reason:            reason,
						UpdatedAt:         now,
					}
					if ierr := q.InsertRequestDecision(ctx, rec); ierr != nil {
						return ierr
					}
					res, herr := a.invokeRequestDecisionHandlersTx(ctx, q, dp.reqMsg, dp.dec, msg)
					if herr != nil {
						return herr
					}
					if !requestResultEmpty(res) {
						if _, uerr := q.UpdateRequestDecisionResult(ctx, dp.requestID, requestResultClean(res), now); uerr != nil {
							return uerr
						}
					}
				}
				if aerr := a.auditWith(ctx, q, agentID, "request.decision", msg.ID, room.ID, msg.ID,
					requestDecisionAuditDetails(room.ID, msg.ID, actor, decisionPlans[i].decisions)); aerr != nil {
					return aerr
				}
			}
			if root.ID != "" {
				invited, perr := a.prepareThreadMessageTx(ctx, q, room, root, msg, validMentions, now)
				if perr != nil {
					return perr
				}
				pendingInvite = append(pendingInvite, threadInvitesFor(root, msg, invited)...)
			}
			createdMsgs = append(createdMsgs, msg)
		}
		if len(createdMsgs) > 0 {
			last := createdMsgs[len(createdMsgs)-1]
			// A successful off-site CoS send does not advance room:<id> (CoS
			// is not directly delivered there); advancing would swallow
			// earlier unread outside the targeted scope. Scoped gate cursors
			// still apply. On-site sends and other roles advance the cursor.
			if !skipRoomCursorAdvance {
				if err := q.CursorSet(ctx, agentID, rooms.RoomScope(room.ID), last.Seq, now); err != nil {
					return err
				}
			}
			// Sender site + boss/cos mention recall rules (M7 D3 §13.3),
			// applied once per successful send (source = last message id).
			cs, serr := a.applySendSiteRulesTx(ctx, q, room, agentActor(agent), last.ID, validMentions)
			if serr != nil {
				return serr
			}
			if batch.Interrupt {
				ics, ierr := a.applyInterruptSiteRulesTx(ctx, q, room, agentActor(agent), last.ID)
				if ierr != nil {
					return ierr
				}
				cs = append(cs, ics...)
			}
			changes = cs
		}
		return a.auditWith(ctx, q, agentID, "room.say", room.ID, room.ID, "", map[string]any{
			"roomId": room.ID, "count": len(createdMsgs), "clientRequestId": clientRequestID,
			"mentions": validMentions, "interrupt": batch.Interrupt,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		if isUniqueViolation(err) && clientRequestID != "" {
			if existing, derr := a.messagesByClientIDs(ctx, clientIDs); derr == nil && len(existing) == len(clientIDs) {
				stripClientScope(existing, clientRequestID)
				return map[string]any{"messages": a.DecorateMessagesForAgent(ctx, agent, existing)}, nil
			}
			return nil, shared.Conflict("duplicate clientRequestId")
		}
		return nil, internal(err)
	}

	stripClientScope(createdMsgs, clientRequestID)
	for i := range createdMsgs {
		createdMsgs[i] = a.DecorateMessageForAgent(ctx, agent, createdMsgs[i])
	}
	for _, m := range createdMsgs {
		a.publish("message.created", map[string]any{"roomId": room.ID, "message": m})
	}
	a.publishRequestMessageUpdates(ctx, requestDecisionIDs(decisionPlans)...)
	a.publishDecisionEvents(decisionEvents)
	// Site changes first (their backlog includes these new messages); fanout
	// then queues for members already sited here (dispatcher dedupes message ids).
	a.PublishSiteChanges(ctx, changes)
	a.markTurnVisible(agentID, room.ID)
	a.enqueueSendBatch(ctx, room.ID, agentID, createdMsgs, pendingInvite)
	return map[string]any{"messages": createdMsgs}, nil
}

// scopedClientID namespaces the idempotency key by actor so two agents (or the
// boss) reusing the same clientRequestId never collide (D3 §1.5 dedupe key is
// (actor, tool, clientRequestId)).
func scopedClientID(actorID, clientRequestID string, i int) string {
	if clientRequestID == "" {
		return ""
	}
	return actorID + ":" + clientRequestID + "#" + itoa(i)
}

// stripClientScope rewrites the internal (actor-scoped) client id back to the
// raw clientRequestId in API/MCP responses.
func stripClientScope(msgs []shared.Message, clientRequestID string) {
	for i := range msgs {
		if msgs[i].ClientMsgID != "" {
			msgs[i].ClientMsgID = clientRequestID
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var digits [20]byte
	pos := len(digits)
	for i > 0 {
		pos--
		digits[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(digits[pos:])
}

// markMessageInterrupt stamps a room_say batch's durable interrupt marker on
// each created message's data object (issue 4 T6 delivery layer consumes it).
func markMessageInterrupt(raw json.RawMessage) json.RawMessage {
	m := cardDataMap(raw)
	m["interrupt"] = true
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

func cardDataMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ----- no_reply -----

func toolNoReply(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Reason string `json:"reason"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	a.audit(ctx, a.store, agentID, "no_reply", "", map[string]any{"reason": args.Reason})
	a.markTurnNoReply(agentID)
	return map[string]any{"turnId": id.New("turn"), "marked": "no_reply"}, nil
}

// ----- notice_list -----

func toolNoticeList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	// status/limit remain accepted for compatibility but are ignored: the
	// unified notice always reflects all currently visible unread rooms and
	// pending system notices.
	var args struct {
		Status string `json:"status"`
		Limit  int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	built, err := a.buildNotice(ctx, agentID)
	if err != nil {
		return nil, internal(err)
	}
	if err := a.markNoticeNotified(ctx, agentID, built); err != nil {
		return nil, internal(err)
	}
	return built.Summary, nil
}
