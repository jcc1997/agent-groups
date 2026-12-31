package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- watchdog MCP tools + permissions (#70 T3) -----

func registerWatchdogTools() {
	registerTool("watchdog_create",
		"注册一个 Watchdog（定时/一次性/超时/自定义回调提醒）。触发源三种：schedule（5 字段 UTC cron，或一次性 at）、deadline（at 或 afterSeconds 后触发一次）、callback（外部系统 POST /api/v1/watchdogs/{id}/callback，带 X-Watchdog-Secret header 或 ?secret=，secret 只在创建响应返回一次）。trigger 省略时按传入字段推断：有 afterSeconds→deadline；有 cron 或 at→schedule；否则→callback。到点或回调会写 Notice(kind=watchdog.fired) 直接唤醒 targetAgentId，不做自动 continue/retry/改派。权限：CoS 可给任意未归档 agent 建；Leader 仅能给自己或自己名下 Niuma 建；Niuma 不可写。Hub 是通用能力，不认识 GitHub/git。",
		`{
		"type":"object",
		"properties":{
			"name":{"type":"string","description":"可选显示名（省略时默认 watchdog）"},
			"targetAgentId":{"type":"string","description":"被提醒/唤醒的 agent（CoS：任意未归档 agent；Leader：自己或自己名下 Niuma）"},
			"message":{"type":"string","description":"提醒文本（<=2000 runes）"},
			"trigger":{"type":"string","enum":["schedule","deadline","callback"],"description":"可选；省略时按字段推断"},
			"cron":{"type":"string","description":"5 字段 UTC cron（minute hour dom month dow），用于 schedule 触发"},
			"at":{"type":"string","description":"一次性 RFC3339 时间（schedule 一次性 或 deadline）"},
			"afterSeconds":{"type":"integer","minimum":1,"description":"deadline 触发：创建后多少秒触发一次"},
			"expiresAt":{"type":"string","description":"可选 RFC3339 TTL；到点未触发则过期不 fire"}
		},
		"required":["targetAgentId","message"],
		"additionalProperties":false}`, toolWatchdogCreate)
	registerTool("watchdog_list",
		"列出可见的 Watchdog（不返回 callback secret/hash）。CoS 看全部；Leader 看自己创建或指向自己的；Niuma 看指向自己的。可按 targetAgentId 过滤。",
		`{
		"type":"object",
		"properties":{
			"targetAgentId":{"type":"string","description":"可选，按提醒对象 agent 过滤"}
		},
		"additionalProperties":false}`, toolWatchdogList)
	registerTool("watchdog_update",
		"更新 Watchdog：name/message/cron/at/afterSeconds/expiresAt，或 paused=true/false 暂停/恢复；改 schedule/at/afterSeconds 会重算 nextFireAt。权限：CoS 任意；Leader 仅自己创建的；Niuma 不可写。expired/cancelled 终态不可改。",
		`{
		"type":"object",
		"properties":{
			"watchdogId":{"type":"string","description":"要更新的 watchdog id"},
			"name":{"type":"string","description":"新显示名"},
			"message":{"type":"string","description":"新提醒文本（<=2000 runes）"},
			"cron":{"type":"string","description":"新 5 字段 UTC cron（改 schedule）"},
			"at":{"type":"string","description":"新一次性 RFC3339 时间"},
			"afterSeconds":{"type":"integer","minimum":1,"description":"新 deadline 延迟秒数"},
			"expiresAt":{"type":"string","description":"新 TTL（RFC3339；空串清空）"},
			"paused":{"type":"boolean","description":"true 暂停（paused）、false 恢复（active）"}
		},
		"required":["watchdogId"],
		"additionalProperties":false}`, toolWatchdogUpdate)
	registerTool("watchdog_cancel",
		"取消 Watchdog（幂等）。权限：CoS 任意；Leader 仅自己创建的；Niuma 不可写。",
		`{
		"type":"object",
		"properties":{
			"watchdogId":{"type":"string","description":"要取消的 watchdog id"}
		},
		"required":["watchdogId"],
		"additionalProperties":false}`, toolWatchdogCancel)
}

// InferWatchdogTrigger resolves an omitted trigger from the provided fields:
// afterSeconds -> deadline, cron/at -> schedule, otherwise callback.
func InferWatchdogTrigger(trigger, cron, at string, afterSeconds *int) string {
	if t := strings.TrimSpace(trigger); t != "" {
		return t
	}
	if afterSeconds != nil {
		return shared.WatchdogTriggerDeadline
	}
	if strings.TrimSpace(cron) != "" || strings.TrimSpace(at) != "" {
		return shared.WatchdogTriggerSchedule
	}
	return shared.WatchdogTriggerCallback
}

// BuildWatchdogUpdateInput maps a partial update request onto a
// WatchdogUpdateInput given the current watchdog. For a schedule trigger, a
// non-empty cron or at switches the form (clearing the other). paused=true
// sets status paused, paused=false sets active.
func BuildWatchdogUpdateInput(current shared.Watchdog, id string, name, message, cron, at, expiresAt *string, afterSeconds *int, paused *bool) WatchdogUpdateInput {
	in := WatchdogUpdateInput{ID: id}
	if name != nil {
		in.Name = name
	}
	if message != nil {
		in.Message = message
	}
	if expiresAt != nil {
		in.ExpiresAt = expiresAt
	}
	if afterSeconds != nil {
		in.AfterSeconds = afterSeconds
	}
	if cron != nil {
		in.Schedule = cron
		if current.Trigger == shared.WatchdogTriggerSchedule && strings.TrimSpace(*cron) != "" {
			empty := ""
			in.At = &empty
		}
	}
	if at != nil {
		in.At = at
		if current.Trigger == shared.WatchdogTriggerSchedule && strings.TrimSpace(*at) != "" {
			empty := ""
			in.Schedule = &empty
		}
	}
	if paused != nil {
		status := shared.WatchdogActive
		if *paused {
			status = shared.WatchdogPaused
		}
		in.Status = &status
	}
	return in
}

// authorizeWatchdogWriteRole permits watchdog writes only for the CoS, a
// Leader (with the own-target/own-created checks below) and the Boss (HTTP).
// A Niuma is always denied.
func authorizeWatchdogWriteRole(actor shared.Agent, action string) *shared.Error {
	switch actor.Role {
	case shared.RoleCoS, shared.RoleLeader, shared.RoleBoss:
		return nil
	default:
		return shared.Forbidden("only the cos or a leader can " + action + " watchdogs")
	}
}

// authorizeWatchdogCreate enforces the create target matrix: CoS/Boss may
// target any non-archived agent; a Leader only themselves or their own niuma.
func authorizeWatchdogCreate(actor shared.Agent, target shared.Agent) *shared.Error {
	switch actor.Role {
	case shared.RoleCoS, shared.RoleBoss:
		return nil
	case shared.RoleLeader:
		if target.ID == actor.ID {
			return nil
		}
		if target.Role == shared.RoleNiuma && target.LeaderID == actor.ID {
			return nil
		}
		return shared.Forbidden("leaders can only create watchdogs for themselves or their own niuma").
			WithHint("ask the CoS to create a watchdog for another agent")
	default:
		return shared.Forbidden("only the cos or a leader can create watchdogs")
	}
}

// authorizeWatchdogManage enforces the update/cancel matrix: CoS/Boss may
// manage any watchdog; a Leader only watchdogs they created.
func authorizeWatchdogManage(actor shared.Agent, w shared.Watchdog, action string) *shared.Error {
	switch actor.Role {
	case shared.RoleCoS, shared.RoleBoss:
		return nil
	case shared.RoleLeader:
		if w.CreatedBy == actor.ID {
			return nil
		}
		return shared.Forbidden("leaders can only " + action + " watchdogs they created").
			WithHint("ask the CoS to manage this watchdog")
	default:
		return shared.Forbidden("only the cos or a leader can " + action + " watchdogs")
	}
}

// loadWatchdogTarget resolves the target agent and rejects a missing or
// archived one.
func (a *App) loadWatchdogTarget(ctx context.Context, targetID string) (shared.Agent, *shared.Error) {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return shared.Agent{}, shared.BadArg("targetAgentId is required")
	}
	target, found, err := a.store.GetAgent(ctx, targetID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.NotFound("target agent not found")
	}
	if target.Status == shared.AgentArchived {
		return shared.Agent{}, shared.BadArg("target agent is archived")
	}
	return target, nil
}

