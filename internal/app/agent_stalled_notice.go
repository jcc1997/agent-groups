package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// noticeKindAgentStalled is the additive notice kind for an agent whose turn
// was interrupted by a retryable timeout (S3 of #42). It is intentionally
// distinct from agent.error: the agent is recoverable/stalled, not terminal.
const noticeKindAgentStalled = "agent.stalled"

// agentStalledNoticeHint is the recipient-facing recovery hint on
// agent.stalled notices. It names only tools the recipient can actually call
// and states explicitly that nothing is retried/continued automatically.
func agentStalledNoticeHint(targetRole, recipientRole string) string {
	switch {
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleLeader:
		return "你名下 Niuma 的回合被超时打断（不自动重试/续跑）：先用 worker_list 看它的 lastError 和配置；用 worker_continue 让它继续（stalled 时先等，或 worker_stop/worker_restart 重启）；要换节点/权限/凭据找 CoS。"
	case targetRole == shared.RoleLeader && recipientRole == shared.RoleCoS:
		return "该 Leader 的回合被超时打断（不自动重试/续跑）：先用 agent_get 看它的 lastError 和配置；用 agent_continue 让它继续，或先 agent_restart 重启。"
	default:
		return "回合被超时打断（不自动重试/续跑）：按管理链查看 lastError 后自行决定是否恢复。"
	}
}

// stalledNoticeRecipients returns who is notified when an agent is
// interrupted by a retryable timeout:
//   - Niuma -> its Leader only (never CoS);
//   - Leader -> CoS;
//   - CoS -> none (its page reads the agent view/SSE directly).
func (a *App) stalledNoticeRecipients(ctx context.Context, agent shared.Agent) []string {
	switch agent.Role {
	case shared.RoleNiuma:
		if agent.LeaderID == "" || agent.LeaderID == agent.ID {
			return nil
		}
		return []string{agent.LeaderID}
	case shared.RoleLeader:
		if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found &&
			cos.Status != shared.AgentArchived && cos.ID != agent.ID {
			return []string{cos.ID}
		}
	}
	return nil
}

// maybeSendStalledNotice sends one durable agent.stalled notice to the
// interrupted agent's manager when a retryable-timeout turn.finished left the
// agent stalled. It dedupes by TurnID (the same interrupted turn notifies at
// most once) and never restarts/retries anything: recovery stays with the
// management chain.
func (a *App) maybeSendStalledNotice(ctx context.Context, agentID string, ev runtime.Event) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" || !isTimeoutTurnEnd(ev) {
		return
	}
	turnID := strings.TrimSpace(ev.TurnID)
	if a.stalledNoticeAlreadySent(agentID, turnID) {
		return
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return
	}
	recipients := a.stalledNoticeRecipients(ctx, agent)
	if len(recipients) == 0 {
		return
	}
	at := nowString()
	message := agent.Name + " 的回合被超时打断（未自动重试），停在 stalled"
	inserted := false
	seen := map[string]bool{}
	for _, recipientID := range recipients {
		if recipientID == "" || seen[recipientID] || recipientID == agent.ID {
			continue
		}
		seen[recipientID] = true
		recipientRole := shared.RoleCoS
		if agent.Role == shared.RoleNiuma && recipientID == agent.LeaderID {
			recipientRole = shared.RoleLeader
		}
		payload := map[string]any{
			"agentId":   agent.ID,
			"agentName": agent.Name,
			"role":      agent.Role,
			"code":      ev.ErrorCode,
			"message":   message,
			"hint":      agentStalledNoticeHint(agent.Role, recipientRole),
			"at":        at,
		}
		if turnID != "" {
			payload["turnId"] = turnID
		}
		raw, _ := json.Marshal(payload)
		notice := shared.Notice{
			ID:        id.New("not"),
			AgentID:   recipientID,
			Kind:      noticeKindAgentStalled,
			Payload:   raw,
			Priority:  1,
			Status:    shared.NoticePending,
			CreatedAt: at,
		}
		if err := a.store.InsertNotice(ctx, notice); err != nil {
			a.log.Warn("agent.stalled notice insert failed",
				"agentId", agent.ID, "recipientId", recipientID, "error", err)
			continue
		}
		inserted = true
		if a.dispatcher != nil {
			a.dispatcher.enqueueNotices(recipientID)
		}
		a.audit(ctx, a.store, "system", "agent.stalled_notice", agent.ID, map[string]any{
			"agentId":     agent.ID,
			"recipientId": recipientID,
			"code":        ev.ErrorCode,
			"turnId":      turnID,
		})
	}
	if inserted {
		a.markStalledNoticeSent(agentID, turnID)
	}
}

// stalledNoticeAlreadySent reports whether this interrupted turn was already
// notified for agentID. Presence in the map matters: an empty TurnID (adapter
// omitted it) is still deduped until recovery clears the entry.
func (a *App) stalledNoticeAlreadySent(agentID, turnID string) bool {
	a.stalledNoticeMu.Lock()
	defer a.stalledNoticeMu.Unlock()
	last, ok := a.stalledNotifiedTurnIDs[agentID]
	return ok && last == strings.TrimSpace(turnID)
}

func (a *App) markStalledNoticeSent(agentID, turnID string) {
	a.stalledNoticeMu.Lock()
	if a.stalledNotifiedTurnIDs == nil {
		a.stalledNotifiedTurnIDs = map[string]string{}
	}
	a.stalledNotifiedTurnIDs[agentID] = strings.TrimSpace(turnID)
	a.stalledNoticeMu.Unlock()
}

// clearStalledNoticeDedup drops the per-agent dedup entry on recovery so a
// later interruption (a new TurnID) can notify again.
func (a *App) clearStalledNoticeDedup(agentID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	a.stalledNoticeMu.Lock()
	delete(a.stalledNotifiedTurnIDs, agentID)
	a.stalledNoticeMu.Unlock()
}
