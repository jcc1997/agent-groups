package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// Durable structured error episodes (#75) and agent.error alerts (PRD 4.12).
//
// Episode semantics:
//   - entering status=error opens one row; duplicate/same-kind+code runtime
//     errors inside the same unresolved episode do not open another row and do
//     not resend alerts;
//   - a different kind or explicit code opens a new row;
//   - attempts starts at 1 for the initial failure and increments by one for
//     every recovery attempt (retry/restart/continue/start/switch_model/reset_session/
//     auto_reconcile);
//   - recovery_action/recovery_result record the latest attempt; a successful
//     recovery fills recovered_at.

const (
	recoveryActionRetry         = "retry"
	recoveryActionRestart       = "restart"
	recoveryActionContinue      = "continue"
	recoveryActionSwitchModel   = "switch_model"
	recoveryActionResetSession  = "reset_session"
	recoveryActionAutoReconcile = "auto_reconcile"

	recoveryResultOK     = "ok"
	recoveryResultFailed = "failed"
)

// recordErrorEpisode records an error entering status=error into the durable
// episode table and sends the per-episode agent.error Notice. It returns the
// episode and whether a new row/alert was created.
func (a *App) recordErrorEpisode(ctx context.Context, agentID, message, code string) (shared.AgentErrorEvent, bool) {
	agentID = strings.TrimSpace(agentID)
	message = strings.TrimSpace(message)
	if agentID == "" {
		return shared.AgentErrorEvent{}, false
	}
	message = truncateRunes(message, maxMessageRunes)
	code = strings.TrimSpace(code)
	kind := classifyLastErrorKind(code)
	at := nowString()

	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return shared.AgentErrorEvent{}, false
	}
	if latest, ok, lerr := a.store.GetLatestAgentErrorEvent(ctx, agentID); lerr == nil && ok && latest.RecoveredAt == "" {
		if latest.Kind == kind && latest.Code == code {
			return latest, false
		}
	}
	ev := shared.AgentErrorEvent{
		ID:       id.New("err"),
		AgentID:  agentID,
		Role:     agent.Role,
		Runtime:  agent.Runtime,
		Model:    agent.Model,
		NodeID:   agent.NodeID,
		Kind:     kind,
		Code:     code,
		Message:  message,
		At:       at,
		Attempts: 1,
	}
	if err := a.store.InsertAgentErrorEvent(ctx, ev); err != nil {
		a.log.Warn("insert agent error event failed", "agentId", agentID, "error", err)
		return shared.AgentErrorEvent{}, false
	}
	a.sendAgentErrorNotices(ctx, agent, ev)
	return ev, true
}

// recordRecoveryFailure records a failed recovery attempt without opening a
// new episode/Notice while an unresolved episode already exists: the existing
// row is updated to the latest error kind/code/message (attempts/action are
// then recorded by recordRecoveryAttempt). If the agent truly has no open
// episode, it falls back to the normal entry path.
func (a *App) recordRecoveryFailure(ctx context.Context, agentID, message, code string) {
	agentID = strings.TrimSpace(agentID)
	message = strings.TrimSpace(message)
	if agentID == "" {
		return
	}
	message = truncateRunes(message, maxMessageRunes)
	code = strings.TrimSpace(code)
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agentID)
	if err == nil && ok && latest.RecoveredAt == "" {
		kind := classifyLastErrorKind(code)
		latest.Kind = kind
		latest.Code = code
		latest.Message = message
		latest.At = nowString()
		if agent, found, aerr := a.store.GetAgent(ctx, agentID); aerr == nil && found {
			latest.Runtime = agent.Runtime
			latest.Model = agent.Model
			latest.NodeID = agent.NodeID
		}
		if uerr := a.store.UpdateAgentErrorEvent(ctx, latest); uerr != nil {
			a.log.Warn("update agent error event failed", "agentId", agentID, "eventId", latest.ID, "error", uerr)
		}
		return
	}
	a.recordErrorEpisode(ctx, agentID, message, code)
}