// CreateWatchdogForActor validates role + target, creates the watchdog (setting
// createdBy from the actor) and writes the watchdog.create audit.
func (a *App) CreateWatchdogForActor(ctx context.Context, actor shared.Agent, in WatchdogCreateInput) (WatchdogCreateResult, error) {
	if perr := authorizeWatchdogWriteRole(actor, "create"); perr != nil {
		return WatchdogCreateResult{}, perr
	}
	target, perr := a.loadWatchdogTarget(ctx, in.TargetAgentID)
	if perr != nil {
		return WatchdogCreateResult{}, perr
	}
	if perr := authorizeWatchdogCreate(actor, target); perr != nil {
		return WatchdogCreateResult{}, perr
	}
	in.CreatedBy = actor.ID
	res, err := a.CreateWatchdog(ctx, in)
	if err != nil {
		return WatchdogCreateResult{}, err
	}
	a.audit(ctx, a.store, actor.ID, "watchdog.create", res.Watchdog.ID, map[string]any{
		"trigger": res.Watchdog.Trigger, "targetAgentId": res.Watchdog.TargetAgentID, "name": res.Watchdog.Name,
	})
	return res, nil
}

// ListWatchdogsForActor returns the watchdogs actor may see, optionally
// filtered by targetAgentID. It never exposes the callback secret/hash.
func (a *App) ListWatchdogsForActor(ctx context.Context, actor shared.Agent, targetFilter string) ([]shared.Watchdog, error) {
	all, err := a.ListWatchdogs(ctx, strings.TrimSpace(targetFilter), "")
	if err != nil {
		return nil, err
	}
	out := make([]shared.Watchdog, 0, len(all))
	for _, w := range all {
		if watchdogVisibleTo(actor, w) {
			out = append(out, w)
		}
	}
	return out, nil
}

