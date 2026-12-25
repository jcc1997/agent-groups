package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// spawnWorker creates one niuma through the leader MCP tool and returns its id/token/room.
func (e *appEnv) spawnWorker(leaderID string, args map[string]any) (agentID, token, roomID string) {
	e.t.Helper()
	data, toolErr := e.callTool(leaderID, "worker_spawn", args)
	if toolErr != nil {
		e.t.Fatalf("worker_spawn: %v", toolErr)
	}
	m, ok := data.(map[string]any)
	if !ok || m["agent"] == nil {
		e.t.Fatalf("worker_spawn shape = %#v", data)
	}
	agent := m["agent"].(map[string]any)
	agentID = agent["id"].(string)
	token, _ = m["token"].(string)
	roomID = m["roomId"].(string)
	return
}

func TestTeamLeaderConfigDefaultsAndPatch(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	detail, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(detail.Config, &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	perms := cfg["permissions"].(map[string]any)
	if perms["maxNiuma"].(float64) != float64(shared.DefaultMaxNiuma) || perms["allowCreateNiuma"] != true {
		t.Fatalf("leader default permissions = %v", perms)
	}
	if cfg["roleTemplate"] != shared.RoleTemplateGeneral || detail.Agent.EffectiveConfig == nil {
		t.Fatalf("leader config/effective = %v / %v", cfg, detail.Agent.EffectiveConfig)
	}

	// PATCH merges the typed team fields and re-resolves the effective config.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"roleTemplate":"dev","prompt":"偏技术","skills":["team-delivery","task-execution"]}`)); err != nil {
		t.Fatalf("patch leader config: %v", err)
	}
	detail, _ = env.app.GetAgentDetail(ctx, leaderID)
	var eff map[string]any
	if err := json.Unmarshal(detail.Agent.EffectiveConfig, &eff); err != nil {
		t.Fatalf("decode effective: %v", err)
	}
	if eff["roleTemplate"] != shared.RoleTemplateDev || len(eff["skills"].([]any)) != 2 {
		t.Fatalf("effective config = %v", eff)
	}
	if !strings.Contains(string(eff["prompt"].(string)), "偏技术") {
		t.Fatalf("effective prompt = %v", eff["prompt"])
	}
}

