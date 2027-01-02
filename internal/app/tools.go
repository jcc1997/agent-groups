package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	registerTool("whoami", "返回当前 agent 的身份、角色、当前房间、当前房间成员（currentRoomMembers）。", `{"type":"object","properties":{},"additionalProperties":false}`,
		toolWhoAmI)
	registerTool("room_read", "读取房间（或线程）消息，返回消息列表与 latestSeq；room 省略时读当前 site 房间。默认返回未读消息并推进已读位置（看过就算已读）；显式 afterSeq 为历史回看不回退已读位置；带 thread（或兼容 threadRootId，根或回复 id）只读该 thread 的根与回复并记录 thread 读位置。room 沿用 roomId 别名。", `{
		"type":"object",
		"properties":{
			"room":{"type":"string","description":"房间 id；省略时用当前 site 房间（兼容 roomId）"},
			"thread":{"type":"string","description":"线程根或回复消息 id（可选；兼容 threadRootId）"},
			"roomId":{"type":"string","description":"兼容旧参数名（room 优先）"},
			"threadRootId":{"type":"string","description":"兼容旧参数名（thread 优先）"},
			"afterSeq":{"type":"integer","minimum":0,"description":"只返回 seq 大于该值的消息"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"分页大小，默认 10"}
		},
		"additionalProperties":false}`, toolRoomRead)
	registerTool("room_say", "在房间发言；参数严格解码（未知参数返回 BAD_ARG+hint）；roomId 可用 room 别名，reply_to 可用 replyTo 别名。支持一次多条消息与卡片 kind（text|notice）。每条消息的内容用 content 数组：文字是字符串，卡片是带 type 的对象（image|link|request|decision）；不再使用 text 字段。请求/裁决卡片字段平铺在对象里（不要嵌套 request）：请求 {\"type\":\"request\",\"kind\":\"handback\",\"taskId\":\"task_…\",\"body\":\"…\"}、{\"type\":\"request\",\"kind\":\"final_rollup\",\"issueIds\":[\"iss_…\"],\"body\":\"…\",\"url\":\"可选\"}、{\"type\":\"request\",\"kind\":\"proposal\",\"title\":\"…\",\"background\":\"…\",\"desiredResult\":\"…\",\"body\":\"…\"}；裁决 {\"type\":\"decision\",\"request\":\"请求消息 id\",\"approve\":true|false}（拒绝须同一条消息附文字理由）。批准 final_rollup 后对应 issue 置 accepted（issue_update 不能直接设 accepted）；批准 handback 后 task 置 done。角色限制：notice 仅 Leader 在 Leader 房可发；handback 仅 Niuma 可发（团队房）；final_rollup、proposal 仅 Leader 可发（Leader 房）；decision 由请求接收方发。text 消息的 data.ref 可带知识库文档/文件引用卡片（项目白板 .board.jsonl 走 knowledge 引用；服务端校验目标存在与读权限并规范化，只存引用）；发送成功后 Leader 的 site=房间（CoS 固定 CoS Chat，Niuma 固定团队房间）；mentions 传 agentId 列表（文本「@名字」不参与路由，非成员忽略）：Leader 在团队房主对话用 mentions 选择接收的 Niuma（空 = 全体 Niuma）；CoS 的 mentions 仅触发强制召回房间里的 Leader。reply_to 回复消息并进入其 thread（兼容 threadRootId）；顶层参数 interrupt 仅 CoS 在 Leader 房或 Leader 在团队房可用，整批消息打标并强制召回对方。顶层参数 announce=true 标记整批为公告/广播：公告（含 kind=notice）不走未读门控、不被无关未读阻塞（不返回 NOT_CAUGHT_UP）；reply_to 回复 thread 仍受未读门控。批量广播：顶层 roomIds（房间 id 数组，也接受单个字符串）一次向多房发同一批消息，toLeaders=true 解析为所有 open 的 Leader 直聊房（仅 CoS 可用，可与 roomIds 叠加）；roomIds/toLeaders 与单房 roomId/room 互斥；逐房走同样的成员/角色/未读门控校验，返回 results:[{roomId,ok,messageIds?,error?}]（部分失败可区分、可重试）。", `{
		"type":"object",
		"properties":{
			"roomId":{"type":"string","description":"房间 id；省略时用当前 site 房间"},
			"room":{"type":"string","description":"roomId 的别名（同 room_read；roomId 优先）"},
			"roomIds":{"type":"array","items":{"type":"string"},"description":"批量广播：一次向多个房间发同一批消息（roomId 数组，也接受单个字符串）；与 roomId/room 互斥；逐房校验成员/角色/未读门控并返回 results"},
			"toLeaders":{"type":"boolean","description":"批量广播：解析为所有 open 的 Leader 直聊房（仅 CoS 可用；可与 roomIds 叠加）"},
			"reply_to":{"type":"string","description":"回复哪条消息 id（根或 thread 内的回复均可，整批生效）；优先于 threadRootId 与 replyTo"},
			"replyTo":{"type":"string","description":"reply_to 的兼容别名（reply_to 优先）"},
			"threadRootId":{"type":"string","description":"兼容旧参数名（reply_to 优先，整批生效）"},
			"interrupt":{"type":"boolean","description":"顶层参数：立刻打断对方（仅 CoS 在 Leader 房、Leader 在团队房可用；整批消息生效）"},
			"announce":{"type":"boolean","description":"顶层参数：公告/广播标记（整批生效）；公告（含 kind=notice）不走未读门控、不被无关未读阻塞（不返回 NOT_CAUGHT_UP）；reply_to 回复 thread 仍受未读门控"},
			"mentions":{"type":"array","items":{"type":"string"},"description":"agentId 列表（不是文本 @）：Leader 在团队房主对话用 mentions 选接收的 Niuma（空 = 全体 Niuma；文本「@名字」不路由）；CoS 的 mentions 强制召回房间里的 Leader；非成员忽略"},
			"messages":{"type":"array","minItems":1,"maxItems":10,"items":{
				"type":"object",
				"properties":{
					"kind":{"type":"string","enum":["text","notice"],"description":"text（默认）或 notice（仅 Leader 在 Leader 房，且仅 Leader 可发）"},
					"content":{"type":"array","description":"消息内容数组：文字为字符串；卡片为对象（字段平铺在对象里，不要嵌套 request）。request: {type:\"request\", kind:\"handback\", taskId, body} | {type:\"request\", kind:\"final_rollup\", issueIds:[...], body, url?} | {type:\"request\", kind:\"proposal\", title, background, desiredResult, body}；decision: {type:\"decision\", request:\"请求消息 id\", approve:true|false}（拒绝须同一条消息附文字理由）","items":{"type":["string","object"]}},
					"data":{"type":"object","description":"卡片载荷；text 可带 ref={type:knowledge|file,...} 引用知识库文档（含项目 .board.jsonl 白板）或附件（服务端校验存在与权限并规范化）"},
					"reply_to":{"type":"string","description":"兼容逐条 reply_to（reply_to 优先于 threadRootId）"},
					"replyTo":{"type":"string","description":"逐条 reply_to 的兼容别名（reply_to 优先）"},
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
	registerTool("notice_list", "查看当前 notice：有未读的房间（按等待最久的在前，含未读条数与最新一条纯文字摘要）和系统通知。系统通知的 system 行是展示文本（并入 payload 的 hint 与 issueId/url/projectId/deliveryId/agentId 等标识），systemNotices 按同顺序给出结构化对象（kind、message、hint 及 payload 里实际存在的字段）。看到即视为已通知；拉取会推进房间 notified_seq 并把系统通知标为已送达（未读仍以 room_read 为准）。status/limit 兼容保留但不再使用。", `{
		"type":"object",
		"properties":{
			"status":{"type":"string","enum":["pending","delivered"],"description":"兼容保留，忽略"},
			"limit":{"type":"integer","minimum":1,"maximum":200,"description":"兼容保留，忽略"}
		},
		"additionalProperties":false}`, toolNoticeList)
	registerWorkTools()
	registerPageRouterTools()
	registerBoardTools()
	registerKnowledgeTools()
	registerWorkerTools()
	registerSkillTools()
	registerRoomEnterTool()
	registerRoomMembersTool()
	registerHubSearchTool()
	registerTaskSearchTool()
	registerPendingRequestsTool()
	registerAttentionTool()
	registerWatchdogTools()
	// B3 implements these in agent_tools_m7.go / settings_tools_m7.go and
	// removes app/m7_tools_stub.go. Reserved here so the final tool surface is
	// 63 (52 - 4 memory + 6 knowledge + 7 agent_* + 2 settings_*) + token_usage = 64.
	registerAgentAdminTools()
	registerCompactTools()
	registerSettingsTools()
	registerNodeTools()
	registerTokenUsageTool()
	registerMetricsQueryTool()
	registerLeadTimeTool()
}

// ToolSpecs returns the MCP tools in a stable order (D3 §1.5 tools/list).
func (a *App) ToolSpecs() []ToolSpec {
	order := []string{"whoami", "room_read", "room_say", "no_reply", "notice_list"}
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

func toolWhoAmI(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	if derr := decodeArgsStrict(raw, &struct{}{}); derr != nil {
		return nil, derr
	}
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
	if derr := decodeArgsStrict(raw, &args); derr != nil {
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
		msgs, err = a.inbox.ThreadPage(ctx, a.store, Viewer{Agent: agent, Room: room}, root, start, args.Limit)
		if err != nil {
			return nil, internal(err)
		}
		// Thread reads record their own thread:<rootId> position and never move
		// the room cursor, so main/other-thread unread stays untouched. An
		// explicit afterSeq beyond the current read position is a skip read: it
		// must not mark the skipped (current, afterSeq] range read.
		if args.AfterSeq == nil || *args.AfterSeq <= current {
			// History paging must never move the read position backwards.
			if maxSeq := maxMessageSeq(msgs); maxSeq > current {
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
			msgs, err = a.inbox.VisibleHistoryAfter(ctx, a.store, Viewer{Agent: agent, Room: room}, *args.AfterSeq, args.Limit)
			if err != nil {
				return nil, internal(err)
			}
			if *args.AfterSeq <= current {
				// History paging must never move the read position backwards.
				if maxSeq := maxMessageSeq(msgs); maxSeq > current {
					if cerr := a.store.CursorSet(ctx, agentID, rooms.RoomScope(room.ID), maxSeq, now); cerr != nil {
						return nil, internal(cerr)
					}
				}
			}
		} else {
			// Default room_read returns unread visible messages; returning up to
			// limit marks only those returned as read (the rest stays unread).
			msgs, err = a.inbox.UnreadPage(ctx, a.store, Viewer{Agent: agent, Room: room, Floor: current}, args.Limit)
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

// roomSayShapeHint is the actionable argument contract attached to room_say
// strict-decode errors.
const roomSayShapeHint = `room_say 参数：roomId（别名 room）、reply_to（别名 replyTo）、threadRootId、interrupt、mentions、clientRequestId、messages[].content 数组如 ["文字"] 或 ["文字",{"type":"request","kind":"handback","taskId":"task_…","body":"…"}]`

type roomSayMessageArgs struct {
	Kind         string          `json:"kind"`
	Content      shared.Content  `json:"content"`
	Text         string          `json:"text"` // legacy alias for a text-only content
	Data         json.RawMessage `json:"data"`
	ReplyTo      string          `json:"reply_to"`
	ReplyToCamel string          `json:"replyTo"`
	ThreadRootID string          `json:"threadRootId"`
}

type roomSayArgs struct {
	Room            string            `json:"room"`
	RoomID          string            `json:"roomId"`
	RoomIDs         []string          `json:"roomIds"`
	ToLeaders       bool              `json:"toLeaders"`
	ReplyTo         string            `json:"reply_to"`
	ReplyToCamel    string            `json:"replyTo"`
	ThreadRootID    string            `json:"threadRootId"`
	Interrupt       bool              `json:"interrupt"`
	Announce        bool              `json:"announce"`
	Mentions        []string          `json:"mentions"`
	Messages        []json.RawMessage `json:"messages"`
	ClientRequestID string            `json:"clientRequestId"`
	Kind            string            `json:"kind"`
	Content         shared.Content    `json:"content"`
	Data            json.RawMessage   `json:"data"`
}

func roomSayBadArg(format string, args ...any) *shared.Error {
	return shared.BadArg("invalid tool arguments: " + fmt.Sprintf(format, args...))
}

func roomSayDecodeString(raw json.RawMessage, field string) (string, *shared.Error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return "", nil
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", roomSayBadArg("%s must be a string", field)
	}
	return v, nil
}

func sanitizeRoomSayDecodeError(err error) string {
	msg := err.Error()
	for _, leak := range []string{"Go struct", "Go value", "shared.", "app."} {
		if strings.Contains(msg, leak) {
			return "invalid field type; " + roomSayShapeHint
		}
	}
	return msg
}

// roomSayContentHint is the field-level contract attached to content BAD_ARG
// errors: the exact content array/card example.
const roomSayContentHint = `content 应为数组：["文字"] 或 ["文字",{"type":"request","kind":"handback","taskId":"task_…","body":"…"}]；卡片字段平铺在对象里`

func roomSayPresentJSON(raw json.RawMessage) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false
	}
	return raw, true
}

// normalizeRoomSayContentPart flattens a card whose fields were nested under
// the card's own key ({"type":"request","kind":"handback","request":{...}})
// back into the documented flat form so the fields reach validation. Explicit
// top-level fields win over the nested object (#87 T3).
func normalizeRoomSayContentPart(raw json.RawMessage, field string) (json.RawMessage, *shared.Error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return raw, nil
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(trimmed, &head); err != nil {
		return raw, nil
	}
	nestedKey := ""
	switch head.Type {
	case shared.ContentTypeRequest:
		nestedKey = "request"
	case shared.ContentTypeDecision:
		nestedKey = "decision"
	default:
		return raw, nil
	}
	nestedRaw, ok := obj[nestedKey]
	if !ok {
		return raw, nil
	}
	var nested map[string]json.RawMessage
	if err := json.Unmarshal(nestedRaw, &nested); err != nil {
		return nil, shared.BadArg(fmt.Sprintf("invalid tool arguments: %s.%s must be an object (expected content like %s)",
			field, nestedKey, shared.ContentExample)).WithHint(roomSayContentHint)
	}
	delete(obj, nestedKey)
	for k, v := range nested {
		if _, exists := obj[k]; !exists {
			obj[k] = v
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw, nil
	}
	return out, nil
}

// roomSayDecodeContent decodes one content value tolerantly: a bare string is
// wrapped as ["…"] and nested request/decision card fields are flattened
// (#87 T3). Bad shapes return BAD_ARG naming the field and the content example.
func roomSayDecodeContent(raw json.RawMessage, field string) (shared.Content, *shared.Error) {
	raw, ok := roomSayPresentJSON(raw)
	if !ok {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return nil, shared.BadArg(fmt.Sprintf("invalid tool arguments: %s must be a string or an array like %s",
				field, shared.ContentExample)).WithHint(roomSayContentHint)
		}
		return shared.TextContent(text), nil
	}
	if trimmed[0] != '[' {
		return nil, shared.BadArg(fmt.Sprintf("invalid tool arguments: %s must be an array like %s",
			field, shared.ContentExample)).WithHint(roomSayContentHint)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, shared.BadArg(fmt.Sprintf("invalid tool arguments: %s must be an array like %s",
			field, shared.ContentExample)).WithHint(roomSayContentHint)
	}
	out := make(shared.Content, 0, len(items))
	for i, item := range items {
		partField := fmt.Sprintf("%s[%d]", field, i)
		normalized, nerr := normalizeRoomSayContentPart(item, partField)
		if nerr != nil {
			return nil, nerr
		}
		var part shared.ContentPart
		if err := json.Unmarshal(normalized, &part); err != nil {
			return nil, shared.BadArg(fmt.Sprintf("invalid tool arguments: %s: %s",
				partField, sanitizeRoomSayDecodeError(err))).WithHint(roomSayContentHint)
		}
		out = append(out, part)
	}
	return out, nil
}

// roomSayDecodeMessages accepts the documented messages:[...] array plus the
// common slips of one message object, one plain text string, or an array of
// plain text strings (#87 T3).
func roomSayDecodeMessages(raw json.RawMessage) ([]json.RawMessage, *shared.Error) {
	bad := func() *shared.Error {
		return roomSayBadArg(`messages must be an array of message objects, e.g. [{"content":["文字"]}]`).WithHint(roomSayShapeHint)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, bad()
	}
	switch trimmed[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, bad()
		}
		for i, item := range items {
			if wrapped, ok := roomSayTextMessage(item); ok {
				items[i] = wrapped
			}
		}
		return items, nil
	case '{':
		return []json.RawMessage{trimmed}, nil
	case '"':
		wrapped, ok := roomSayTextMessage(trimmed)
		if !ok {
			return nil, bad()
		}
		return []json.RawMessage{wrapped}, nil
	default:
		return nil, bad()
	}
}

// roomSayTextMessage wraps a bare JSON string as a text message
// ({"content":["文字"]}); other JSON values report false so the caller keeps
// them as-is (objects) or rejects them.
func roomSayTextMessage(raw json.RawMessage) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return nil, false
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err != nil {
		return nil, false
	}
	wrapped, err := json.Marshal(map[string]any{"content": []string{text}})
	if err != nil {
		return nil, false
	}
	return wrapped, true
}

// parseRoomSayMessage decodes one messages[i] object tolerantly: content may be
// a bare string, a legacy text field fills an absent content, and unknown keys
// stay BAD_ARG naming the message index (#87 T3).
func parseRoomSayMessage(raw json.RawMessage, index int) (rooms.SayInput, *shared.Error) {
	prefix := fmt.Sprintf("messages[%d]", index)
	if derr := rejectUnknownArgKeys(raw, &roomSayMessageArgs{}); derr != nil {
		return rooms.SayInput{}, shared.BadArg(fmt.Sprintf("invalid tool arguments: %s: %s", prefix, derr.Message)).WithHint(roomSayShapeHint)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return rooms.SayInput{}, roomSayBadArg("%s must be a JSON object, e.g. {\"content\":[\"文字\"]}", prefix).WithHint(roomSayShapeHint)
	}
	var in rooms.SayInput
	if rawKind, ok := roomSayPresentJSON(fields["kind"]); ok {
		if err := json.Unmarshal(rawKind, &in.Kind); err != nil {
			return rooms.SayInput{}, roomSayBadArg("%s.kind must be a string (e.g. \"text\")", prefix)
		}
	}
	content, cerr := roomSayDecodeContent(fields["content"], prefix+".content")
	if cerr != nil {
		return rooms.SayInput{}, cerr
	}
	in.Content = content
	if rawText, ok := roomSayPresentJSON(fields["text"]); ok {
		var text string
		if err := json.Unmarshal(rawText, &text); err != nil {
			return rooms.SayInput{}, roomSayBadArg("%s.text must be a string", prefix)
		}
		if len(in.Content) == 0 && strings.TrimSpace(text) != "" {
			in.Content = shared.TextContent(text)
		}
	}
	if rawData, ok := roomSayPresentJSON(fields["data"]); ok {
		in.Data = append(json.RawMessage(nil), rawData...)
	}
	replyTo, derr := roomSayDecodeString(fields["reply_to"], prefix+".reply_to")
	if derr != nil {
		return rooms.SayInput{}, derr
	}
	replyToCamel, derr := roomSayDecodeString(fields["replyTo"], prefix+".replyTo")
	if derr != nil {
		return rooms.SayInput{}, derr
	}
	in.ReplyTo = firstNonEmpty(replyTo, replyToCamel)
	if in.ThreadRootID, derr = roomSayDecodeString(fields["threadRootId"], prefix+".threadRootId"); derr != nil {
		return rooms.SayInput{}, derr
	}
	return in, nil
}

// parseRoomSayArgs decodes room_say arguments strictly: unknown top-level and
// message keys return BAD_ARG with a hint instead of being silently ignored
// (previously `room` landed messages in the current site room and camelCase
// `replyTo` was dropped). `room`/`roomId` and `reply_to`/`replyTo` are accepted
// aliases (roomId and reply_to win when both are present). Common shorthand
// slips are tolerated (#87 T3): content as a string, a legacy message text
// field, nested card request fields, and a single-string mentions or messages
// value.
func parseRoomSayArgs(raw json.RawMessage) (rooms.SayBatch, *shared.Error) {
	var batch rooms.SayBatch
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	if derr := rejectUnknownArgKeys(raw, &roomSayArgs{}); derr != nil {
		if strings.Contains(derr.Message, "unknown argument") {
			return batch, derr.WithHint(roomSayShapeHint)
		}
		return batch, derr
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return batch, roomSayBadArg("arguments must be a JSON object; %s", roomSayShapeHint)
	}
	var derr *shared.Error
	if batch.RoomID, derr = roomSayDecodeString(top["roomId"], "roomId"); derr != nil {
		return batch, derr
	}
	room, derr := roomSayDecodeString(top["room"], "room")
	if derr != nil {
		return batch, derr
	}
	batch.RoomID = firstNonEmpty(batch.RoomID, room)
	if rawRoomIDs, ok := top["roomIds"]; ok && strings.TrimSpace(string(rawRoomIDs)) != "null" {
		if strings.HasPrefix(strings.TrimSpace(string(rawRoomIDs)), `"`) {
			var one string
			if err := json.Unmarshal(rawRoomIDs, &one); err != nil {
				return batch, roomSayBadArg("roomIds must be an array of roomId strings or one roomId string")
			}
			if one = strings.TrimSpace(one); one != "" {
				batch.RoomIDs = []string{one}
			}
		} else {
			if err := json.Unmarshal(rawRoomIDs, &batch.RoomIDs); err != nil {
				return batch, roomSayBadArg("roomIds must be an array of roomId strings or one roomId string")
			}
			cleaned := make([]string, 0, len(batch.RoomIDs))
			for _, rid := range batch.RoomIDs {
				if rid = strings.TrimSpace(rid); rid != "" {
					cleaned = append(cleaned, rid)
				}
			}
			batch.RoomIDs = cleaned
		}
		if len(batch.RoomIDs) == 0 {
			return batch, roomSayBadArg("roomIds must contain at least one room id")
		}
	}
	if rawToLeaders, ok := top["toLeaders"]; ok && strings.TrimSpace(string(rawToLeaders)) != "null" {
		if err := json.Unmarshal(rawToLeaders, &batch.ToLeaders); err != nil {
			return batch, roomSayBadArg("toLeaders must be a boolean")
		}
	}
	if batch.RoomID != "" && (len(batch.RoomIDs) > 0 || batch.ToLeaders) {
		return batch, roomSayBadArg("use either roomId/room (single room) or roomIds/toLeaders (broadcast), not both").
			WithHint(roomSayShapeHint)
	}
	replyTo, derr := roomSayDecodeString(top["reply_to"], "reply_to")
	if derr != nil {
		return batch, derr
	}
	replyToCamel, derr := roomSayDecodeString(top["replyTo"], "replyTo")
	if derr != nil {
		return batch, derr
	}
	batch.ReplyTo = firstNonEmpty(replyTo, replyToCamel)
	batch.ThreadRootID, derr = roomSayDecodeString(top["threadRootId"], "threadRootId")
	if derr != nil {
		return batch, derr
	}
	batch.ClientRequestID, derr = roomSayDecodeString(top["clientRequestId"], "clientRequestId")
	if derr != nil {
		return batch, derr
	}
	if rawInterrupt, ok := top["interrupt"]; ok && strings.TrimSpace(string(rawInterrupt)) != "null" {
		if err := json.Unmarshal(rawInterrupt, &batch.Interrupt); err != nil {
			return batch, roomSayBadArg("interrupt must be a boolean")
		}
	}
	if rawAnnounce, ok := top["announce"]; ok && strings.TrimSpace(string(rawAnnounce)) != "null" {
		if err := json.Unmarshal(rawAnnounce, &batch.Announce); err != nil {
			return batch, roomSayBadArg("announce must be a boolean")
		}
	}
	if rawMentions, ok := top["mentions"]; ok && strings.TrimSpace(string(rawMentions)) != "null" {
		trimmedMentions := bytes.TrimSpace(rawMentions)
		if len(trimmedMentions) > 0 && trimmedMentions[0] == '"' {
			var one string
			if err := json.Unmarshal(trimmedMentions, &one); err != nil {
				return batch, roomSayBadArg("mentions must be an array of agentId strings or one agentId string")
			}
			if strings.TrimSpace(one) != "" {
				batch.Mentions = []string{strings.TrimSpace(one)}
			}
		} else if err := json.Unmarshal(trimmedMentions, &batch.Mentions); err != nil {
			return batch, roomSayBadArg("mentions must be an array of agentId strings or one agentId string")
		}
	}
	if rawMessages, ok := top["messages"]; ok && strings.TrimSpace(string(rawMessages)) != "null" {
		items, ierr := roomSayDecodeMessages(rawMessages)
		if ierr != nil {
			return batch, ierr
		}
		for i, item := range items {
			in, perr := parseRoomSayMessage(item, i)
			if perr != nil {
				return batch, perr
			}
			batch.Messages = append(batch.Messages, in)
		}
	}
	// Single-message shorthand: {kind?, content: [...], data?, mentions?}.
	var (
		shorthandKind    string
		shorthandContent shared.Content
		shorthandData    json.RawMessage
	)
	if rawKind, ok := top["kind"]; ok && strings.TrimSpace(string(rawKind)) != "null" {
		if err := json.Unmarshal(rawKind, &shorthandKind); err != nil {
			return batch, roomSayBadArg("kind must be a string")
		}
	}
	if rawContent, ok := top["content"]; ok && strings.TrimSpace(string(rawContent)) != "null" {
		content, cerr := roomSayDecodeContent(rawContent, "content")
		if cerr != nil {
			return batch, cerr
		}
		shorthandContent = content
	}
	if rawData, ok := top["data"]; ok && strings.TrimSpace(string(rawData)) != "null" {
		shorthandData = append(json.RawMessage(nil), rawData...)
	}
	hasShorthand := len(shorthandContent) > 0 || len(shorthandData) > 0
	if hasShorthand && len(batch.Messages) > 0 {
		return batch, shared.BadArg("use either messages[] or the single-message shorthand fields (kind/content/data), not both").
			WithHint(roomSayShapeHint)
	}
	if len(batch.Messages) == 0 && hasShorthand {
		batch.Messages = []rooms.SayInput{{
			Kind: shorthandKind, Content: shorthandContent, Data: shorthandData,
		}}
	}
	return batch, nil
}

