package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/todos"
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
	registerTool("whoami", "返回当前 agent 的身份、角色、当前房间与 boss 直聊房间 id。", `{"type":"object","properties":{},"additionalProperties":false}`,
		toolWhoAmI)
	registerTool("room_read", "读取房间（或线程）消息，返回消息列表与 latestSeq。", `{
		"type":"object",
		"properties":{
			"roomId":{"type":"string","description":"房间 id；省略时用当前直聊房间"},
			"threadRootId":{"type":"string","description":"线程根消息 id（可选）"},
			"afterSeq":{"type":"integer","minimum":0,"description":"只返回 seq 大于该值的消息"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"分页大小，默认 10"}
		},
		"additionalProperties":false}`, toolRoomRead)
	registerTool("room_say", "在房间发言；支持一次多条消息与卡片 kind（text|notice|approval_request）。工具立即返回。", `{
		"type":"object",
		"properties":{
			"roomId":{"type":"string","description":"房间 id；省略时用当前直聊房间"},
			"threadRootId":{"type":"string","description":"线程根消息 id（可选，整批生效）"},
			"messages":{"type":"array","minItems":1,"maxItems":10,"items":{
				"type":"object",
				"properties":{
					"kind":{"type":"string","enum":["text","notice","approval_request"]},
					"text":{"type":"string"},
					"data":{"type":"object","description":"卡片载荷；approval_request 需要 action（可选 summary/risk/options）"},
					"threadRootId":{"type":"string"}
				},
				"required":["text"],
				"additionalProperties":false}},
			"clientRequestId":{"type":"string","description":"幂等键：整批消息共用，重放返回同一批结果"}
		},
		"required":["messages"],
		"additionalProperties":false}`, toolRoomSay)
	registerTool("no_reply", "显式声明本回合无需回复（只对本回合生效）。", `{
		"type":"object",
		"properties":{"reason":{"type":"string","description":"无需回复的原因"}},
		"additionalProperties":false}`, toolNoReply)
	registerTool("notice_list", "列出本 agent 的通知（inbox：平台→agent 跨房间通知）。", `{
		"type":"object",
		"properties":{
			"status":{"type":"string","enum":["pending","delivered"]},
			"limit":{"type":"integer","minimum":1,"maximum":200,"description":"默认 50"}
		},
		"additionalProperties":false}`, toolNoticeList)
	registerTool("notice_read", "读取一条通知详情并标记已读（只能读自己的）。", `{
		"type":"object",
		"properties":{"noticeId":{"type":"string"}},
		"required":["noticeId"],
		"additionalProperties":false}`, toolNoticeRead)
	registerTool("acceptance_submit", "提交验收：创建验收房间 + 首条验收卡 + 待办（leader 专用）。", `{
		"type":"object",
		"properties":{
			"requirementId":{"type":"string"},
			"branch":{"type":"string","description":"任务分支（记录证据）"},
			"summary":{"type":"string","description":"做了什么（一句话）"},
			"howVerified":{"type":"string","description":"怎么验证的"},
			"evidence":{"type":"array","items":{"type":"string"},"description":"证据列表，如 commit:abc123 / cmd:go test ./..."},
			"knownLimits":{"type":"string","description":"已知限制"}
		},
		"required":["requirementId","summary"],
		"additionalProperties":false}`, toolAcceptanceSubmit)
	registerWorkTools()
	registerBoardTools()
	registerKnowledgeTools()
	registerContainerTools()
	registerMeetingTools()
	registerWorkerTools()
	registerSkillTools()
	registerRoomEnterTool()
}

