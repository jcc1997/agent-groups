package app

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestSecretaryProjectClassTools covers D3 §13.5: the secretary has boss-level
// project/requirement/task access (project_*, requirement_*, task_*), including
// requirement_create, while niuma keeps its existing owner-scoped range.
func TestSecretaryProjectClassTools(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	secID, _ := env.seedSecretary()
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	ctx := context.Background()

	// project_create / project_update: secretary has project-class access.
	proj, toolErr := env.callTool(secID, "project_create", map[string]any{"name": "sec-proj", "description": "d"})
	if toolErr != nil {
		t.Fatalf("secretary project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	proj, toolErr = env.callTool(secID, "project_update", map[string]any{
		"projectId": projectID, "description": "updated", "status": shared.ProjectArchived,
	})
	if toolErr != nil || proj.(map[string]any)["status"] != shared.ProjectArchived || proj.(map[string]any)["description"] != "updated" {
		t.Fatalf("secretary project_update: %v err=%v", proj, toolErr)
	}

	// requirement_create by the secretary defaults to no leader owner, so any
	// leader can pick it up (verified by acceptance_submit below).
	req, toolErr := env.callTool(secID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "秘书需求", "goal": "g",
	})
	if toolErr != nil {
		t.Fatalf("secretary requirement_create: %v", toolErr)
	}
	reqMap := req.(map[string]any)
	requirementID := reqMap["id"].(string)
	if got := reqMap["ownerAgentId"]; got != "" {
		t.Fatalf("secretary requirement owner = %v, want empty (no leader owner yet)", got)
	}

	// requirement_update on a secretary-created and on a leader-created demand.
	updated, toolErr := env.callTool(secID, "requirement_update", map[string]any{
		"requirementId": requirementID, "title": "秘书需求改",
	})
	if toolErr != nil || updated.(map[string]any)["title"] != "秘书需求改" {
		t.Fatalf("secretary requirement_update (own): %v err=%v", updated, toolErr)
	}
	leaderReq, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "leader 需求",
	})
	if toolErr != nil {
		t.Fatalf("leader requirement_create: %v", toolErr)
	}
	leaderReqID := leaderReq.(map[string]any)["id"].(string)
	if got := leaderReq.(map[string]any)["ownerAgentId"]; got != leaderID {
		t.Fatalf("leader requirement owner = %v, want %s", got, leaderID)
	}
	if out, toolErr := env.callTool(secID, "requirement_update", map[string]any{
		"requirementId": leaderReqID, "title": "秘书改 leader 需求",
	}); toolErr != nil || out.(map[string]any)["title"] != "秘书改 leader 需求" {
		t.Fatalf("secretary requirement_update (leader-owned): %v err=%v", out, toolErr)
	}

	// requirement_create may name the responsible leader explicitly (secretary only).
	owned, toolErr := env.callTool(secID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "指定 leader 的需求", "ownerAgentId": leaderID,
	})
	if toolErr != nil {
		t.Fatalf("secretary requirement_create ownerAgentId: %v", toolErr)
	}
	ownedID := owned.(map[string]any)["id"].(string)
	if got := owned.(map[string]any)["ownerAgentId"]; got != leaderID {
		t.Fatalf("ownerAgentId requirement owner = %v, want %s", got, leaderID)
	}
	if _, toolErr := env.callTool(secID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "bad-owner", "ownerAgentId": workerID,
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("secretary requirement_create ownerAgentId=niuma: want BAD_ARG, got %v", toolErr)
	}

	// task_create / task_update / task_assign / task_status / task_note.
	task, toolErr := env.callTool(secID, "task_create", map[string]any{
		"requirementId": requirementID, "title": "任务", "description": "d",
	})
	if toolErr != nil {
		t.Fatalf("secretary task_create: %v", toolErr)
	}
	taskID := task.(map[string]any)["id"].(string)
	updatedTask, toolErr := env.callTool(secID, "task_update", map[string]any{
		"taskId": taskID, "title": "任务改", "status": shared.TaskInProgress,
	})
	if toolErr != nil || updatedTask.(map[string]any)["status"] != shared.TaskInProgress {
		t.Fatalf("secretary task_update: %v err=%v", updatedTask, toolErr)
	}
	assigned, toolErr := env.callTool(secID, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": workerID,
	})
	if toolErr != nil || assigned.(map[string]any)["ownerAgentId"] != workerID {
		t.Fatalf("secretary task_assign: %v err=%v", assigned, toolErr)
	}
	if _, toolErr := env.callTool(secID, "task_status", map[string]any{
		"taskId": taskID, "status": shared.TaskBlocked, "reason": "等接口文档",
	}); toolErr != nil {
		t.Fatalf("secretary task_status: %v", toolErr)
	}
	if _, toolErr := env.callTool(secID, "task_note", map[string]any{
		"taskId": taskID, "text": "秘书备注",
	}); toolErr != nil {
		t.Fatalf("secretary task_note: %v", toolErr)
	}

	// The secretary does not submit leader acceptance (D3 §13.5), but a leader
	// can pick up a secretary-created requirement (no leader owner) and submit
	// it. The submitting leader becomes the acceptance leader/team owner.
	acc, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": requirementID, "summary": "leader 接手验收",
	})
	if toolErr != nil {
		t.Fatalf("leader acceptance_submit for secretary-created requirement: %v", toolErr)
	}
	accID := acc.(map[string]any)["acceptanceId"].(string)
	acceptance, found, err := env.store.GetAcceptance(ctx, accID)
	if err != nil || !found || acceptance.LeaderID != leaderID || acceptance.RequirementID != requirementID {
		t.Fatalf("acceptance = %+v found=%v err=%v", acceptance, found, err)
	}
	if roomID, _ := acc.(map[string]any)["roomId"].(string); roomID == "" {
		t.Fatalf("acceptance room missing: %v", acc)
	}

	// A leader-named owner takes the normal path: that leader submits its acceptance.
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": ownedID, "summary": "指定 leader 验收",
	}); toolErr != nil {
		t.Fatalf("leader acceptance_submit for owned requirement: %v", toolErr)
	}
}