func TestWorkerLifecycleConfigInheritanceAndSpawnSpec(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	// Give the leader a distinctive template/prompt/skills to verify inheritance.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"runtime":"fake","roleTemplate":"dev","prompt":"leader 的个人说明","skills":["team-delivery","review-practice"],"permissions":{"maxNiuma":3}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}

	niumaID, token, roomID := env.spawnWorker(leaderID, map[string]any{
		"name": "开发一号", "roleTemplate": "qa", "prompt": "niuma 的个人说明", "skills": []string{"task-execution"},
	})
	if token == "" {
		t.Fatalf("worker_spawn did not return a token")
	}
	agent := env.agent(niumaID)
	if agent.Role != shared.RoleNiuma || agent.LeaderID != leaderID || agent.Status != shared.AgentIdle {
		t.Fatalf("niuma agent = %+v", agent)
	}

	// Office room: leader+niuma members, NO boss member. Niuma of the same
	// leader share one office room (B2); boss/cos cannot see it.
	room, found, err := env.store.GetRoom(ctx, roomID)
	if err != nil || !found {
		t.Fatalf("team room: %v", err)
	}
	if room.Kind != shared.RoomOffice {
		t.Fatalf("team room kind = %v", room.Kind)
	}
	members, err := env.store.RoomMembers(ctx, roomID)
	if err != nil || len(members) != 2 {
		t.Fatalf("team members = %+v err=%v", members, err)
	}
	for _, m := range members {
		if m.Role == shared.RoleBoss {
			t.Fatalf("boss must not be a team-room member: %+v", members)
		}
	}
	if visible, _ := env.app.RoomVisibleToBoss(ctx, roomID); !visible {
		t.Fatalf("work room must be visible to boss (T6)")
	}
	rooms, err := env.app.BossRooms(ctx, "")
	if err != nil {
		t.Fatalf("boss rooms: %v", err)
	}
	sawRoom, sawOffice := false, false
	for _, r := range rooms {
		if r.Room.ID == roomID {
			sawRoom = true
		}
		if r.Room.Kind == shared.RoomOffice {
			sawOffice = true
		}
	}
	if !sawRoom || !sawOffice {
		t.Fatalf("boss rooms missing leader/office: %+v", rooms)
	}

	// agents/<id>.json is token-only (lead ruling Q9: config lives in the DB).
	raw, err := os.ReadFile(filepath.Join(env.dir, "agents", niumaID+".json"))
	if err != nil {
		t.Fatalf("agent token file: %v", err)
	}
	if strings.Contains(string(raw), "roleTemplate") || !strings.Contains(string(raw), token) {
		t.Fatalf("agent.json must be token-only: %s", raw)
	}

	// Spawn spec carries identity + resolved prompt/skills (A+B contract).
	spec, ok := env.rt.spawns[niumaID]
	if !ok {
		t.Fatalf("runtime spawn missing")
	}
	if spec.Role != shared.RoleNiuma || spec.LeaderID != leaderID || spec.RoleTemplate != shared.RoleTemplateQA {
		t.Fatalf("spec identity = {%s %s %s}", spec.Role, spec.LeaderID, spec.RoleTemplate)
	}
	if spec.MaxNiuma != 0 {
		t.Fatalf("niuma MaxNiuma = %d, want 0", spec.MaxNiuma)
	}
	if !strings.Contains(spec.SystemPrompt, "niuma 的个人说明") || !strings.Contains(spec.SystemPrompt, "### 任务执行") {
		t.Fatalf("SystemPrompt not composed: %s", spec.SystemPrompt)
	}
	// Skills v2: no leader→niuma inheritance; only the niuma's own selection.
	if len(spec.Skills) != 1 || spec.Skills[0].ID != "task-execution" || spec.Skills[0].Content == "" {
		t.Fatalf("spec skills = %+v, want hydrated task-execution only", spec.Skills)
	}
	if spec.Env["AG_AGENT_ROLE"] != shared.RoleNiuma || spec.Env["AG_AGENT_LEADER_ID"] != leaderID {
		t.Fatalf("spec env = %v", spec.Env)
	}

	// worker_list projection: roomId + effective config + current task.
	workers, toolErr := env.callTool(leaderID, "worker_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("worker_list: %v", toolErr)
	}
	list := workers.(map[string]any)["workers"].([]any)
	if len(list) != 1 {
		t.Fatalf("workers = %v", list)
	}
	worker := list[0].(map[string]any)
	wa := worker["agent"].(map[string]any)
	if wa["roomId"] != roomID || wa["leaderId"] != leaderID || worker["config"] == nil {
		t.Fatalf("worker summary = %v", worker)
	}

	// worker_config: same-field merge, name/room display update, audit row.
	updated, toolErr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "name": "开发二号", "model": "new-model", "prompt": "新的补充",
	})
	if toolErr != nil {
		t.Fatalf("worker_config: %v", toolErr)
	}
	upd := updated.(map[string]any)
	if upd["agent"].(map[string]any)["name"] != "开发二号" || upd["agent"].(map[string]any)["model"] != "new-model" {
		t.Fatalf("worker_config result = %v", upd)
	}
	cfgAfter, _ := env.store.GetAgentConfig(ctx, niumaID)
	if !strings.Contains(string(cfgAfter), "新的补充") {
		t.Fatalf("niuma config = %s", cfgAfter)
	}
	members, _ = env.store.RoomMembers(ctx, roomID)
	for _, m := range members {
		if m.AgentID == niumaID && m.DisplayName != "开发二号" {
			t.Fatalf("room member display = %v", m.DisplayName)
		}
	}

	// niuma stops; stopped agents must FAIL delivery (lead ruling Q4/Q14).
	if _, defErr := env.callTool(leaderID, "worker_stop", map[string]any{"agentId": niumaID}); defErr != nil {
		t.Fatalf("worker_stop: %v", defErr)
	}
	if got := env.agent(niumaID).Status; got != shared.AgentStopped {
		t.Fatalf("niuma status = %v", got)
	}
	before := len(env.rt.sendsFor(niumaID))
	// The boss may NOT post into the agent-only work room; the leader posts
	// instead and the delivery to the stopped niuma must fail (no runtime Send).
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{"停止后不应该投递"}}},
	}); toolErr != nil {
		t.Fatalf("leader room_say: %v", toolErr)
	}
	time.Sleep(100 * time.Millisecond)
	if got := len(env.rt.sendsFor(niumaID)); got != before {
		t.Fatalf("delivery to stopped agent happened: %d -> %d", before, got)
	}
}

