package app

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestCoSProjectClassTools covers D3 §13.5: the cos has boss-level
// project/issue/task access (project_*, issue_*, task_*), including
// issue_create, while niuma keeps its existing owner-scoped range.
func TestCoSProjectClassTools(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	secID, _ := env.seedCoS()
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	ctx := context.Background()

	// project_create / project_update: cos has project-class access.
	proj, toolErr := env.callTool(secID, "project_create", map[string]any{"name": "sec-proj", "description": "d"})
	if toolErr != nil {
		t.Fatalf("cos project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	proj, toolErr = env.callTool(secID, "project_update", map[string]any{
		"projectId": projectID, "description": "updated", "status": shared.ProjectArchived,
	})
	if toolErr != nil || proj.(map[string]any)["status"] != shared.ProjectArchived || proj.(map[string]any)["description"] != "updated" {
		t.Fatalf("cos project_update: %v err=%v", proj, toolErr)
	}

	// issue_create by the cos defaults to no leader owner, so any
	// leader can pick it up (verified by acceptance_submit below).
	req, toolErr := env.issueCreateLegacy(secID, map[string]any{
		"projectId": projectID, "title": "CoS issue", "goal": "g",
	})
	if toolErr != nil {
		t.Fatalf("cos issue_create: %v", toolErr)
	}
	reqMap := req.(map[string]any)
	issueID := reqMap["id"].(string)
	if got := reqMap["ownerAgentId"]; got != "" {
		t.Fatalf("cos issue owner = %v, want empty (no leader owner yet)", got)
	}

	// issue_update on a cos-created and on a leader-created demand.
	updated, toolErr := env.callTool(secID, "issue_update", map[string]any{
		"issueId": issueID, "title": "CoS issue 改",
	})
	if toolErr != nil || updated.(map[string]any)["title"] != "CoS issue 改" {
		t.Fatalf("cos issue_update (own): %v err=%v", updated, toolErr)
	}
	leaderReq, toolErr := env.issueCreateLegacy(leaderID, map[string]any{
		"projectId": projectID, "title": "leader issue",
	})
	if toolErr != nil {
		t.Fatalf("leader issue_create: %v", toolErr)
	}
	leaderReqID := leaderReq.(map[string]any)["id"].(string)
	if got := leaderReq.(map[string]any)["ownerAgentId"]; got != leaderID {
		t.Fatalf("leader issue owner = %v, want %s", got, leaderID)
	}
	if out, toolErr := env.callTool(secID, "issue_update", map[string]any{
		"issueId": leaderReqID, "title": "CoS 改 leader issue",
	}); toolErr != nil || out.(map[string]any)["title"] != "CoS 改 leader issue" {
		t.Fatalf("cos issue_update (leader-owned): %v err=%v", out, toolErr)
	}

	// issue_create may name the responsible leader explicitly (cos only).
	owned, toolErr := env.issueCreateLegacy(secID, map[string]any{
		"projectId": projectID, "title": "指定 leader 的 issue", "ownerAgentId": leaderID,
	})
	if toolErr != nil {
		t.Fatalf("cos issue_create ownerAgentId: %v", toolErr)
	}
	ownedID := owned.(map[string]any)["id"].(string)
	if got := owned.(map[string]any)["ownerAgentId"]; got != leaderID {
		t.Fatalf("ownerAgentId issue owner = %v, want %s", got, leaderID)
	}
	if _, toolErr := env.issueCreateLegacy(secID, map[string]any{
		"projectId": projectID, "title": "bad-owner", "ownerAgentId": workerID,
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("cos issue_create ownerAgentId=niuma: want BAD_ARG, got %v", toolErr)
	}

	// task_create / task_update / task_assign / task_status / task_note.
	task, toolErr := env.callTool(secID, "task_create", map[string]any{
		"issueId": issueID, "title": "任务", "description": "d",
	})
	if toolErr != nil {
		t.Fatalf("cos task_create: %v", toolErr)
	}
	taskID := task.(map[string]any)["id"].(string)
	updatedTask, toolErr := env.callTool(secID, "task_update", map[string]any{
		"taskId": taskID, "title": "任务改", "status": shared.TaskInProgress,
	})
	if toolErr != nil || updatedTask.(map[string]any)["status"] != shared.TaskInProgress {
		t.Fatalf("cos task_update: %v err=%v", updatedTask, toolErr)
	}
	assigned, toolErr := env.callTool(secID, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": workerID,
	})
	if toolErr != nil || assigned.(map[string]any)["ownerAgentId"] != workerID {
		t.Fatalf("cos task_assign: %v err=%v", assigned, toolErr)
	}
	if _, toolErr := env.callTool(secID, "task_status", map[string]any{
		"taskId": taskID, "status": shared.TaskBlocked, "reason": "等接口文档",
	}); toolErr != nil {
		t.Fatalf("cos task_status: %v", toolErr)
	}
	if _, toolErr := env.callTool(secID, "task_note", map[string]any{
		"taskId": taskID, "text": "CoS 备注",
	}); toolErr != nil {
		t.Fatalf("cos task_note: %v", toolErr)
	}

	// The cos does not submit leader acceptance (D3 §13.5), but a leader
	// can pick up a cos-created issue (no leader owner) and submit
	// it. The submitting leader becomes the acceptance leader/team owner.
	acc, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": issueID, "summary": "leader 接手验收",
	})
	if toolErr != nil {
		t.Fatalf("leader acceptance_submit for cos-created issue: %v", toolErr)
	}
	accID := acc.(map[string]any)["acceptanceId"].(string)
	acceptance, found, err := env.store.GetAcceptance(ctx, accID)
	if err != nil || !found || acceptance.LeaderID != leaderID || acceptance.IssueID != issueID {
		t.Fatalf("acceptance = %+v found=%v err=%v", acceptance, found, err)
	}
	if roomID, _ := acc.(map[string]any)["roomId"].(string); roomID == "" {
		t.Fatalf("acceptance room missing: %v", acc)
	}

	// A leader-named owner takes the normal path: that leader submits its acceptance.
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": ownedID, "summary": "指定 leader 验收",
	}); toolErr != nil {
		t.Fatalf("leader acceptance_submit for owned issue: %v", toolErr)
	}
}