// TestProjectClassRoleBoundaries pins the negative side of D3 §13.5: niuma
// stays out of project-class tools/edits, leader behavior (including the
// foreign-leader board denial and own-niuma assignment) is unchanged, and the
// secretary is still not allowed the intentionally leader-only controls.
func TestProjectClassRoleBoundaries(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	secID, _ := env.seedSecretary()
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	otherLeader, _, _ := env.createLeader("别人")
	otherWorker, _, _ := env.spawnWorker(otherLeader, map[string]any{"name": "别人开发"})

	proj, _ := env.callTool(leaderID, "project_create", map[string]any{"name": "p"})
	projectID := proj.(map[string]any)["id"].(string)
	req, _ := env.callTool(leaderID, "requirement_create", map[string]any{"projectId": projectID, "title": "r"})
	reqID := req.(map[string]any)["id"].(string)
	task, _ := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": "t"})
	taskID := task.(map[string]any)["id"].(string)

	// niuma is still not a project actor: role-gated tools stay TOOL_FORBIDDEN.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"project_create", map[string]any{"name": "x"}},
		{"project_update", map[string]any{"projectId": projectID, "description": "x"}},
		{"requirement_create", map[string]any{"projectId": projectID, "title": "x"}},
		{"task_create", map[string]any{"requirementId": reqID, "title": "x"}},
		{"task_assign", map[string]any{"taskId": taskID, "ownerAgentId": workerID}},
	} {
		if _, toolErr := env.callTool(workerID, tc.tool, tc.args); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
			t.Fatalf("niuma %s: want TOOL_FORBIDDEN, got %v", tc.tool, toolErr)
		}
	}
	// ... and owner-scoped edits stay FORBIDDEN for a non-owner niuma.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"requirement_update", map[string]any{"requirementId": reqID, "title": "x"}},
		{"task_update", map[string]any{"taskId": taskID, "title": "x"}},
		{"task_status", map[string]any{"taskId": taskID, "status": shared.TaskInProgress}},
		{"task_note", map[string]any{"taskId": taskID, "text": "x"}},
	} {
		if _, toolErr := env.callTool(workerID, tc.tool, tc.args); toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("niuma %s: want FORBIDDEN, got %v", tc.tool, toolErr)
		}
	}

	// A niuma that owns a task keeps its existing edit range.
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": workerID}); toolErr != nil {
		t.Fatalf("leader task_assign: %v", toolErr)
	}
	if _, toolErr := env.callTool(workerID, "task_update", map[string]any{"taskId": taskID, "description": "own"}); toolErr != nil {
		t.Fatalf("niuma owner task_update: %v", toolErr)
	}

	// Leader scope is unchanged: own niuma ok, another leader's niuma denied,
	// and a foreign leader still cannot read another leader's requirement board.
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": otherWorker}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("leader foreign task_assign: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(otherLeader, "board_read", map[string]any{"requirementId": reqID}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader board_read: want FORBIDDEN, got %v", toolErr)
	}

	// D3 §13.5: acceptance_submit stays leader-only (the secretary relays the
	// boss's decision via room_say kind=decision); worker_* stays leader-only.
	_, toolErr := env.callTool(secID, "acceptance_submit", map[string]any{"requirementId": reqID, "summary": "x"})
	if toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("secretary acceptance_submit: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if toolErr.Hint == "" {
		t.Fatalf("secretary acceptance_submit denial missing actionable hint")
	}
	if _, toolErr := env.callTool(secID, "worker_spawn", map[string]any{"name": "x"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("secretary worker_spawn: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// Leader acceptance submit still works on the leader's own requirement.
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{"requirementId": reqID, "summary": "done"}); toolErr != nil {
		t.Fatalf("leader acceptance_submit: %v", toolErr)
	}
}