// ToolSpecs returns the MCP tools in a stable order (D3 §1.5 tools/list).
func (a *App) ToolSpecs() []ToolSpec {
	order := []string{"whoami", "room_read", "room_say", "no_reply", "notice_list", "notice_read", "acceptance_submit"}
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
	return a.limitToolResult(agentID, name, data), nil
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

// currentRoom resolves the room an agent is currently focused on (direct room
// for leaders; first joined room otherwise).
func (a *App) currentRoom(ctx context.Context, agent shared.Agent) (shared.Room, *shared.Error) {
	// room_enter active-room pointer wins (D3 §2.1); fall back to the leader's
	// direct room and then the first joined room.
	if sub, ok, err := a.store.GetSubscription(ctx, agent.ID); err != nil {
		return shared.Room{}, internal(err)
	} else if ok && sub.RoomID != "" {
		if room, found, rerr := a.store.GetRoom(ctx, sub.RoomID); rerr != nil {
			return shared.Room{}, internal(rerr)
		} else if found {
			return room, nil
		}
	}
	if agent.Role == shared.RoleLeader {
		if room, ok, err := a.store.DirectRoomForAgent(ctx, agent.ID); err != nil {
			return shared.Room{}, internal(err)
		} else if ok {
			return room, nil
		}
	}
	if room, ok, err := a.teamRoomForAgent(ctx, agent.ID); err == nil && ok {
		return room, nil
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
	room, rerr := a.currentRoom(ctx, agent)
	if rerr != nil {
		return nil, rerr
	}
	bossRoomID := ""
	if agent.Role == shared.RoleLeader {
		if direct, ok, err := a.store.DirectRoomForAgent(ctx, agentID); err == nil && ok {
			bossRoomID = direct.ID
		}
	}
	rooms, _ := a.store.ListRoomsByAgent(ctx, agentID)
	roomList := make([]map[string]any, 0, len(rooms))
	for _, rr := range rooms {
		roomList = append(roomList, map[string]any{
			"roomId": rr.ID, "kind": rr.Kind, "title": rr.Title, "status": rr.Status,
		})
	}
	activeRoomID := room.ID
	if sub, ok, err := a.store.GetSubscription(ctx, agentID); err == nil && ok {
		activeRoomID = sub.RoomID
	}
	return map[string]any{
		"agentId":      agent.ID,
		"role":         agent.Role,
		"displayName":  agent.Name,
		"leaderId":     agent.LeaderID,
		"roomId":       room.ID,
		"activeRoomId": activeRoomID,
		"bossRoomId":   bossRoomID,
		"rooms":        roomList,
		"runtime":      agent.Runtime,
		"model":        agent.Model,
		"status":       agent.Status,
	}, nil
}

// ----- room_read -----

func toolRoomRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RoomID       string `json:"roomId"`
		ThreadRootID string `json:"threadRootId"`
		AfterSeq     int64  `json:"afterSeq"`
		Limit        int    `json:"limit"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	room, rerr := a.resolveRoom(ctx, agent, args.RoomID)
	if rerr != nil {
		return nil, rerr
	}
	if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
		return nil, merr
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	if args.Limit > 100 {
		args.Limit = 100
	}
	msgs, err := a.store.MessagesAfter(ctx, room.ID, args.ThreadRootID, args.AfterSeq, args.Limit)
	if err != nil {
		return nil, internal(err)
	}
	latest, err := a.store.LatestSeq(ctx, room.ID, "")
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"messages": msgs, "latestSeq": latest}, nil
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
		// Tolerate the single-message shorthand used by some runtimes.
		var single struct {
			Kind string          `json:"kind"`
			Text string          `json:"text"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &single) == nil && single.Text != "" {
			batch.Messages = []rooms.SayInput{{Kind: single.Kind, Text: single.Text, Data: single.Data}}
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

	// Posting gate: the agent must have caught up to the room timeline; the
	// cursor advances on successful delivery of new boss messages (D3 §2.5).
	latest, err := a.store.LatestSeq(ctx, room.ID, "")
	if err != nil {
		return nil, internal(err)
	}
	cursor, err := a.store.CursorGet(ctx, agentID, rooms.RoomScope(room.ID))
	if err != nil {
		return nil, internal(err)
	}
	if latest > cursor && !a.isInflight(agentID, room.ID) {
		return nil, shared.NewError(shared.CodeNotCaughtUp, "agent has unread messages in this room").
			WithHint("call room_read first / wait for the delivery envelope to advance the cursor")
	}

	// Idempotent batch replay on clientRequestId (D3 §2.5).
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
			return map[string]any{"messages": existing}, nil
		}
	}

	var (
		createdMsgs  []shared.Message
		createdTodos []shared.Todo
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		now := nowString()
		for i, in := range batch.Messages {
			kind := in.Kind
			if kind == "" {
				kind = shared.MessageText
			}
			threadRoot := in.ThreadRootID
			if threadRoot == "" {
				threadRoot = batch.ThreadRootID
			}
			seq, err := q.LatestSeq(ctx, room.ID, threadRoot)
			if err != nil {
				return err
			}
			msg := shared.Message{
				ID:           id.New("msg"),
				RoomID:       room.ID,
				ThreadRootID: threadRoot,
				Seq:          seq + 1,
				AuthorID:     agentID,
				AuthorKind:   agent.Role,
				Text:         in.Text,
				Kind:         kind,
				Data:         rooms.NormalizeData(in.Data),
				Mentions:     json.RawMessage("[]"),
				CreatedAt:    now,
			}
			if len(clientIDs) > 0 {
				msg.ClientMsgID = clientIDs[i]
			}
			if err := q.InsertMessage(ctx, msg); err != nil {
				return err
			}
			createdMsgs = append(createdMsgs, msg)
			if todoKind, produces := rooms.CardTodoKind(kind); produces {
				existing, ok, err := q.PendingTodo(ctx, agentID)
				if err != nil {
					return err
				}
				if ok {
					return shared.NewError(shared.CodeTodoExists, "leader already has a pending todo").
						WithHint("wait for the current " + existing.Kind + " todo to be resolved before opening a new one")
				}
				_ = todoKind
				data := cardDataMap(in.Data)
				summary := stringOf(data["summary"])
				action := stringOf(data["action"])
				if summary == "" {
					summary = firstNonEmpty(in.Text, action)
				}
				title := todos.TitleForCard(summary, action, room.Title)
				if verr := todos.ValidateNew(todoKind, title); verr != nil {
					return verr
				}
				t := shared.Todo{
					ID:        id.New("todo"),
					LeaderID:  agentID,
					Kind:      todoKind,
					Title:     title,
					RefID:     msg.ID,
					Context:   todos.BuildContext(todos.CardContext{RoomID: room.ID, RoomKind: room.Kind, CardID: msg.ID, Kind: kind, Summary: summary, Action: action}),
					Status:    shared.TodoPending,
					CreatedAt: now,
				}
				if err := q.InsertTodo(ctx, t); err != nil {
					return err
				}
				createdTodos = append(createdTodos, t)
			}
		}
		// Advance the author's own cursor so their next room_say passes the gate.
		if len(createdMsgs) > 0 {
			last := createdMsgs[len(createdMsgs)-1]
			if last.ThreadRootID == "" {
				if err := q.CursorSet(ctx, agentID, rooms.RoomScope(room.ID), last.Seq, now); err != nil {
					return err
				}
			}
		}
		return q.InsertAudit(ctx, agentID, "room.say", room.ID,
			jsonString(map[string]any{"roomId": room.ID, "count": len(createdMsgs), "clientRequestId": clientRequestID}), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		if isUniqueViolation(err) && clientRequestID != "" {
			if existing, derr := a.messagesByClientIDs(ctx, clientIDs); derr == nil && len(existing) == len(clientIDs) {
				stripClientScope(existing, clientRequestID)
				return map[string]any{"messages": existing}, nil
			}
			return nil, shared.Conflict("duplicate clientRequestId")
		}
		return nil, internal(err)
	}

	stripClientScope(createdMsgs, clientRequestID)
	for _, m := range createdMsgs {
		a.publish("message.created", map[string]any{"roomId": room.ID, "message": m})
	}
	for _, t := range createdTodos {
		a.publish("todo.created", map[string]any{"todo": t})
	}
	a.markTurnVisible(agentID, room.ID)
	for _, m := range createdMsgs {
		a.deliverToRoomAgents(ctx, room.ID, agentID, m)
	}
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

// ----- notice_list / notice_read -----

func toolNoticeList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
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
	notices, err := a.store.ListNotices(ctx, agentID, args.Status, args.Limit)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"notices": notices}, nil
}

func toolNoticeRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		NoticeID string `json:"noticeId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.NoticeID) == "" {
		return nil, shared.BadArg("noticeId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	notices, err := a.store.ListNotices(ctx, agentID, "", 200)
	if err != nil {
		return nil, internal(err)
	}
	for _, n := range notices {
		if n.ID != args.NoticeID {
			continue
		}
		if err := a.store.MarkNoticesDelivered(ctx, []string{n.ID}, nowString()); err != nil {
			return nil, internal(err)
		}
		n.Status = shared.NoticeDelivered
		return n, nil
	}
	return nil, shared.NotFound("notice not found")
}