func TestWorkerPermissionsAndMaxNiuma(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "w0"})

	// niuma cannot call worker tools.
	if _, toolErr := env.callTool(niumaID, "worker_spawn", map[string]any{"name": "x"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma worker_spawn: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(niumaID, "worker_list", map[string]any{}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma worker_list: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// max_niuma=1: second spawn conflicts.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":1}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}
	if _, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{"name": "w2"}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("over max_niuma: want CONFLICT, got %v", toolErr)
	}

	// allowCreateNiuma=false blocks creation.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"allowCreateNiuma":false}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}
	if _, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{"name": "w3"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("allowCreateNiuma=false: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// worker_config is owner-scoped.
	otherID, _, _ := env.createLeader("别人")
	if _, toolErr := env.callTool(otherID, "worker_config", map[string]any{"agentId": niumaID, "model": "x"}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign worker_config: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(otherID, "worker_stop", map[string]any{"agentId": niumaID}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign worker_stop: want FORBIDDEN, got %v", toolErr)
	}
}

// max_niuma caps concurrently running niuma processes: stopped/archived/errored
// niuma release their slot, and a restart cannot push the leader over the cap.
func TestMaxNiumaCountsOnlyRunningProcesses(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":2}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}

	w1, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "w1"})
	w2, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "w2"})

	// Over the limit: rejected, and no agent is created (no side effects).
	if _, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{"name": "w3"}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("over max_niuma: want CONFLICT, got %v", toolErr)
	} else if !strings.Contains(toolErr.Hint, "stop") || !strings.Contains(toolErr.Hint, "maxNiuma") {
		t.Fatalf("max_niuma hint must be actionable: %q", toolErr.Hint)
	}
	if workers, err := env.app.ListWorkers(ctx, leaderID, ""); err != nil || len(workers) != 2 {
		t.Fatalf("rejected spawn must not create a niuma: %d err=%v", len(workers), err)
	}

	// Stopping releases the slot.
	if _, toolErr := env.callTool(leaderID, "worker_stop", map[string]any{"agentId": w1}); toolErr != nil {
		t.Fatalf("worker_stop: %v", toolErr)
	}
	w3, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "w3"})

	// A stopped niuma cannot be restarted while the leader is full again.
	if _, err := env.app.StartAgent(ctx, w1); err == nil {
		t.Fatalf("restart over max_niuma: want error")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("restart over max_niuma: want CONFLICT, got %v", err)
	}

	// Archived niuma release their slot and keep their row (history kept).
	if err := env.store.UpdateAgentStatus(ctx, w2, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive: %v", err)
	}
	env.spawnWorker(leaderID, map[string]any{"name": "w4"})
	if ag, ok, err := env.store.GetAgent(ctx, w2); err != nil || !ok || ag.Status != shared.AgentArchived {
		t.Fatalf("archived niuma row must be kept: %+v ok=%v err=%v", ag, ok, err)
	}

	// Errored niuma do not hold a slot either.
	if err := env.store.UpdateAgentStatus(ctx, w3, shared.AgentError, "", nowString()); err != nil {
		t.Fatalf("error: %v", err)
	}
	env.spawnWorker(leaderID, map[string]any{"name": "w5"})
}