func toolRoomSay(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}

	batch, derr := parseRoomSayArgs(raw)
	if derr != nil {
		return nil, derr
	}
	if batch.ToLeaders || len(batch.RoomIDs) > 0 {
		out, serr := a.broadcastRoomSay(ctx, agent, batch)
		if serr != nil {
			return nil, serr
		}
		return out, nil
	}
	room, rerr := a.resolveRoom(ctx, agent, batch.RoomID)
	if rerr != nil {
		return nil, rerr
	}
	out, serr := a.sendRoomSay(ctx, agent, room, batch, false, false)
	if serr != nil {
		return nil, serr
	}
	return out, nil
}

// sendRoomSay validates and posts one room_say batch into one room (the
// single-room path). broadcast scopes the clientRequestId dedupe keys by room
// so one broadcast call can target several rooms (#88 T1). skipUnreadGate is
// set by a broadcast whose batch is classified as announce by the shared #87
// T1 helper: membership, role and content validation still run, only the
// room's unrelated unread gate is skipped (#88 T2).
func (a *App) sendRoomSay(ctx context.Context, agent shared.Agent, room shared.Room, batch rooms.SayBatch, broadcast, skipUnreadGate bool) (map[string]any, *shared.Error) {
	agentID := agent.ID
	if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
		return nil, merr
	}
	if verr := rooms.ValidateSayBatch(room, agent.Role, batch); verr != nil {
		return nil, verr
	}

	// Idempotent batch replay on clientRequestId (D3 §2.5). Replay must run
	// before the overlap gate: a previously accepted batch stays accepted even
	// if newer unread messages arrived afterwards.
	clientRequestID := strings.TrimSpace(batch.ClientRequestID)
	clientIDs := make([]string, 0, len(batch.Messages))
	if clientRequestID != "" {
		for i := range batch.Messages {
			if broadcast {
				clientIDs = append(clientIDs, broadcastScopedClientID(agentID, clientRequestID, room.ID, i))
			} else {
				clientIDs = append(clientIDs, scopedClientID(agentID, clientRequestID, i))
			}
		}
		if existing, err := a.messagesByClientIDs(ctx, clientIDs); err != nil {
			return nil, roomSayToolError(err)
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
	decisionPlans, perr := a.requests.PrepareSayBatchDecisions(ctx, a.store, room, actor, batch)
	if perr != nil {
		if e, ok := shared.AsError(perr); ok {
			return nil, e
		}
		return nil, internal(perr)
	}
	// Request cards are validated with the same approval-time target/field
	// rules used by work_overview/pendingRequest projections and decision
	// handlers, so an unapprovable request (wrong/foreign taskId, missing or
	// foreign/closed issueIds, invalid proposal fields/project) is rejected
	// with an actionable hint before any side effect.
	if verr := a.requests.ValidateSayBatchRequestTargets(ctx, a.store, room, actor, batch); verr != nil {
		if e, ok := shared.AsError(verr); ok {
			return nil, e
		}
		return nil, internal(verr)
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
	var (
		targets  []sayGateTarget
		blocking BlockingUnreadResult
		err      error
	)
	if !skipUnreadGate {
		var resolved int64
		resolved, err = a.store.CursorGet(ctx, agentID, resolvedScope(room.ID))
		if err != nil {
			return nil, internal(err)
		}
		var terr error
		targets, terr = a.sayBatchTargets(ctx, a.store, room.ID, batch, autoRoots)
		if terr != nil {
			if e, ok := shared.AsError(terr); ok {
				return nil, e
			}
			return nil, internal(terr)
		}
		gateScopes := sayGateScopes(targets)
		// The previous attempt with this clientRequestId was rejected by the gate
		// (its blockers were already returned in details.messages and marked read).
		// Let the first retry through once so newer unread messages cannot trap the
		// caller in a NOT_CAUGHT_UP loop (#87 T2).
		if a.consumeSayGateRetry(agentID, room.ID, clientRequestID, time.Now()) {
			gateScopes = GateScopes{Threads: map[string]bool{}}
		}
		b, berr := a.inbox.BlockingUnread(ctx, a.store, Viewer{
			Agent:    agent,
			Room:     room,
			Floor:    resolved,
			Inflight: a.isInflight(agentID, room.ID),
		}, gateScopes)
		if berr != nil {
			if e, ok := shared.AsError(berr); ok {
				return nil, e
			}
			return nil, internal(berr)
		}
		blocking = b
	}
	blockers := blocking.Messages
	if len(blockers) > 0 {
		// A concurrent decision may have landed between planning and this
		// gate; the losing decider must get CONFLICT with the actual result
		// rather than NOT_CAUGHT_UP for the new decision message.
		if cerr := a.requests.RecheckSayBatchDecisionConflicts(ctx, a.store, actor, decisionPlans); cerr != nil {
			return nil, roomSayToolError(cerr)
		}
		// The whole batch is rejected (no inserts/site/recall/audit/notice),
		// but the blocking new messages become read for this sender in their
		// scoped cursors only; clientRequestId is not consumed.
		if merr := a.markSayBlockersRead(ctx, agentID, room.ID, blocking.MainMaxSeq, blocking.ThreadMaxSeq); merr != nil {
			return nil, internal(merr)
		}
		a.rememberSayGateRetry(agentID, room.ID, clientRequestID, time.Now())
		return nil, a.sayNotCaughtUpError(ctx, agent, blockers, clientRequestID)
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
			if verr := a.requests.ValidateSayBatchDecisionPlanTx(ctx, q, room, actor, decisionPlans); verr != nil {
				return verr
			}
		}
		if verr := a.requests.ValidateSayBatchRequestTargets(ctx, q, room, actor, batch); verr != nil {
			return verr
		}
		decisionActor, aerr := a.requests.actorForInfo(ctx, q, actor)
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
			data, imageIDs, derr := a.normalizeMessageData(ctx, q, actor, &agent, room.ID, rooms.NormalizeData(in.Data))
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
			// A new Handback card for a task replaces any still-undecided
			// Handback for the same task: older cards become superseded in
			// the same transaction so a task never shows two pending cards.
			for _, hb := range handbackRequestParts(msg.Content) {
				ids, serr := a.requests.SupersedePendingHandbacksTx(ctx, q, hb.taskID, msg.ID, now)
				if serr != nil {
					return serr
				}
				stageRequestMessageUpdate(ctx, ids...)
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
					res, herr := a.requests.InvokeDecisionHandlersTx(ctx, q, dp.reqMsg, dp.dec, msg)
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
	a.requests.publishMessageUpdates(ctx, append(requestDecisionIDs(decisionPlans), decisionEvents.messageUpdates...)...)
	a.publishDecisionEvents(decisionEvents)
	// Site changes first (their backlog includes these new messages); fanout
	// then queues for members already sited here (dispatcher dedupes message ids).
	a.PublishSiteChanges(ctx, changes)
	a.markTurnVisible(agentID, room.ID)
	a.enqueueSendBatch(ctx, room.ID, agentID, createdMsgs, pendingInvite)
	out := map[string]any{"messages": createdMsgs}
	// Feedback #86: advisory-only warnings. Sending always succeeds; each
	// warning keeps a likely bookkeeping mistake visible to the sender.
	advisories := make([]string, 0, 3)
	var warnings []map[string]any
	// A Niuma replying inside a task-anchored thread while their own
	// in_progress task differs (T1).
	if warning, werr := a.sayThreadTaskWarning(ctx, a.store, agent, room.ID, targets); werr == nil && warning != "" {
		advisories = append(advisories, warning)
	}
	// One message/batch anchoring two or more tasks in one thread (T3).
	if warning := a.sayMultiTaskAnchorWarning(ctx, a.store, createdMsgs); warning != "" {
		advisories = append(advisories, warning)
	}
	// #122: image content that embeds a base64 data: URL instead of a Hub
	// image pool reference. Advisory only (Niuma has no image_upload tool, so
	// a hard reject would leave it without a way to send screenshots).
	if hits := imageDataURLRefs(createdMsgs); len(hits) > 0 {
		text := imageDataURLAdvisory(hits)
		advisories = append(advisories, text)
		warnings = append(warnings, map[string]any{
			"code":    ImageDataURLWarningCode,
			"message": text,
		})
	}
	if len(advisories) > 0 {
		out["warning"] = strings.Join(advisories, "\n")
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

// roomSayToolError normalises a non-sentinel error into the structured domain
// error shape shared by the room_say paths.
func roomSayToolError(err error) *shared.Error {
	if e, ok := shared.AsError(err); ok {
		return e
	}
	return internal(err)
}

// broadcastRoomSay resolves the broadcast targets (roomIds and/or toLeaders)
// and posts the same batch into each room, returning per-room results so
// partial failures stay distinguishable and retryable (#88 T1). Each room goes
// through the same membership, role, validation and unread-gate path as a
// single-room room_say; the unread gate reuses #87 T1's unified classification
// once for the whole broadcast: an announce/notice broadcast never trips a
// room's unrelated unread gate, while a conversation batch keeps the per-room
// gate inside sendRoomSay (#88 T2).
func (a *App) broadcastRoomSay(ctx context.Context, agent shared.Agent, batch rooms.SayBatch) (any, *shared.Error) {
	roomIDs, terr := a.resolveBroadcastTargets(ctx, agent, batch)
	if terr != nil {
		return nil, terr
	}
	// #87 T1's shared gate classification, decided once for the broadcast.
	skipUnreadGate := !sayGateNeedsCatchUp(sayBatchGateClass(batch))
	results := make([]map[string]any, 0, len(roomIDs))
	succeeded := 0
	for _, roomID := range roomIDs {
		room, found, err := a.store.GetRoom(ctx, roomID)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			results = append(results, map[string]any{
				"roomId": roomID,
				"ok":     false,
				"error":  shared.NotFound("room not found"),
			})
			continue
		}
		out, serr := a.sendRoomSay(ctx, agent, room, batch, true, skipUnreadGate)
		if serr != nil {
			results = append(results, map[string]any{
				"roomId": roomID,
				"ok":     false,
				"error":  serr,
			})
			continue
		}
		roomResult := map[string]any{
			"roomId":     roomID,
			"ok":         true,
			"messageIds": roomSayResultMessageIDs(out),
		}
		// Keep per-room advisories (e.g. #122 IMAGE_DATA_URL) visible to the
		// sender: the broadcast result only carries ids otherwise.
		if warning, _ := out["warning"].(string); warning != "" {
			roomResult["warning"] = warning
		}
		if warnings, ok := out["warnings"]; ok {
			roomResult["warnings"] = warnings
		}
		results = append(results, roomResult)
		succeeded++
	}
	return map[string]any{
		"ok":        succeeded == len(results),
		"results":   results,
		"succeeded": succeeded,
		"failed":    len(results) - succeeded,
	}, nil
}

// resolveBroadcastTargets resolves and dedupes the broadcast room ids: explicit
// roomIds first (in the caller's order), then every open leader direct room
// when toLeaders is set (CoS scheduling only).
func (a *App) resolveBroadcastTargets(ctx context.Context, agent shared.Agent, batch rooms.SayBatch) ([]string, *shared.Error) {
	out := make([]string, 0, len(batch.RoomIDs))
	seen := map[string]bool{}
	add := func(roomID string) {
		if roomID == "" || seen[roomID] {
			return
		}
		seen[roomID] = true
		out = append(out, roomID)
	}
	for _, roomID := range batch.RoomIDs {
		add(strings.TrimSpace(roomID))
	}
	if batch.ToLeaders {
		if agent.Role != shared.RoleCoS {
			return nil, shared.Forbidden("toLeaders is only available to the CoS").
				WithHint(`toLeaders resolves every open leader room for CoS scheduling; other roles must pass explicit roomIds`)
		}
		roomsList, err := a.store.ListRooms(ctx)
		if err != nil {
			return nil, internal(err)
		}
		leaderRooms := make([]string, 0, len(roomsList))
		for _, r := range roomsList {
			if r.Kind == shared.RoomLeader && r.Status == shared.RoomOpen {
				leaderRooms = append(leaderRooms, r.ID)
			}
		}
		sort.Strings(leaderRooms)
		for _, roomID := range leaderRooms {
			add(roomID)
		}
	}
	if len(out) == 0 {
		return nil, shared.BadArg("no broadcast target rooms resolved").
			WithHint(`pass roomIds (e.g. ["room_…"]) or toLeaders:true (CoS only)`)
	}
	return out, nil
}

// roomSayResultMessageIDs extracts the created message ids from one room's
// room_say response.
func roomSayResultMessageIDs(out map[string]any) []string {
	msgs, _ := out["messages"].([]shared.Message)
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	return ids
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

// broadcastScopedClientID namespaces a broadcast batch's idempotency key by
// actor, clientRequestId and target room so one call can hit several rooms
// without the rooms sharing a dedupe key (D3 §1.5, #88 T1).
func broadcastScopedClientID(actorID, clientRequestID, roomID string, i int) string {
	if clientRequestID == "" {
		return ""
	}
	return actorID + ":" + clientRequestID + "#" + roomID + ":" + itoa(i)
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
	if derr := decodeArgsStrict(raw, &args); derr != nil {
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
	if derr := decodeArgsStrict(raw, &args); derr != nil {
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
