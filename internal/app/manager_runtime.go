package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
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

// maxBatchAgentIDs caps one agent_continue/agent_restart agentIds batch after
// dedupe. The CoS acts explicitly per id; this is a guardrail, not auto-recovery.
const maxBatchAgentIDs = 20

// parseAgentBatchTargets validates the single-vs-batch target arguments shared
// by agent_continue and agent_restart:
//   - agentId and agentIds together -> BAD_ARG;
//   - neither -> BAD_ARG;
//   - agentIds present but empty (or only blank ids) -> BAD_ARG;
//   - duplicate ids are collapsed; more than maxBatchAgentIDs after dedupe -> BAD_ARG.
//
// It returns the ordered, deduped ids and whether the call was a batch.
func parseAgentBatchTargets(agentID string, agentIDs *[]string) ([]string, bool, *shared.Error) {
	single := strings.TrimSpace(agentID)
	if single != "" && agentIDs != nil {
		return nil, false, shared.BadArg("agentId and agentIds are mutually exclusive")
	}
	if single != "" {
		return []string{single}, false, nil
	}
	if agentIDs == nil {
		return nil, false, shared.BadArg("agentId or agentIds is required")
	}
	if len(*agentIDs) == 0 {
		return nil, false, shared.BadArg("agentIds must not be empty")
	}
	seen := make(map[string]bool, len(*agentIDs))
	out := make([]string, 0, len(*agentIDs))
	for _, raw := range *agentIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, false, shared.BadArg("agentIds must contain at least one id")
	}
	if len(out) > maxBatchAgentIDs {
		return nil, false, shared.BadArg(fmt.Sprintf("too many agentIds (max %d)", maxBatchAgentIDs))
	}
	return out, true, nil
}

// agentBatchErrorEntry splits a per-target error into the results[] item and
// the failed[] item shared by the batch recovery tools.
func agentBatchErrorEntry(agentID string, err error) (result, failed map[string]any) {
	code, message := "", err.Error()
	if se, ok := shared.AsError(err); ok {
		code, message = se.Code, se.Message
	}
	return map[string]any{"agentId": agentID, "ok": false, "code": code, "message": message},
		map[string]any{"agentId": agentID, "code": code, "message": message}
}

// pendingNiumaItem is one Niuma still in error whose Leader is not in error, so
// the Leader (or the CoS as fallback) still owes it a continue.
type pendingNiumaItem struct {
	AgentID    string `json:"agentId"`
	Name       string `json:"name"`
	LeaderID   string `json:"leaderId"`
	LeaderName string `json:"leaderName"`
}

// pendingNiumaAfterRecovery lists Niuma still in status=error whose Leader is
// currently NOT in error. A Niuma whose Leader is still in error waits for the
// Leader to recover first and is not listed here.
func (a *App) pendingNiumaAfterRecovery(ctx context.Context) []pendingNiumaItem {
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		return nil
	}
	out := make([]pendingNiumaItem, 0)
	for _, ag := range agents {
		if ag.Role != shared.RoleNiuma || ag.Status != shared.AgentError || ag.LeaderID == "" {
			continue
		}
		leader, found, lerr := a.store.GetAgent(ctx, ag.LeaderID)
		if lerr != nil || !found || leader.Status == shared.AgentError {
			continue
		}
		out = append(out, pendingNiumaItem{
			AgentID: ag.ID, Name: ag.Name, LeaderID: ag.LeaderID, LeaderName: leader.Name,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].AgentID < out[j].AgentID
	})
	return out
}