func TestTeamDeliveryAndRoomEnter(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, directRoomID := env.createLeader("周")
	ctx := context.Background()
	niumaID, _, teamRoomID := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}

	// room_enter switches the leader's default room to the team room.
	enter, toolErr := env.callTool(leaderID, "room_enter", map[string]any{"roomId": teamRoomID})
	if toolErr != nil {
		t.Fatalf("room_enter: %v", toolErr)
	}
	if enter.(map[string]any)["roomId"] != teamRoomID {
		t.Fatalf("room_enter = %v", enter)
	}
	who, toolErr := env.callTool(leaderID, "whoami", map[string]any{})
	if toolErr != nil {
		t.Fatalf("whoami: %v", toolErr)
	}
	if who.(map[string]any)["currentRoomId"] != teamRoomID || who.(map[string]any)["roomId"] != teamRoomID {
		t.Fatalf("whoami current room = %v", who)
	}
	// Closed room cannot be entered.
	if _, toolErr := env.callTool(leaderID, "room_enter", map[string]any{"roomId": directRoomID}); toolErr != nil {
		t.Fatalf("room_enter direct: %v", toolErr)
	}

	// Leader posts in the team room (default = active room) → delivery to niuma.
	env.callTool(leaderID, "room_enter", map[string]any{"roomId": teamRoomID})
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"messages": []map[string]any{{"kind": "text", "content": []any{"请实现登录改造"}}},
	}); toolErr != nil {
		t.Fatalf("leader room_say: %v", toolErr)
	}
	sends := env.waitSends(niumaID, 1)
	if len(sends) == 0 || !strings.Contains(sends[0].text, "请实现登录改造") || !strings.Contains(sends[0].text, teamRoomID) {
		t.Fatalf("niuma delivery = %+v", sends)
	}
	// waitSends only observes runtime.Send; the delivery cursor advances right
	// after Send returns. Wait until it is persisted before the niuma posts
	// (room_say enforces NOT_CAUGHT_UP otherwise).
	env.waitCaughtUp(niumaID, teamRoomID)

	// niuma replies in the team room → delivery to the leader.
	if _, toolErr := env.callTool(niumaID, "room_say", map[string]any{
		"messages": []map[string]any{{"kind": "text", "content": []any{"收到，开始实现"}}},
	}); toolErr != nil {
		t.Fatalf("niuma room_say: %v", toolErr)
	}
	leaderSends := env.waitSends(leaderID, 1)
	if len(leaderSends) == 0 || !strings.Contains(leaderSends[len(leaderSends)-1].text, "收到，开始实现") {
		t.Fatalf("leader delivery = %+v", leaderSends)
	}
}

func TestAcceptanceApprovedStopsRealTeam(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})

	proj, toolErr := env.createProjectAsBoss(t, map[string]any{"name": "teamproj"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	req, toolErr := env.issueCreateLegacy(leaderID, map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "团队验收 issue",
	})
	if toolErr != nil {
		t.Fatalf("issue_create: %v", toolErr)
	}
	acc, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": req.(map[string]any)["id"], "summary": "完成",
	})
	if toolErr != nil {
		t.Fatalf("acceptance_submit: %v", toolErr)
	}
	accMap := acc.(map[string]any)
	if _, err := env.app.BossSendMessage(ctx, accMap["roomId"].(string), shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + accMap["messageId"].(string) + `","decision":"approved"}`),
	}); err != nil {
		t.Fatalf("approved decision: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := env.agent(niumaID).Status; got != shared.AgentStopped {
		t.Fatalf("niuma after approved = %v, want stopped", got)
	}
	if env.rt.stopsFor(niumaID) == 0 {
		t.Fatalf("runtime.Stop not called for niuma")
	}
}