func watchdogVisibleTo(actor shared.Agent, w shared.Watchdog) bool {
	switch actor.Role {
	case shared.RoleCoS, shared.RoleBoss:
		return true
	case shared.RoleLeader:
		return w.CreatedBy == actor.ID || w.TargetAgentID == actor.ID
	case shared.RoleNiuma:
		return w.TargetAgentID == actor.ID
	default:
		return false
	}
}

// UpdateWatchdogForActor enforces the update matrix and writes watchdog.update.
func (a *App) UpdateWatchdogForActor(ctx context.Context, actor shared.Agent, in WatchdogUpdateInput) (shared.Watchdog, error) {
	if perr := authorizeWatchdogWriteRole(actor, "update"); perr != nil {
		return shared.Watchdog{}, perr
	}
	w, found, err := a.store.GetWatchdog(ctx, in.ID)
	if err != nil {
		return shared.Watchdog{}, internal(err)
	}
	if !found {
		return shared.Watchdog{}, shared.NotFound("watchdog not found")
	}
	if perr := authorizeWatchdogManage(actor, w, "update"); perr != nil {
		return shared.Watchdog{}, perr
	}
	after, err := a.UpdateWatchdog(ctx, in)
	if err != nil {
		return shared.Watchdog{}, err
	}
	a.audit(ctx, a.store, actor.ID, "watchdog.update", after.ID, map[string]any{
		"trigger": after.Trigger, "status": after.Status, "targetAgentId": after.TargetAgentID,
	})
	return after, nil
}