// recordRecoveryAttempt updates the latest unresolved episode with one
// recovery attempt (attempts +1, latest action/result, recovered_at on success).
// It is a no-op when the agent has no unresolved episode.
func (a *App) recordRecoveryAttempt(ctx context.Context, agentID, action, result string, recovered bool) {
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agentID)
	if err != nil || !ok || latest.RecoveredAt != "" {
		return
	}
	latest.Attempts++
	if strings.TrimSpace(action) != "" {
		latest.RecoveryAction = action
	}
	latest.RecoveryResult = result
	if recovered {
		latest.RecoveredAt = nowString()
	}
	if err := a.store.UpdateAgentErrorEvent(ctx, latest); err != nil {
		a.log.Warn("update agent error event failed", "agentId", agentID, "eventId", latest.ID, "error", err)
	}
}

// agentErrorNoticeHint is the recipient-facing hint on agent.error notices.
// It keeps only the event fact, the management-chain owner and a short skill
// reference (Niuma -> Leader -> CoS); the recovery steps (tools, permissions,
// no skipping levels) live in the role prompts and skills, not here. Payload
// structured fields and the readable message are unchanged. An init-timeout
// episode (#82 W3) adds only the likely cause (host load / slow start) and
// that the platform never auto-retries.
func agentErrorNoticeHint(kind, targetRole, recipientRole string) string {
	initTimeout := kind == "init_timeout"
	switch {
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleLeader:
		if initTimeout {
			return "你名下 Niuma 启动超时（codex app-server initialize 超时，多半是节点负载高/启动慢；平台不自动重试）。按管理链和 lead-niuma skill 的「Niuma 出错」处理。"
		}
		return "你名下 Niuma 出错。按管理链和 lead-niuma skill 的「Niuma 出错」处理。"
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleCoS:
		if initTimeout {
			return "已通知它的 Leader 处理（Niuma 启动超时：codex app-server initialize 超时，多半是节点负载高/启动慢；平台不自动重试）。仅在该 Leader 需要协助或无法处理时，按 talk-to-leaders skill 的「Niuma 出错」兜底。"
		}
		return "已通知它的 Leader 处理。仅在该 Leader 需要协助或无法处理时，按 talk-to-leaders skill 的「Niuma 出错」兜底。"
	case targetRole == shared.RoleLeader && recipientRole == shared.RoleCoS:
		if initTimeout {
			return "按管理链由你处理（Leader 启动超时：codex app-server initialize 超时，多半是节点负载高/启动慢；平台不自动重试）。见 talk-to-leaders skill 的「Leader 没回 / 出错」。"
		}
		return "按管理链由你处理。见 talk-to-leaders skill 的「Leader 没回 / 出错」。"
	default:
		return "按管理链和你的 skill 处理（Niuma 找 Leader，Leader 找 CoS）。"
	}
}