func TestTaskAssignStatusNote(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	otherID, _, _ := env.createLeader("别人")
	otherNiuma, _, _ := env.spawnWorker(otherID, map[string]any{"name": "别人的开发"})

	proj, _ := env.createProjectAsBoss(t, map[string]any{"name": "p"})
	req, _ := env.issueCreateLegacy(leaderID, map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "r",
	})
	task, toolErr := env.callTool(leaderID, "task_create", map[string]any{
		"issueId": req.(map[string]any)["id"], "title": "实现登录",
	})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID := task.(map[string]any)["id"].(string)

	// leader assigns to own niuma; null clears; foreign niuma rejected.
	assigned, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": niumaID})
	if toolErr != nil {
		t.Fatalf("task_assign: %v", toolErr)
	}
	if assigned.(map[string]any)["ownerAgentId"] != niumaID {
		t.Fatalf("assigned = %v", assigned)
	}
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": otherNiuma}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign assign: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(niumaID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": niumaID}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma assign: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// Owner niuma updates status: blocked requires reason (note written).
	if _, toolErr := env.callTool(niumaID, "task_status", map[string]any{"taskId": taskID, "status": "blocked"}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("blocked without reason: want BAD_ARG, got %v", toolErr)
	}
	st, toolErr := env.callTool(niumaID, "task_status", map[string]any{
		"taskId": taskID, "status": "blocked", "reason": "等待接口文档",
	})
	if toolErr != nil {
		t.Fatalf("task_status blocked: %v", toolErr)
	}
	if st.(map[string]any)["task"].(map[string]any)["status"] != shared.TaskBlocked || st.(map[string]any)["noteId"] == nil {
		t.Fatalf("blocked result = %v", st)
	}
	// owner can note the task.
	note, toolErr := env.callTool(niumaID, "task_note", map[string]any{"taskId": taskID, "text": "已拿到文档"})
	if toolErr != nil {
		t.Fatalf("task_note: %v", toolErr)
	}
	if note.(map[string]any)["taskId"] != taskID || note.(map[string]any)["authorId"] != niumaID {
		t.Fatalf("task_note = %v", note)
	}
	// current task projection on the worker + agent API.
	workers, _ := env.app.ListWorkers(ctx, leaderID, "")
	if len(workers) != 1 || workers[0].CurrentTaskID != taskID {
		t.Fatalf("worker current task = %+v", workers)
	}
}

func TestIssueLifecycleBossEndpointsApp(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	proj, _ := env.createProjectAsBoss(t, map[string]any{"name": "p"})
	req, _ := env.issueCreateLegacy(leaderID, map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "r",
	})
	reqID := req.(map[string]any)["id"].(string)

	// issue_update cannot set accepted/closed directly (B6 X1).
	secID, _ := env.seedCoS()
	if _, toolErr := env.callTool(secID, "issue_update", map[string]any{
		"issueId": reqID, "status": shared.IssueAccepted,
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("issue_update accepted: want CONFLICT, got %v", toolErr)
	}
	// Boss cancel then reopen: cancelled issues now reopen to open.
	cancelled, err := env.app.BossCancelIssue(ctx, reqID, "not needed")
	if err != nil || cancelled.Status != shared.IssueCancelled {
		t.Fatalf("cancel = %+v err=%v", cancelled, err)
	}
	reopenedCancelled, err := env.app.BossReopenIssue(ctx, reqID)
	if err != nil || reopenedCancelled.Status != shared.IssueOpen || reopenedCancelled.ClosedAt != "" {
		t.Fatalf("reopen cancelled = %+v err=%v", reopenedCancelled, err)
	}
	// accepted->reopen path.
	if err := env.store.SetIssueStatus(ctx, reqID, shared.IssueAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("set accepted: %v", err)
	}
	before, _, _ := env.store.GetIssue(ctx, reqID)
	reopened, err := env.app.BossReopenIssue(ctx, reqID)
	if err != nil || reopened.Status != shared.IssueOpen || reopened.ClosedAt != "" {
		t.Fatalf("reopen = %+v err=%v", reopened, err)
	}
	if reopened.AcceptanceRound != before.AcceptanceRound+1 {
		t.Fatalf("acceptanceRound = %d, want %d", reopened.AcceptanceRound, before.AcceptanceRound+1)
	}
}