// addPendingNiuma attaches the additive pendingNiuma list + hint when non-empty.
func addPendingNiuma(out map[string]any, items []pendingNiumaItem) {
	if len(items) == 0 {
		return
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		name := it.Name
		if name == "" {
			name = it.AgentID
		}
		names = append(names, name)
	}
	out["pendingNiuma"] = items
	out["hint"] = fmt.Sprintf(
		"仍有 %d 个 Niuma 在 error 等其 Leader 用 worker_continue 恢复（%s）；平台不会自动 continue，CoS 可用 agent_continue 兜底",
		len(items), strings.Join(names, "、"))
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
	var args struct {
		AgentID  string    `json:"agentId"`
		AgentIDs *[]string `json:"agentIds"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	ids, batch, derr := parseAgentBatchTargets(args.AgentID, args.AgentIDs)
	if derr != nil {
		return nil, derr
	}
	if batch {
		return a.batchAgentRestart(ctx, actor, ids)
	}
	target, terr := loadCoSManagedTarget(ctx, a, ids[0])
	if terr != nil {
		return nil, terr
	}
	detail, serr := a.RestartAgent(ctx, actor.ID, target.ID)
	if serr != nil {
		return nil, serr
	}
	out := map[string]any{"agent": adminAgentView(detail.Agent), "status": detail.Agent.Status}
	addPendingNiuma(out, a.pendingNiumaAfterRecovery(ctx))
	return out, nil
}

func toolAgentContinue(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		AgentID  string    `json:"agentId"`
		AgentIDs *[]string `json:"agentIds"`
		Note     string    `json:"note"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	ids, batch, derr := parseAgentBatchTargets(args.AgentID, args.AgentIDs)
	if derr != nil {
		return nil, derr
	}
	note, derr := normalizeContinueNote(args.Note)
	if derr != nil {
		return nil, derr
	}
	if batch {
		return a.batchAgentContinue(ctx, actor, ids, note)
	}
	target, terr := loadCoSManagedTarget(ctx, a, ids[0])
	if terr != nil {
		return nil, terr
	}
	detail, serr := a.continueManagedAgent(ctx, actor, target, note)
	if serr != nil {
		return nil, serr
	}
	out := map[string]any{
		"agent": adminAgentView(detail.Agent), "status": detail.Agent.Status, "continued": true,
	}
	addPendingNiuma(out, a.pendingNiumaAfterRecovery(ctx))
	return out, nil
}

// batchAgentRestart runs agent_restart for each explicit id, continuing on
// per-target failures and returning per-item results plus the post-recovery
// pendingNiuma list.
func (a *App) batchAgentRestart(ctx context.Context, actor shared.Agent, ids []string) (any, error) {
	results := make([]map[string]any, 0, len(ids))
	continued := make([]string, 0, len(ids))
	failed := make([]map[string]any, 0)
	for _, id := range ids {
		target, terr := loadCoSManagedTarget(ctx, a, id)
		if terr != nil {
			res, fail := agentBatchErrorEntry(id, terr)
			results = append(results, res)
			failed = append(failed, fail)
			continue
		}
		detail, serr := a.RestartAgent(ctx, actor.ID, target.ID)
		if serr != nil {
			res, fail := agentBatchErrorEntry(id, serr)
			results = append(results, res)
			failed = append(failed, fail)
			continue
		}
		results = append(results, map[string]any{"agentId": id, "ok": true, "status": detail.Agent.Status})
		continued = append(continued, id)
	}
	out := map[string]any{"results": results, "continued": continued, "failed": failed}
	addPendingNiuma(out, a.pendingNiumaAfterRecovery(ctx))
	return out, nil
}

// batchAgentContinue runs agent_continue for each explicit id, continuing on
// per-target failures and returning per-item results plus the post-recovery
// pendingNiuma list.
func (a *App) batchAgentContinue(ctx context.Context, actor shared.Agent, ids []string, note string) (any, error) {
	results := make([]map[string]any, 0, len(ids))
	continued := make([]string, 0, len(ids))
	failed := make([]map[string]any, 0)
	for _, id := range ids {
		target, terr := loadCoSManagedTarget(ctx, a, id)
		if terr != nil {
			res, fail := agentBatchErrorEntry(id, terr)
			results = append(results, res)
			failed = append(failed, fail)
			continue
		}
		detail, serr := a.continueManagedAgent(ctx, actor, target, note)
		if serr != nil {
			res, fail := agentBatchErrorEntry(id, serr)
			results = append(results, res)
			failed = append(failed, fail)
			continue
		}
		results = append(results, map[string]any{"agentId": id, "ok": true, "status": detail.Agent.Status})
		continued = append(continued, id)
	}
	out := map[string]any{"results": results, "continued": continued, "failed": failed}
	addPendingNiuma(out, a.pendingNiumaAfterRecovery(ctx))
	return out, nil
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