// sendAgentErrorNotices sends one durable agent.error Notice per recipient:
//   - niuma error -> its leader + CoS;
//   - leader error -> CoS only;
//   - CoS error -> none (its page reads the agent view/SSE directly).
func (a *App) sendAgentErrorNotices(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) {
	recipients := make([]string, 0, 2)
	switch agent.Role {
	case shared.RoleNiuma:
		if agent.LeaderID != "" {
			recipients = append(recipients, agent.LeaderID)
		}
		if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.Status != shared.AgentArchived {
			recipients = append(recipients, cos.ID)
		}
	case shared.RoleLeader:
		if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.Status != shared.AgentArchived {
			recipients = append(recipients, cos.ID)
		}
	default:
		return
	}
	if len(recipients) == 0 {
		return
	}
	nodeName := ""
	if ev.NodeID != "" {
		if node, found, err := a.store.GetNode(ctx, ev.NodeID); err == nil && found {
			nodeName = node.Name
		}
	}
	readable := agent.Name + " 出错了"
	if ev.Kind == "model_unavailable" {
		model := ev.Model
		if model == "" {
			model = "（未设置）"
		}
		readable += "：模型 " + model + " 不可用"
	} else {
		readable += "：错误类别 " + ev.Kind
	}
	if ev.Message != "" {
		readable += "（" + ev.Message + "）"
	}
	seen := map[string]bool{}
	for _, recipientID := range recipients {
		if recipientID == "" || seen[recipientID] || recipientID == agent.ID {
			continue
		}
		seen[recipientID] = true
		role := shared.RoleCoS
		if agent.Role == shared.RoleNiuma && recipientID == agent.LeaderID {
			role = shared.RoleLeader
		}
		// Hint is per-notice (per-recipient): the same episode tells a Leader
		// to handle its Niuma and tells CoS to handle a Leader (or to assist
		// the Leader for a Niuma); steps live in the role prompt/skill.
		payload := map[string]any{
			"agentId":   ev.AgentID,
			"agentName": agent.Name,
			"role":      ev.Role,
			"kind":      ev.Kind,
			"code":      ev.Code,
			"model":     ev.Model,
			"runtime":   ev.Runtime,
			"nodeId":    ev.NodeID,
			"nodeName":  nodeName,
			"at":        ev.At,
			"message":   readable,
			"hint":      agentErrorNoticeHint(ev.Kind, agent.Role, role),
		}
		raw, _ := json.Marshal(payload)
		notice := shared.Notice{
			ID:        id.New("not"),
			AgentID:   recipientID,
			Kind:      "agent.error",
			Payload:   raw,
			Priority:  1,
			Status:    shared.NoticePending,
			CreatedAt: ev.At,
		}
		if err := a.store.InsertNotice(ctx, notice); err != nil {
			a.log.Warn("agent.error notice insert failed", "agentId", agent.ID, "recipientId", recipientID, "error", err)
			continue
		}
		if a.dispatcher != nil {
			a.dispatcher.enqueueNotices(recipientID)
		}
	}
}

// ListAgentErrorEvents implements GET /api/v1/agents/{id}/error-events.
func (a *App) ListAgentErrorEvents(ctx context.Context, agentID string, limit int) ([]shared.AgentErrorEvent, error) {
	if _, err := a.loadAgentForAdmin(ctx, agentID); err != nil {
		return nil, err
	}
	events, err := a.store.ListAgentErrorEvents(ctx, agentID, limit)
	if err != nil {
		return nil, internal(err)
	}
	return events, nil
}

// recordSwitchModelAttempt records a PATCH runtime/model change during an
// unresolved error episode (attempts +1, action=switch_model, result ok but not
// yet recovered) and audits from→to. The actual recovery is confirmed by the
// following restart/retry/start.
func (a *App) recordSwitchModelAttempt(ctx context.Context, actorID string, agent shared.Agent, oldRuntime, oldModel, newRuntime, newModel string) {
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agent.ID)
	if err != nil || !ok || latest.RecoveredAt != "" {
		return
	}
	a.recordRecoveryAttempt(ctx, agent.ID, recoveryActionSwitchModel, recoveryResultOK, false)
	a.audit(ctx, a.store, actorID, "agent.switch_model", agent.ID, map[string]any{
		"from":         map[string]any{"runtime": oldRuntime, "model": oldModel},
		"to":           map[string]any{"runtime": newRuntime, "model": newModel},
		"fromRuntime":  oldRuntime,
		"fromModel":    oldModel,
		"toRuntime":    newRuntime,
		"toModel":      newModel,
		"errorEventId": latest.ID,
		"errorKind":    latest.Kind,
		"errorCode":    latest.Code,
	})
}

// isNonRecoverableCode reports explicit codes that must never be auto
// reconciled even if an event wrongly carries ErrorRecoverable=true.
func isNonRecoverableCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case runtime.CodeModelUnavailable, runtime.CodeAuthRequired, "TURN_TIMEOUT_ESCALATED",
		shared.CodeNodeOffline, shared.CodeRuntimeUnavailable, shared.CodeRuntimeConfigRequired,
		runtime.CodeRuntimeNotFound, runtime.CodeRuntimeVersionUnsupported,
		runtime.CodeSpawnFailed, runtime.CodeReadyTimeout:
		return true
	}
	return false
}

// hasUnresolvedErrorEpisode reports whether the latest episode is still open.
func (a *App) hasUnresolvedErrorEpisode(ctx context.Context, agentID string) bool {
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agentID)
	return err == nil && ok && latest.RecoveredAt == ""
}
