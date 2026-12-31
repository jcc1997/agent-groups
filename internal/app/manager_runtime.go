package app

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// Manager runtime controls (2026-12-27): every agent has one manager — a
// niuma is managed by its leader, a leader by the CoS, and the CoS by the
// boss. The manager owns the full runtime lifecycle of its direct report:
// inspect, configure, start, stop, restart, continue, reset session and
// archive. Runtime-level transient retries stay in the supervisor; manager
// actions are always explicit, audited and never auto-replay old messages.

const continueNoteMaxRunes = 1000

// managerStartAgent starts an agent if it is not already idle/running and
// returns the current agent unchanged in those active states (idempotent).
// starting/stalled/created/stopped go through the normal start path, so a
// stalled runtime is re-spawned on the same session and a lost process is
// recovered. An error agent is stopped and started through the normal
// recovery path.
func (a *App) managerStartAgent(ctx context.Context, agentID string) (shared.Agent, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	switch agent.Status {
	case shared.AgentArchived:
		return shared.Agent{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be started; create a new agent instead")
	case shared.AgentIdle, shared.AgentRunning:
		return agent, nil
	case shared.AgentError:
		if _, serr := a.stopAgentLocked(ctx, agentID); serr != nil {
			return shared.Agent{}, serr
		}
		return a.startAgent(ctx, agentID, recoveryActionRetry, true)
	default:
		return a.startAgent(ctx, agentID, recoveryActionRetry, a.hasUnresolvedErrorEpisode(ctx, agentID))
	}
}

// agentContinueReminderText is the system reminder delivered to the target
// runtime by a manager continue action. It asks the agent to resume its
// interrupted/unfinished work and allows an explicit no_reply when there is
// nothing left to do.
func agentContinueReminderText(note string) string {
	text := "你的管理者请你继续之前被打断或未完成的工作。"
	if note != "" {
		text += "管理者说明：" + note + "。"
	}
	text += "请结合当前上下文和未完成任务继续推进；如果确实没有未完成事项，请调用 no_reply(reason) 说明。"
	return text
}

func normalizeContinueNote(note string) (string, *shared.Error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > continueNoteMaxRunes {
		return "", shared.BadArg("note is too long (max 1000 characters)")
	}
	return note, nil
}

// continueNoteTaskPrefix marks a task note that came from a worker_continue
// note so readers can tell it apart from ordinary task_note entries.
const continueNoteTaskPrefix = "worker_continue note: "

// recordWorkerContinueNote makes a manager's worker_continue note visible
// beyond the continue reminder (feedback #86 T4). Preferred target: the niuma's
// current in_progress task, recorded as a task_notes row. When no in_progress
// task exists it falls back to the niuma's latest blocked task, and finally to
// an audit-only record so the note is never dropped silently. Best-effort: any
// failure is logged and swallowed; it must never block or roll back the
// continue itself. It returns the recorded task id (or "audit" for the audit
// fallback) and the task note id when one was written.
func (a *App) recordWorkerContinueNote(ctx context.Context, actor, target shared.Agent, note string) (recorded, noteID string) {
	if strings.TrimSpace(note) == "" {
		return "", ""
	}
	tasks, err := a.store.ListTasksByOwner(ctx, target.ID)
	if err != nil {
		a.log.Warn("worker_continue note: list tasks failed", "agentId", target.ID, "error", err)
		return "", ""
	}
	var chosen *shared.Task
	for i := range tasks {
		if tasks[i].Status == shared.TaskInProgress {
			chosen = &tasks[i]
			break
		}
	}
	if chosen == nil {
		for i := range tasks {
			if tasks[i].Status == shared.TaskBlocked {
				chosen = &tasks[i]
				break
			}
		}
	}
	if chosen != nil {
		row := shared.TaskNote{
			ID:        id.New("tnote"),
			TaskID:    chosen.ID,
			AuthorID:  actor.ID,
			Text:      continueNoteTaskPrefix + note,
			CreatedAt: nowString(),
		}
		if ierr := a.store.InsertTaskNote(ctx, row); ierr != nil {
			a.log.Warn("worker_continue note: task note insert failed", "taskId", chosen.ID, "error", ierr)
			return "", ""
		}
		// Mirror the task_note tool's audit (target = task id) so the note also
		// shows up in the issue change feed.
		a.audit(ctx, a.store, actor.ID, "task.note", chosen.ID, map[string]any{
			"noteId": row.ID, "via": "worker_continue",
		})
		return chosen.ID, row.ID
	}
	// No task to attach the note to: keep a queryable audit record instead of
	// dropping it silently.
	a.audit(ctx, a.store, actor.ID, "agent.continue.note", target.ID, map[string]any{
		"note": note, "via": "worker_continue",
	})
	return "audit", ""
}

// loadOwnedNiuma resolves the caller and one niuma it owns (leader-only).
func loadOwnedNiuma(ctx context.Context, a *App, actorID, niumaID, tool string) (shared.Agent, shared.Agent, error) {
	actor, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return shared.Agent{}, shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.Agent{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	if actor.Role != shared.RoleLeader {
		return shared.Agent{}, shared.Agent{}, shared.ForbiddenTool(tool + " is leader-only")
	}
	niuma, found, err := a.store.GetAgent(ctx, strings.TrimSpace(niumaID))
	if err != nil {
		return shared.Agent{}, shared.Agent{}, internal(err)
	}
	if !found || niuma.Role != shared.RoleNiuma {
		return shared.Agent{}, shared.Agent{}, shared.NotFound("niuma not found")
	}
	if niuma.LeaderID != actorID {
		return shared.Agent{}, shared.Agent{}, shared.Forbidden("niuma belongs to another leader")
	}
	return actor, niuma, nil
}

// loadCoSManagedTarget loads a target for a CoS management action. The CoS is
// a singleton managed by the boss and is rejected here.
func loadCoSManagedTarget(ctx context.Context, a *App, targetID string) (shared.Agent, error) {
	target, err := a.loadAgentForAdmin(ctx, strings.TrimSpace(targetID))
	if err != nil {
		return shared.Agent{}, err
	}
	if target.Role == shared.RoleCoS {
		return shared.Agent{}, shared.Forbidden("the cos is managed outside agent_* lifecycle tools").
			WithHint("use the management control plane to manage the cos")
	}
	return target, nil
}

// continueManagedAgent resumes an agent after a manager fixed its runtime or
// wants it to pick up interrupted work. It is shared by worker_continue
// (leader -> own niuma) and agent_continue (CoS -> leader, plus CoS admin
// fallback). Callers must already have enforced the tool-family boundary; the
// management-chain check is repeated here as defense in depth.
func (a *App) continueManagedAgent(ctx context.Context, actor, target shared.Agent, note string) (shared.AgentDetail, error) {
	unlock := a.lockAgentLifecycle(target.ID)
	defer unlock()
	// Re-read under the lifecycle lock: callers loaded the target while another
	// start/stop/archive may have been in flight.
	fresh, lerr := a.loadAgentForAdmin(ctx, target.ID)
	if lerr != nil {
		return shared.AgentDetail{}, lerr
	}
	target = fresh
	if actor.Role == shared.RoleCoS {
		if target.Role == shared.RoleCoS {
			return shared.AgentDetail{}, shared.Forbidden("the cos is managed outside agent_* lifecycle tools").
				WithHint("use the management control plane to manage the cos")
		}
	} else if actor.Role == shared.RoleLeader {
		if target.Role != shared.RoleNiuma {
			return shared.AgentDetail{}, shared.Forbidden("leader can only continue its own niuma")
		}
		if target.LeaderID != actor.ID {
			return shared.AgentDetail{}, shared.Forbidden("niuma belongs to another leader")
		}
	} else {
		return shared.AgentDetail{}, shared.ForbiddenTool("only a manager can continue an agent").
			WithHint("leader continues its own niuma; cos continues leaders")
	}

	previous := target.Status
	noteRunes := utf8.RuneCountInString(note)
	started := false
	// Failed recovery attempts after a state check passed are audited just
	// like agent.restart / agent.reset_session; rejected state checks are not.
	failed := func(err error) (shared.AgentDetail, error) {
		a.audit(ctx, a.store, actor.ID, "agent.continue", target.ID, map[string]any{
			"previousStatus": previous,
			"started":        false,
			"targetRole":     target.Role,
			"noteLength":     noteRunes,
			"result":         recoveryResultFailed,
		})
		return shared.AgentDetail{}, err
	}
	switch target.Status {
	case shared.AgentArchived:
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be continued; create a new agent instead")
	case shared.AgentRunning, shared.AgentStarting, shared.AgentStalled:
		return shared.AgentDetail{}, shared.Conflict("agent is " + target.Status + "; cannot continue while a turn is active").
			WithHint("wait for the current turn to finish, or stop/restart the agent explicitly")
	case shared.AgentError:
		if _, serr := a.stopAgentLocked(ctx, target.ID); serr != nil {
			return failed(serr)
		}
		if _, serr := a.startAgent(ctx, target.ID, recoveryActionContinue, true); serr != nil {
			return failed(serr)
		}
		started = true
	case shared.AgentStopped, shared.AgentCreated:
		if _, serr := a.startAgent(ctx, target.ID, recoveryActionContinue, a.hasUnresolvedErrorEpisode(ctx, target.ID)); serr != nil {
			return failed(serr)
		}
		started = true
	case shared.AgentIdle:
		// Already running and idle: just deliver the continue reminder.
	default:
		return shared.AgentDetail{}, shared.Conflict("agent is " + target.Status + "; continue is not supported in this state")
	}

	a.enqueueSystemReminder(target.ID, agentContinueReminderText(note))
	if !started && a.hasUnresolvedErrorEpisode(ctx, target.ID) {
		a.recordRecoveryAttempt(ctx, target.ID, recoveryActionContinue, recoveryResultOK, true)
	}
	a.audit(ctx, a.store, actor.ID, "agent.continue", target.ID, map[string]any{
		"previousStatus": previous,
		"started":        started,
		"targetRole":     target.Role,
		"noteLength":     noteRunes,
		"result":         recoveryResultOK,
	})
	return a.GetAgentDetail(ctx, target.ID)
}

func decodeAgentIDArg(raw json.RawMessage) (string, *shared.Error) {
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return "", derr
	}
	target := strings.TrimSpace(args.AgentID)
	if target == "" {
		return "", shared.BadArg("agentId is required")
	}
	return target, nil
}

// ----- tool handlers -----

func toolWorkerStart(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	target, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	_, niuma, err := loadOwnedNiuma(ctx, a, agentID, target, "worker_start")
	if err != nil {
		return nil, err
	}
	agent, serr := a.managerStartAgent(ctx, niuma.ID)
	if serr != nil {
		return nil, serr
	}
	a.audit(ctx, a.store, agentID, "agent.start", niuma.ID, map[string]any{
		"status": agent.Status, "runtime": agent.Runtime, "via": "worker_start",
	})
	agent = a.decorateAgent(ctx, agent)
	return map[string]any{"agent": compactAgent(agent), "status": agent.Status}, nil
}

func toolWorkerRestart(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	target, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	_, niuma, err := loadOwnedNiuma(ctx, a, agentID, target, "worker_restart")
	if err != nil {
		return nil, err
	}
	detail, serr := a.RestartAgent(ctx, agentID, niuma.ID)
	if serr != nil {
		return nil, serr
	}
	return map[string]any{"agent": compactAgent(detail.Agent), "status": detail.Agent.Status}, nil
}

func toolWorkerContinue(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		AgentID string `json:"agentId"`
		Note    string `json:"note"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	target := strings.TrimSpace(args.AgentID)
	if target == "" {
		return nil, shared.BadArg("agentId is required")
	}
	note, derr := normalizeContinueNote(args.Note)
	if derr != nil {
		return nil, derr
	}
	actor, niuma, err := loadOwnedNiuma(ctx, a, agentID, target, "worker_continue")
	if err != nil {
		return nil, err
	}
	detail, serr := a.continueManagedAgent(ctx, actor, niuma, note)
	if serr != nil {
		return nil, serr
	}
	out := map[string]any{
		"agent": compactAgent(detail.Agent), "status": detail.Agent.Status, "continued": true,
	}
	// Feedback #86 T4: also record the note where task/issue readers can find
	// it. Best-effort only — recording failure never blocks the continue.
	if recorded, noteID := a.recordWorkerContinueNote(ctx, actor, niuma, note); recorded != "" {
		out["noteRecorded"] = recorded
		if noteID != "" {
			out["noteId"] = noteID
		}
	}
	return out, nil
}

func toolWorkerResetSession(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	target, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	_, niuma, err := loadOwnedNiuma(ctx, a, agentID, target, "worker_reset_session")
	if err != nil {
		return nil, err
	}
	detail, serr := a.ResetAgentSession(ctx, agentID, niuma.ID)
	if serr != nil {
		return nil, serr
	}
	return map[string]any{"agent": compactAgent(detail.Agent), "status": detail.Agent.Status}, nil
}

func toolWorkerArchive(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	target, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	_, niuma, err := loadOwnedNiuma(ctx, a, agentID, target, "worker_archive")
	if err != nil {
		return nil, err
	}
	agent, serr := a.DeleteAgent(ctx, agentID, niuma.ID)
	if serr != nil {
		return nil, serr
	}
	agent = a.decorateAgent(ctx, agent)
	return map[string]any{"agent": compactAgent(agent), "archived": true}, nil
}

func toolAgentRestart(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	targetID, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	target, terr := loadCoSManagedTarget(ctx, a, targetID)
	if terr != nil {
		return nil, terr
	}
	detail, serr := a.RestartAgent(ctx, actor.ID, target.ID)
	if serr != nil {
		return nil, serr
	}
	return map[string]any{"agent": adminAgentView(detail.Agent), "status": detail.Agent.Status}, nil
}

func toolAgentContinue(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		AgentID string `json:"agentId"`
		Note    string `json:"note"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	targetID := strings.TrimSpace(args.AgentID)
	if targetID == "" {
		return nil, shared.BadArg("agentId is required")
	}
	note, derr := normalizeContinueNote(args.Note)
	if derr != nil {
		return nil, derr
	}
	target, terr := loadCoSManagedTarget(ctx, a, targetID)
	if terr != nil {
		return nil, terr
	}
	detail, serr := a.continueManagedAgent(ctx, actor, target, note)
	if serr != nil {
		return nil, serr
	}
	return map[string]any{
		"agent": adminAgentView(detail.Agent), "status": detail.Agent.Status, "continued": true,
	}, nil
}

func toolAgentResetSession(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	targetID, derr := decodeAgentIDArg(raw)
	if derr != nil {
		return nil, derr
	}
	target, terr := loadCoSManagedTarget(ctx, a, targetID)
	if terr != nil {
		return nil, terr
	}
	detail, serr := a.ResetAgentSession(ctx, actor.ID, target.ID)
	if serr != nil {
		return nil, serr
	}
	return map[string]any{"agent": adminAgentView(detail.Agent), "status": detail.Agent.Status}, nil
}
