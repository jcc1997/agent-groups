package app

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/shared"
)

// #54 C2a: the three compact tools. All of them land in requestCompact (the
// shared state machine in compact_intent.go) and return the current intent
// state immediately — none waits for the runtime compaction to finish (codex
// compaction can take minutes; the requester gets an agent.compact notice).
func registerCompactTools() {
	registerTool("agent_compact", "对某个 Leader 发起一次上下文压缩（compact）。仅 cos 可调用；目标必须是 leader（不能是 cos/niuma），越权/非 Leader 返回 FORBIDDEN+hint。目标 idle 时立即开始（state=running）；busy（running/starting/stalled/error 等）时只排队（state=queued），等它下一次 idle 执行，不打断当前回合。工具立刻返回当前 intent 状态，不等压缩完成（完成后给发起者发 agent.compact notice）。失败保留原 session、不自动重试。", `{
		"type":"object","properties":{"agentId":{"type":"string","description":"目标 leader 的 agentId"}},"required":["agentId"],"additionalProperties":false}`, toolAgentCompact)

	registerTool("worker_compact", "对自己名下的一个 Niuma 发起一次上下文压缩（compact）。仅 leader 可调用；只能操作自己名下的 Niuma（别家/非 Niuma 一律拒绝并给 hint）。目标 idle 时立即开始（state=running）；busy 时只排队（state=queued），等它下一次 idle 执行，不打断当前回合。工具立刻返回当前 intent 状态，不等压缩完成（完成后给发起者发 agent.compact notice）。失败保留原 session、不自动重试。", `{
		"type":"object","properties":{"agentId":{"type":"string","description":"自己名下 Niuma 的 agentId"}},"required":["agentId"],"additionalProperties":false}`, toolWorkerCompact)

	registerTool("agent_request_compact", "请求对自己当前的会话上下文做一次压缩（compact）。任意 agent 可调用，无参数，只能对自己发起。目标 idle 时立即开始（state=running）；busy 时只排队（state=queued），等它下一次 idle 执行，不打断当前回合。工具立刻返回当前 intent 状态，不等压缩完成（完成后发 agent.compact notice）。失败保留原 session、不自动重试。", `{"type":"object","properties":{},"additionalProperties":false}`, toolAgentRequestCompact)
}

// toolAgentCompact handles agent_compact: CoS -> Leader only.
func toolAgentCompact(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	targetID, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	target, terr := a.loadAgentForAdmin(ctx, targetID)
	if terr != nil {
		return nil, terr
	}
	if target.Role != shared.RoleLeader {
		return nil, shared.Forbidden("agent_compact only targets a leader").
			WithHint("agent_compact 只能由 CoS 对 Leader 调用；对 Niuma 请让它的 Leader 用 worker_compact；Agent 自我压缩用 agent_request_compact")
	}
	return a.executeCompactRequest(ctx, target.ID, actor.ID)
}

// toolWorkerCompact handles worker_compact: Leader -> its own Niuma only.
func toolWorkerCompact(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	targetID, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	actor, niuma, err := loadOwnedNiuma(ctx, a, agentID, targetID, "worker_compact")
	if err != nil {
		return nil, withWorkerCompactHint(err)
	}
	return a.executeCompactRequest(ctx, niuma.ID, actor.ID)
}

// toolAgentRequestCompact handles agent_request_compact: any agent, no args,
// always targets the caller itself.
func toolAgentRequestCompact(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct{}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	return a.executeCompactRequest(ctx, actor.ID, actor.ID)
}

// executeCompactRequest is the shared tool-side wrapper around requestCompact.
func (a *App) executeCompactRequest(ctx context.Context, targetID, requestedBy string) (any, error) {
	intent, err := a.requestCompact(ctx, targetID, requestedBy)
	if err != nil {
		return nil, err
	}
	return compactIntentResult(targetID, intent), nil
}

// withWorkerCompactHint attaches an actionable hint to a worker_compact
// authorization/lookup failure (cross-leader, non-niuma, wrong role).
func withWorkerCompactHint(err error) error {
	se, ok := shared.AsError(err)
	if !ok {
		return err
	}
	switch se.Code {
	case shared.CodeToolForbidden, shared.CodeForbidden, shared.CodeNotFound:
		return se.WithHint("worker_compact 只能由 Leader 对自己名下的 Niuma 调用；跨 Leader 或非 Niuma 一律拒绝；CoS 对 Leader 用 agent_compact，Agent 自我压缩用 agent_request_compact")
	}
	return err
}
