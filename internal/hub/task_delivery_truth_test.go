package hub

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func hubTaskMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected task map, got %T (%#v)", v, v)
	}
	return m
}

// TestTaskDeliveryTruthHTTPAndMCP covers the H2 HTTP/MCP surface: task_assign
// rejects a stopped target with actionable error details over MCP; task read
// endpoints expose task-truth flags; GET /api/v1/tasks/stale lists flagged
// tasks; POST /api/v1/requirements/{id}/tasks/reconcile requires an explicit
// reason, is Boss-only/audited, and resets a stale in_progress task.
func TestTaskDeliveryTruthHTTPAndMCP(t *testing.T) {
	env := newTestEnv(t)
	leaderID, token, _ := env.createLeader("Leader Truth", "fake", "")
	_, otherToken, _ := env.createLeader("Other Leader", "fake", "")

	spawn := func(name string) string {
		data, errPayload := env.toolData(token, "worker_spawn", map[string]any{"name": name, "prompt": "do the work"})
		if errPayload != nil {
			t.Fatalf("worker_spawn %s: %v", name, errPayload)
		}
		return data.(map[string]any)["agent"].(map[string]any)["id"].(string)
	}
	fastID := spawn("Fast Diana")
	otherID := spawn("Brave Alice")
	if _, errPayload := env.toolData(token, "worker_stop", map[string]any{"agentId": fastID}); errPayload != nil {
		t.Fatalf("worker_stop: %v", errPayload)
	}

	projData, errPayload := env.toolData(token, "project_create", map[string]any{"name": "truth-http"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	reqData, errPayload := env.toolData(token, "requirement_create", map[string]any{"projectId": projectID, "title": "truth-http-req"})
	if errPayload != nil {
		t.Fatalf("requirement_create: %v", errPayload)
	}
	reqID := reqData.(map[string]any)["id"].(string)
	newTask := func(title string) string {
		data, errPayload := env.toolData(token, "task_create", map[string]any{"requirementId": reqID, "title": title})
		if errPayload != nil {
			t.Fatalf("task_create %s: %v", title, errPayload)
		}
		return data.(map[string]any)["id"].(string)
	}
	taskID := newTask("rejected-target-task")

	// MCP: task_assign to stopped Fast Diana -> CONFLICT with who/why/details/hint.
	_, errPayload = env.toolData(token, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": fastID})
	if errPayload == nil {
		t.Fatalf("task_assign to stopped niuma: want error")
	}
	if errPayload["code"] != shared.CodeConflict {
		t.Fatalf("task_assign stopped code = %v, want %s (%v)", errPayload["code"], shared.CodeConflict, errPayload)
	}
	msg, _ := errPayload["message"].(string)
	hint, _ := errPayload["hint"].(string)
	if !strings.Contains(msg, "not runnable") || !strings.Contains(msg, "Fast Diana") || !strings.Contains(msg, "stopped") {
		t.Fatalf("task_assign stopped message = %q", msg)
	}
	if !strings.Contains(hint, "start") || !strings.Contains(hint, "reassign") {
		t.Fatalf("task_assign stopped hint = %q", hint)
	}
	details, _ := errPayload["details"].(map[string]any)
	if details["ownerAgentId"] != fastID || details["ownerStatus"] != shared.AgentStopped || details["runnable"] != false ||
		details["assigned"] != false || details["autoRestart"] != false || details["autoReassign"] != false {
		t.Fatalf("task_assign stopped details = %#v", details)
	}
	// No fake assignment: task still backlog owned by the creator.
	status, body := env.do(http.MethodGet, "/api/v1/tasks/"+taskID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET task = %d %v", status, body)
	}
	taskMap := hubTaskMap(t, body["data"])
	if taskMap["status"] != shared.TaskBacklog || taskMap["ownerAgentId"] != leaderID || taskMap["stale"] != false {
		t.Fatalf("task after rejected assign = %#v", taskMap)
	}
	// Rejected assignment is audited (who/why/source).
	var rdetail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'task.assign.rejected' AND target = ? ORDER BY id DESC LIMIT 1`, taskID).Scan(&rdetail); err != nil {
		t.Fatalf("task.assign.rejected audit missing: %v", err)
	}
	rd := map[string]any{}
	if err := json.Unmarshal([]byte(rdetail), &rd); err != nil || rd["ownerAgentId"] != fastID || rd["ownerStatus"] != shared.AgentStopped ||
		rd["errorCode"] != shared.CodeConflict || rd["source"] != "task_assign" || rd["autoRestart"] != false {
		t.Fatalf("task.assign.rejected audit = %#v err=%v", rd, err)
	}

	// Assign to a runnable target succeeds + auto in_progress.
	task2 := newTask("healthy-in-progress-task")
	assigned, errPayload := env.toolData(token, "task_assign", map[string]any{"taskId": task2, "ownerAgentId": otherID})
	if errPayload != nil {
		t.Fatalf("task_assign runnable: %v", errPayload)
	}
	am := assigned.(map[string]any)
	if am["ownerAgentId"] != otherID || am["status"] != shared.TaskInProgress || am["ownerRunnable"] != true || am["stale"] != false {
		t.Fatalf("task_assign runnable result = %#v", am)
	}

	// Seed a legacy stale in_progress with a missing owner directly in the DB
	// (simulates pre-rollout data); no read may silently rewrite it.
	if _, err := env.db.Exec(`UPDATE tasks SET status = 'in_progress', owner_agent_id = 'ghost-owner' WHERE id = ?`, taskID); err != nil {
		t.Fatalf("seed legacy task: %v", err)
	}
	status, body = env.do(http.MethodGet, "/api/v1/requirements/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirement detail = %d %v", status, body)
	}
	detail := body["data"].(map[string]any)
	reqMap := detail["requirement"].(map[string]any)
	if reqMap["inFlight"] != true || reqMap["inFlightTaskCount"] != float64(2) {
		t.Fatalf("requirement inFlight = %#v, want true/2 (inFlight stays has in_progress)", reqMap)
	}
	var staleTask map[string]any
	for _, item := range detail["tasks"].([]any) {
		m := item.(map[string]any)
		if m["id"] == taskID {
			staleTask = m
		}
	}
	if staleTask == nil || staleTask["stale"] != true || staleTask["unowned"] != false || staleTask["ownerAgentStatus"] != "missing" ||
		staleTask["ownerRunnable"] != false || staleTask["awaitingAcceptance"] != false {
		t.Fatalf("stale task read projection = %#v", staleTask)
	}
	reasons, _ := staleTask["staleReasons"].([]any)
	if len(reasons) != 1 || reasons[0] != "owner_not_runnable" {
		t.Fatalf("stale task reasons = %#v", staleTask["staleReasons"])
	}

	// GET /api/v1/tasks?requirementId= is decorated too.
	status, body = env.do(http.MethodGet, "/api/v1/tasks?requirementId="+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET tasks = %d %v", status, body)
	}
	foundStale := false
	for _, item := range body["data"].(map[string]any)["tasks"].([]any) {
		m := item.(map[string]any)
		if m["id"] == taskID {
			foundStale = m["stale"] == true && m["ownerAgentStatus"] == "missing"
		}
		if m["id"] == task2 && m["stale"] != false {
			t.Fatalf("healthy task flagged stale: %#v", m)
		}
	}
	if !foundStale {
		t.Fatalf("GET tasks did not expose stale flags: %v", body["data"])
	}

	// GET /api/v1/tasks/stale: static route must not be swallowed by /tasks/{id}.
	status, body = env.do(http.MethodGet, "/api/v1/tasks/stale", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET stale tasks = %d %v", status, body)
	}
	staleList := body["data"].(map[string]any)["tasks"].([]any)
	staleIDs := map[string]bool{}
	for _, item := range staleList {
		m := item.(map[string]any)
		staleIDs[m["id"].(string)] = true
		if m["stale"] != true && m["awaitingAcceptance"] != true {
			t.Fatalf("stale list returned unflagged task: %#v", m)
		}
	}
	if !staleIDs[taskID] || staleIDs[task2] {
		t.Fatalf("GET stale tasks = %v, want only %s (not healthy %s)", staleIDs, taskID, task2)
	}

	// Reconcile is Boss-only.
	if status, body := env.do(http.MethodPost, "/api/v1/requirements/"+reqID+"/tasks/reconcile", otherToken, map[string]any{"reason": "nope"}); status == http.StatusOK {
		t.Fatalf("non-Boss reconcile succeeded: %d %v", status, body)
	}
	// Empty reason is rejected (audited path requires a reason); no state change.
	status, body = env.do(http.MethodPost, "/api/v1/requirements/"+reqID+"/tasks/reconcile", env.boss, map[string]any{})
	if status != http.StatusBadRequest {
		t.Fatalf("reconcile without reason status = %d %v, want 400", status, body)
	}
	if code, _, _, _ := hubErrorPayload(t, body); code != shared.CodeBadArg {
		t.Fatalf("reconcile without reason code = %s, want BAD_ARG", code)
	}
	var stillStatus string
	if err := env.db.QueryRow(`SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&stillStatus); err != nil || stillStatus != shared.TaskInProgress {
		t.Fatalf("rejected reconcile changed task: %q err=%v", stillStatus, err)
	}
	// Explicit reconcile resets only the stale in_progress task to backlog.
	status, body = env.do(http.MethodPost, "/api/v1/requirements/"+reqID+"/tasks/reconcile", env.boss, map[string]any{"reason": "legacy stale in-progress cleanup"})
	if status != http.StatusOK {
		t.Fatalf("reconcile = %d %v", status, body)
	}
	res := body["data"].(map[string]any)
	changed, _ := res["changed"].([]any)
	if len(changed) != 1 {
		t.Fatalf("reconcile changed = %#v, want 1", res["changed"])
	}
	ch := changed[0].(map[string]any)
	if ch["taskId"] != taskID || ch["from"] != shared.TaskInProgress || ch["to"] != shared.TaskBacklog {
		t.Fatalf("reconcile change = %#v", ch)
	}
	after := hubTaskMap(t, res["requirement"])
	if after["inFlight"] != true || after["inFlightTaskCount"] != float64(1) {
		t.Fatalf("after reconcile inFlight = %#v, want true/1 (healthy task remains)", after)
	}
	resTasks := res["tasks"].([]any)
	for _, item := range resTasks {
		m := item.(map[string]any)
		if m["id"] == taskID && (m["status"] != shared.TaskBacklog || m["stale"] != false || m["unowned"] != false || m["ownerAgentStatus"] != "missing") {
			t.Fatalf("reconciled stale task projection = %#v", m)
		}
		if m["id"] == task2 && (m["status"] != shared.TaskInProgress || m["stale"] != false) {
			t.Fatalf("healthy task touched by reconcile: %#v", m)
		}
	}
	// Audited: summary + per-task task.status (auto/source=reconcile) actor=boss.
	var adetail string
	var aactor string
	if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'requirement.tasks.reconcile' AND target = ? ORDER BY id DESC LIMIT 1`, reqID).Scan(&aactor, &adetail); err != nil {
		t.Fatalf("requirement.tasks.reconcile audit: %v", err)
	}
	ad := map[string]any{}
	if err := json.Unmarshal([]byte(adetail), &ad); err != nil || aactor != shared.BossMemberID || ad["reason"] != "legacy stale in-progress cleanup" ||
		ad["changedCount"] != float64(1) || ad["autoRestart"] != false || ad["autoReassign"] != false {
		t.Fatalf("reconcile audit actor=%s detail=%#v err=%v", aactor, ad, err)
	}
	var tdetail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'task.status' AND target = ? ORDER BY id DESC LIMIT 1`, taskID).Scan(&tdetail); err != nil {
		t.Fatalf("reconcile task.status audit: %v", err)
	}
	td := map[string]any{}
	if err := json.Unmarshal([]byte(tdetail), &td); err != nil || td["status"] != shared.TaskBacklog || td["fromStatus"] != shared.TaskInProgress ||
		td["auto"] != true || td["source"] != "reconcile" || td["requirementId"] != reqID {
		t.Fatalf("reconcile task.status audit = %#v err=%v", td, err)
	}
	// No agent was started/reassigned by reconcile or rejection.
	if got := env.rt.spawnCountFor(fastID); got != 1 {
		t.Fatalf("Fast Diana spawn count = %d, want 1 (no auto-restart)", got)
	}
}