// TestProjectClassRoleBoundaries pins the negative side of D3 §13.5: niuma
// stays out of project-class tools/edits, leader behavior (including the
// foreign-leader board denial and own-niuma assignment) is unchanged, and the
// cos is still not allowed the intentionally leader-only controls.
func TestProjectClassRoleBoundaries(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	secID, _ := env.seedCoS()
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	otherLeader, _, _ := env.createLeader("别人")
	otherWorker, _, _ := env.spawnWorker(otherLeader, map[string]any{"name": "别人开发"})

	proj, _ := env.createProjectAsBoss(t, map[string]any{"name": "p"})
	projectID := proj.(map[string]any)["id"].(string)
	req, _ := env.issueCreateLegacy(leaderID, map[string]any{"projectId": projectID, "title": "r"})
	reqID := req.(map[string]any)["id"].(string)
	task, _ := env.callTool(leaderID, "task_create", map[string]any{"issueId": reqID, "title": "t"})
	taskID := task.(map[string]any)["id"].(string)

	// niuma is still not a project actor: project writes are FORBIDDEN since
	// project_create/project_update are CoS-only; issue/task role gates stay
	// TOOL_FORBIDDEN.
	for _, tc := range []struct {
		tool string
		args map[string]any
		code string
	}{
		{"project_create", map[string]any{"name": "x"}, shared.CodeToolForbidden},
		{"project_update", map[string]any{"projectId": projectID, "description": "x"}, shared.CodeToolForbidden},
		{"issue_create", map[string]any{"projectId": projectID, "title": "x"}, shared.CodeToolForbidden},
		{"task_create", map[string]any{"issueId": reqID, "title": "x"}, shared.CodeToolForbidden},
		{"task_assign", map[string]any{"taskId": taskID, "ownerAgentId": workerID}, shared.CodeToolForbidden},
	} {
		if _, toolErr := env.callTool(workerID, tc.tool, tc.args); toolErr == nil || toolErr.Code != tc.code {
			t.Fatalf("niuma %s: want %s, got %v", tc.tool, tc.code, toolErr)
		}
	}
	// ... and owner-scoped edits stay FORBIDDEN for a non-owner niuma.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"issue_update", map[string]any{"issueId": reqID, "title": "x"}},
		{"task_update", map[string]any{"taskId": taskID, "title": "x"}},
		{"task_status", map[string]any{"taskId": taskID, "status": shared.TaskInProgress}},
		{"task_note", map[string]any{"taskId": taskID, "text": "x"}},
	} {
		if _, toolErr := env.callTool(workerID, tc.tool, tc.args); toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("niuma %s: want FORBIDDEN, got %v", tc.tool, toolErr)
		}
	}

	// A niuma that owns a task may only update progress fields (status,
	// branch, mrUrl); title/brief/completionCriteria/dependsOn/description/
	// ownerAgentId are rejected without writes.
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": workerID}); toolErr != nil {
		t.Fatalf("leader task_assign: %v", toolErr)
	}
	for _, forbidden := range []map[string]any{
		{"taskId": taskID, "description": "own"},
		{"taskId": taskID, "title": "own"},
		{"taskId": taskID, "brief": "own"},
		{"taskId": taskID, "completionCriteria": "own"},
		{"taskId": taskID, "dependsOn": []string{}},
		{"taskId": taskID, "ownerAgentId": ""},
		{"taskId": taskID, "ownerAgentId": nil},
	} {
		if _, toolErr := env.callTool(workerID, "task_update", forbidden); toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("niuma owner task_update %v: want FORBIDDEN, got %v", forbidden, toolErr)
		}
	}
	ownedUpdate, ownErr := env.callTool(workerID, "task_update", map[string]any{
		"taskId": taskID, "status": shared.TaskInProgress, "branch": "feat/own", "mrUrl": "http://mr/own",
	})
	if ownErr != nil {
		t.Fatalf("niuma owner task_update progress fields: %v", ownErr)
	}
	if m := ownedUpdate.(map[string]any); m["status"] != shared.TaskInProgress || m["branch"] != "feat/own" || m["mrUrl"] != "http://mr/own" || m["description"] != "" {
		t.Fatalf("niuma owner task_update result = %v", m)
	}

	// Leader scope is unchanged: own niuma ok, another leader's niuma denied,
	// and a foreign leader still cannot read another leader's issue board.
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": otherWorker}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("leader foreign task_assign: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(otherLeader, "board_read", map[string]any{"issueId": reqID}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader board_read: want FORBIDDEN, got %v", toolErr)
	}

	// D3 §13.5: acceptance_submit stays leader-only (the cos relays the
	// boss's decision via room_say kind=decision); worker_* stays leader-only.
	_, toolErr := env.callTool(secID, "acceptance_submit", map[string]any{"issueId": reqID, "summary": "x"})
	if toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("cos acceptance_submit: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if toolErr.Hint == "" {
		t.Fatalf("cos acceptance_submit denial missing actionable hint")
	}
	if _, toolErr := env.callTool(secID, "worker_spawn", map[string]any{"name": "x"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("cos worker_spawn: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// Leader acceptance submit still works on the leader's own issue.
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{"issueId": reqID, "summary": "done"}); toolErr != nil {
		t.Fatalf("leader acceptance_submit: %v", toolErr)
	}
}