// CancelWatchdogForActor enforces the cancel matrix and writes watchdog.cancel
// only when the watchdog actually transitions (idempotent repeated cancel is a
// no-op with no audit).
func (a *App) CancelWatchdogForActor(ctx context.Context, actor shared.Agent, watchdogID string) (shared.Watchdog, error) {
	if perr := authorizeWatchdogWriteRole(actor, "cancel"); perr != nil {
		return shared.Watchdog{}, perr
	}
	w, found, err := a.store.GetWatchdog(ctx, watchdogID)
	if err != nil {
		return shared.Watchdog{}, internal(err)
	}
	if !found {
		return shared.Watchdog{}, shared.NotFound("watchdog not found")
	}
	if perr := authorizeWatchdogManage(actor, w, "cancel"); perr != nil {
		return shared.Watchdog{}, perr
	}
	after, err := a.CancelWatchdog(ctx, watchdogID)
	if err != nil {
		return shared.Watchdog{}, err
	}
	if w.Status != shared.WatchdogCancelled {
		a.audit(ctx, a.store, actor.ID, "watchdog.cancel", after.ID, map[string]any{
			"trigger": after.Trigger, "targetAgentId": after.TargetAgentID,
		})
	}
	return after, nil
}

// ----- tool handlers -----

func toolWatchdogCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Name          string `json:"name"`
		TargetAgentID string `json:"targetAgentId"`
		Message       string `json:"message"`
		Trigger       string `json:"trigger"`
		Cron          string `json:"cron"`
		At            string `json:"at"`
		AfterSeconds  *int   `json:"afterSeconds"`
		ExpiresAt     string `json:"expiresAt"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	actor, perr := loadIssueActor(ctx, a.store, agentID)
	if perr != nil {
		return nil, perr
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		name = "watchdog"
	}
	in := WatchdogCreateInput{
		Name:          name,
		TargetAgentID: args.TargetAgentID,
		Message:       args.Message,
		Trigger:       InferWatchdogTrigger(args.Trigger, args.Cron, args.At, args.AfterSeconds),
		Schedule:      args.Cron,
		At:            args.At,
		AfterSeconds:  args.AfterSeconds,
		ExpiresAt:     args.ExpiresAt,
	}
	res, err := a.CreateWatchdogForActor(ctx, actor, in)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	out := map[string]any{"watchdog": res.Watchdog}
	if res.Watchdog.CallbackURL != "" {
		out["callbackUrl"] = res.Watchdog.CallbackURL
	}
	if res.Secret != "" {
		out["secret"] = res.Secret
	}
	return out, nil
}

func toolWatchdogList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TargetAgentID string `json:"targetAgentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	actor, perr := loadIssueActor(ctx, a.store, agentID)
	if perr != nil {
		return nil, perr
	}
	list, err := a.ListWatchdogsForActor(ctx, actor, args.TargetAgentID)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"watchdogs": list}, nil
}

func toolWatchdogUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		WatchdogID   string  `json:"watchdogId"`
		Name         *string `json:"name"`
		Message      *string `json:"message"`
		Cron         *string `json:"cron"`
		At           *string `json:"at"`
		AfterSeconds *int    `json:"afterSeconds"`
		ExpiresAt    *string `json:"expiresAt"`
		Paused       *bool   `json:"paused"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	actor, perr := loadIssueActor(ctx, a.store, agentID)
	if perr != nil {
		return nil, perr
	}
	current, found, err := a.store.GetWatchdog(ctx, args.WatchdogID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("watchdog not found")
	}
	in := BuildWatchdogUpdateInput(current, args.WatchdogID, args.Name, args.Message, args.Cron, args.At, args.ExpiresAt, args.AfterSeconds, args.Paused)
	after, err := a.UpdateWatchdogForActor(ctx, actor, in)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"watchdog": after}, nil
}

func toolWatchdogCancel(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		WatchdogID string `json:"watchdogId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	actor, perr := loadIssueActor(ctx, a.store, agentID)
	if perr != nil {
		return nil, perr
	}
	if _, err := a.CancelWatchdogForActor(ctx, actor, args.WatchdogID); err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"watchdogId": args.WatchdogID, "cancelled": true}, nil
}