func TestPageIDInvalidIsBadArg(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	proj, _ := env.createProjectAsBoss(t, map[string]any{"name": "p"})
	req, _ := env.issueCreateLegacy(leaderID, map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "r",
	})
	reqID := req.(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(leaderID, "block_read", map[string]any{
		"issueId": reqID, "pageId": "Bad Page!",
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("invalid pageId: want BAD_ARG, got %v", toolErr)
	}
}

func TestSSEClientMsgIDIsRawRequestID(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, roomID := env.createLeader("周")
	ctx := context.Background()
	replay, ch, cancel := env.app.Bus().Subscribe(env.app.Bus().LastID(), 8)
	defer cancel()
	_ = replay
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId":          roomID,
		"messages":        []map[string]any{{"kind": "text", "content": []any{"hi"}}},
		"clientRequestId": "req-raw-1",
	}); toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	select {
	case ev := <-ch:
		if ev.Type != "message.created" {
			t.Fatalf("event type = %s", ev.Type)
		}
		var payload struct {
			Message struct {
				ClientMsgID string `json:"clientMsgId"`
			} `json:"message"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("decode event: %v", err)
		}
		if payload.Message.ClientMsgID != "req-raw-1" {
			t.Fatalf("SSE clientMsgId = %q, want raw request id", payload.Message.ClientMsgID)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no SSE event")
	}
	_ = ctx
}

func TestTurnReplyContractLastTurnAndReminder(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, roomID := env.createLeader("周")
	ctx := context.Background()
	settle := func() { time.Sleep(20 * time.Millisecond) }

	// replied outcome
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	settle()
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"回复"}}},
	}); toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		last := env.app.lastTurn(leaderID)
		if last != nil && last.Status == turnStatusReplied {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if last := env.app.lastTurn(leaderID); last == nil || last.Status != turnStatusReplied {
		t.Fatalf("lastTurn replied = %+v", last)
	}

	// no_reply outcome (fresh agent keeps turn state isolated)
	noReplyLeader, _, _ := env.createLeader("李")
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: noReplyLeader}
	settle()
	if _, toolErr := env.callTool(noReplyLeader, "no_reply", map[string]any{"reason": "ack"}); toolErr != nil {
		t.Fatalf("no_reply: %v", toolErr)
	}
	settle()
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: noReplyLeader}
	time.Sleep(80 * time.Millisecond)
	if last := env.app.lastTurn(noReplyLeader); last == nil || last.Status != turnStatusNoReply {
		t.Fatalf("lastTurn no_reply = %+v", last)
	}

	// deliveredNoReply → one system reminder is sent to the agent (fresh agent).
	silentLeader, _, _ := env.createLeader("王")
	before := len(env.rt.sendsFor(silentLeader))
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: silentLeader}
	settle()
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: silentLeader}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		last := env.app.lastTurn(silentLeader)
		if last != nil && last.Status == turnStatusDeliveredNoReply {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if last := env.app.lastTurn(silentLeader); last == nil || last.Status != turnStatusDeliveredNoReply {
		t.Fatalf("lastTurn deliveredNoReply = %+v", last)
	}
	time.Sleep(120 * time.Millisecond)
	sends := env.rt.sendsFor(silentLeader)
	if len(sends) <= before || !strings.Contains(sends[len(sends)-1].text, "no_reply") {
		t.Fatalf("reminder delivery = %+v", sends)
	}
	_ = ctx
}

// TestSharedOfficeAndCoSMembershipRules pins the M7 room model:
//   - one shared office room per leader (all its niuma co-located);
//   - office members are leader + niuma only (boss and cos never join);
//   - the office is invisible to the boss and to the cos's room list;
//   - the leader room automatically includes the cos when it exists.
func TestSharedOfficeAndCoSMembershipRules(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	secID, bossRoomID := env.seedCoS()

	leaderID, _, leaderRoomID := env.createLeader("周")
	leaderMembers, err := env.store.RoomMembers(ctx, leaderRoomID)
	if err != nil {
		t.Fatalf("leader members: %v", err)
	}
	hasCoS, hasBoss := false, false
	for _, m := range leaderMembers {
		switch m.Role {
		case shared.RoleCoS:
			if m.AgentID == secID {
				hasCoS = true
			}
		case shared.RoleBoss:
			hasBoss = true
		}
	}
	if !hasCoS || !hasBoss {
		t.Fatalf("leader room members = %+v, want boss+leader+cos", leaderMembers)
	}

	n1, _, office1 := env.spawnWorker(leaderID, map[string]any{"name": "开发一"})
	n2, _, office2 := env.spawnWorker(leaderID, map[string]any{"name": "开发二"})
	if office1 != office2 {
		t.Fatalf("niuma offices differ: %s vs %s, want one shared office", office1, office2)
	}
	room, found, err := env.store.GetRoom(ctx, office1)
	if err != nil || !found || room.Kind != shared.RoomOffice {
		t.Fatalf("shared office = %+v found=%v err=%v", room, found, err)
	}
	officeMembers, err := env.store.RoomMembers(ctx, office1)
	if err != nil {
		t.Fatalf("office members: %v", err)
	}
	if len(officeMembers) != 3 {
		t.Fatalf("office members = %+v, want leader + 2 niuma", officeMembers)
	}
	seen := map[string]bool{}
	for _, m := range officeMembers {
		if m.Role == shared.RoleBoss || m.Role == shared.RoleCoS {
			t.Fatalf("boss/cos must never join the office: %+v", officeMembers)
		}
		seen[m.AgentID] = true
	}
	if !seen[leaderID] || !seen[n1] || !seen[n2] {
		t.Fatalf("office members = %+v, want leader %s + niuma %s/%s", officeMembers, leaderID, n1, n2)
	}
	if visible, _ := env.app.RoomVisibleToBoss(ctx, office1); !visible {
		t.Fatalf("office room must be visible to the boss (T6)")
	}
	bossRooms, err := env.app.BossRooms(ctx, "")
	if err != nil {
		t.Fatalf("boss rooms: %v", err)
	}
	sawOffice := false
	for _, r := range bossRooms {
		if r.Room.ID == office1 && r.Room.Kind == shared.RoomOffice {
			sawOffice = true
		}
	}
	if !sawOffice {
		t.Fatalf("boss rooms missing office %s: %+v", office1, bossRooms)
	}
	// The cos is a member of the boss room + leader room, never the office.
	secRooms, err := env.store.ListRoomsByAgent(ctx, secID)
	if err != nil {
		t.Fatalf("cos rooms: %v", err)
	}
	secRoomIDs := map[string]bool{}
	for _, r := range secRooms {
		secRoomIDs[r.ID] = true
		if r.Kind == shared.RoomOffice {
			t.Fatalf("cos room list leaked office: %+v", secRooms)
		}
	}
	if !secRoomIDs[bossRoomID] || !secRoomIDs[leaderRoomID] {
		t.Fatalf("cos rooms = %+v, want boss room %s and leader room %s", secRooms, bossRoomID, leaderRoomID)
	}
}
