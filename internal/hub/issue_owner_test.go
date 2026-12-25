package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func requireHubReqProjection(t *testing.T, req map[string]any, ownerID, ownerStatus, ownerName string, inFlight bool, taskIDs []string) {
	t.Helper()
	if got := req["ownerAgentId"]; got != ownerID {
		t.Fatalf("ownerAgentId = %#v, want %q", got, ownerID)
	}
	if got := req["ownerStatus"]; got != ownerStatus {
		t.Fatalf("ownerStatus = %#v, want %q", got, ownerStatus)
	}
	if got, ok := req["ownerName"]; ownerName == "" {
		if ok && got != "" {
			t.Fatalf("ownerName = %#v, want absent/empty", got)
		}
	} else if got != ownerName {
		t.Fatalf("ownerName = %#v, want %q", got, ownerName)
	}
	if got := req["inFlight"]; got != inFlight {
		t.Fatalf("inFlight = %#v, want %v", got, inFlight)
	}
	if got := req["ownerRunning"]; got != false {
		t.Fatalf("ownerRunning = %#v, want false", got)
	}
	count, ok := req["inFlightTaskCount"].(float64)
	if !ok || int(count) != len(taskIDs) {
		t.Fatalf("inFlightTaskCount = %#v, want %d", req["inFlightTaskCount"], len(taskIDs))
	}
	rawIDs, _ := req["inFlightTaskIds"].([]any)
	if len(taskIDs) == 0 {
		if len(rawIDs) != 0 {
			t.Fatalf("inFlightTaskIds = %#v, want absent/empty", req["inFlightTaskIds"])
		}
		return
	}
	if len(rawIDs) != len(taskIDs) {
		t.Fatalf("inFlightTaskIds = %#v, want %v", req["inFlightTaskIds"], taskIDs)
	}
	for i, id := range taskIDs {
		if rawIDs[i] != id {
			t.Fatalf("inFlightTaskIds[%d] = %#v, want %q", i, rawIDs[i], id)
		}
	}
}

func hubErrorPayload(t *testing.T, body map[string]any) (string, string, string, map[string]any) {
	t.Helper()
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("error payload missing: %v", body)
	}
	code, _ := errObj["code"].(string)
	msg, _ := errObj["message"].(string)
	hint, _ := errObj["hint"].(string)
	details, _ := errObj["details"].(map[string]any)
	return code, msg, hint, details
}

// TestIssueOwnerAPIAndBossOverrideHTTP drives the real router:
// list/detail projection, the MCP issue_owner tool under the in-flight
// guard, the Boss-only override endpoint (auth + required reason/scope +
// direct owner change + audit), and the Boss audit read.
func TestIssueOwnerAPIAndBossOverrideHTTP(t *testing.T) {
	env := newTestEnv(t)
	leaderA, tokenA, _ := env.createLeader("Leader A", "dsh", "")
	leaderB, tokenB, _ := env.createLeader("Leader B", "dsh", "")
	leaderC, _, _ := env.createLeader("Leader C", "dsh", "")

	projData, errPayload := env.toolData(tokenA, "project_create", map[string]any{"name": "owner-http"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	reqData, errPayload := env.toolData(tokenA, "issue_create", map[string]any{
		"projectId": projectID, "title": "owner-http-req", "goal": "g", "acceptance": "a",
	})
	if errPayload != nil {
		t.Fatalf("issue_create: %v", errPayload)
	}
	reqMap := reqData.(map[string]any)
	reqID := reqMap["id"].(string)
	requireHubReqProjection(t, reqMap, leaderA, "active", "Leader A", false, nil)

	taskData, errPayload := env.toolData(tokenA, "task_create", map[string]any{
		"issueId": reqID, "title": "in-progress task", "branch": "feat/owner-http",
	})
	if errPayload != nil {
		t.Fatalf("task_create: %v", errPayload)
	}
	taskID := taskData.(map[string]any)["id"].(string)
	if _, errPayload := env.toolData(tokenA, "task_update", map[string]any{
		"taskId": taskID, "status": shared.TaskInProgress,
	}); errPayload != nil {
		t.Fatalf("task_update in_progress: %v", errPayload)
	}

	// --- projection on Boss list/detail, project detail and MCP read ---
	status, body := env.do(http.MethodGet, "/api/v1/issues?projectId="+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issues = %d %v", status, body)
	}
	list := body["data"].(map[string]any)["issues"].([]any)
	if len(list) != 1 {
		t.Fatalf("issues list = %v", list)
	}
	requireHubReqProjection(t, list[0].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	status, body = env.do(http.MethodGet, "/api/v1/issues/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue detail = %d %v", status, body)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["issue"].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET project detail = %d %v", status, body)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["issues"].([]any)[0].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	readData, errPayload := env.toolData(tokenA, "issue_read", map[string]any{"issueId": reqID})
	if errPayload != nil {
		t.Fatalf("issue_read: %v", errPayload)
	}
	requireHubReqProjection(t, readData.(map[string]any)["issue"].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	// --- MCP guard: another leader cannot claim or start work (actionable) ---
	_, errPayload = env.toolData(tokenB, "issue_owner", map[string]any{
		"issueId": reqID, "action": "claim", "reason": "try to take over",
	})
	if errPayload == nil {
		t.Fatalf("leader B claim on in-flight issue: want error")
	}
	if errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("claim on in-flight code = %v, want %s (%v)", errPayload["code"], shared.CodeForbidden, errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") || !strings.Contains(msg, "Leader A") ||
		!strings.Contains(msg, "1 in-progress task(s): "+taskID) {
		t.Fatalf("claim on in-flight message = %q", msg)
	}
	if hint, _ := errPayload["hint"].(string); !strings.Contains(hint, "Boss") || !strings.Contains(hint, "/api/v1/issues/"+reqID+"/owner") {
		t.Fatalf("claim on in-flight hint = %q", hint)
	}
	details, _ := errPayload["details"].(map[string]any)
	if details["protected"] != true || details["ownerAgentId"] != leaderA || details["inFlight"] != true {
		t.Fatalf("claim on in-flight details = %#v", errPayload["details"])
	}

	_, errPayload = env.toolData(tokenB, "task_create", map[string]any{"issueId": reqID, "title": "hijack work"})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("leader B task_create on in-flight issue = %v, want FORBIDDEN", errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") {
		t.Fatalf("task_create guard message = %q", msg)
	}

	// --- Boss override HTTP: auth + required fields ---
	overridePath := "/api/v1/issues/" + reqID + "/owner"
	validBody := map[string]any{"ownerAgentId": leaderC, "reason": "Boss reassigns in-flight work", "scope": "in-flight"}
	if status, body := env.do(http.MethodPost, overridePath, "", validBody); status != http.StatusUnauthorized {
		t.Fatalf("override without token = %d %v, want 401", status, body)
	}
	if status, body := env.do(http.MethodPost, overridePath, tokenB, validBody); status != http.StatusForbidden {
		t.Fatalf("override with agent token = %d %v, want 403", status, body)
	}
	for name, bad := range map[string]map[string]any{
		"missing ownerAgentId": {"reason": "r", "scope": "in-flight"},
		"missing reason":       {"ownerAgentId": leaderC, "scope": "in-flight"},
		"blank reason":         {"ownerAgentId": leaderC, "reason": "   ", "scope": "in-flight"},
		"missing scope":        {"ownerAgentId": leaderC, "reason": "r"},
		"blank scope":          {"ownerAgentId": leaderC, "reason": "r", "scope": "  "},
	} {
		status, body := env.do(http.MethodPost, overridePath, env.boss, bad)
		if status != http.StatusBadRequest {
			t.Fatalf("override %s = %d %v, want 400", name, status, body)
		}
		code, _, _, _ := hubErrorPayload(t, body)
		if code != shared.CodeBadArg {
			t.Fatalf("override %s code = %q, want BAD_ARG", name, code)
		}
	}
	// Rejected overrides leave the owner unchanged and write no audit rows.
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue after bad overrides = %d", status)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["issue"].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})
	status, body = env.do(http.MethodGet, overridePath+"/audits", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET owner audits before override = %d %v", status, body)
	}
	if audits := body["data"].(map[string]any)["audits"].([]any); len(audits) != 0 {
		t.Fatalf("audits before override = %v, want empty", audits)
	}

	// --- valid Boss override: assign C regardless of in-flight ---
	status, body = env.do(http.MethodPost, overridePath, env.boss, validBody)
	if status != http.StatusOK {
		t.Fatalf("Boss override = %d %v", status, body)
	}
	out := body["data"].(map[string]any)
	if out["changed"] != true || out["action"] != "override" || out["previousOwnerAgentId"] != leaderA {
		t.Fatalf("Boss override result meta = %v", out)
	}
	requireHubReqProjection(t, out["issue"].(map[string]any), leaderC, "active", "Leader C", true, []string{taskID})

	// The new owner is visible on detail and protected from non-Boss actors;
	// the override did not issue any bypass token.
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue after override = %d", status)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["issue"].(map[string]any), leaderC, "active", "Leader C", true, []string{taskID})
	_, errPayload = env.toolData(tokenB, "issue_owner", map[string]any{"issueId": reqID, "action": "claim"})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("non-Boss claim after override = %v, want FORBIDDEN", errPayload)
	}

	// --- Boss audit read: actor/when/from/to/reason/scope ---
	auditsPath := overridePath + "/audits"
	status, body = env.do(http.MethodGet, auditsPath, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET owner audits = %d %v", status, body)
	}
	audits := body["data"].(map[string]any)["audits"].([]any)
	if len(audits) != 1 {
		t.Fatalf("owner audits = %v, want 1", audits)
	}
	audit := audits[0].(map[string]any)
	if audit["actorId"] != shared.BossMemberID || audit["action"] != "issue.owner.override" ||
		audit["target"] != reqID || audit["createdAt"] == "" {
		t.Fatalf("owner audit row = %v", audit)
	}
	auditDetail, _ := audit["detail"].(map[string]any)
	if auditDetail["from"] != leaderA || auditDetail["to"] != leaderC ||
		auditDetail["reason"] != "Boss reassigns in-flight work" || auditDetail["scope"] != "in-flight" ||
		auditDetail["override"] != true || auditDetail["inFlight"] != true || auditDetail["fromOwnerStatus"] != "active" {
		t.Fatalf("owner audit detail = %v", auditDetail)
	}
	if status, _ := env.do(http.MethodGet, auditsPath, tokenB, nil); status != http.StatusForbidden {
		t.Fatalf("owner audits with agent token = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodGet, auditsPath, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("owner audits without token = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/issues/iss_missing_owner/owner/audits", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("owner audits of unknown issue = %d, want 404", status)
	}

	// --- Boss release override (explicit empty ownerAgentId) ---
	status, body = env.do(http.MethodPost, overridePath, env.boss, map[string]any{
		"ownerAgentId": "", "reason": "Boss releases in-flight issue", "scope": "owner",
	})
	if status != http.StatusOK {
		t.Fatalf("Boss release override = %d %v", status, body)
	}
	out = body["data"].(map[string]any)
	if out["changed"] != true || out["action"] != "override" || out["previousOwnerAgentId"] != leaderC {
		t.Fatalf("Boss release result meta = %v", out)
	}
	requireHubReqProjection(t, out["issue"].(map[string]any), "", "none", "", true, []string{taskID})

	status, body = env.do(http.MethodGet, auditsPath, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET owner audits after release = %d %v", status, body)
	}
	audits = body["data"].(map[string]any)["audits"].([]any)
	if len(audits) != 2 {
		t.Fatalf("owner audits after release = %d, want 2", len(audits))
	}
	newest := audits[0].(map[string]any)
	newestDetail, _ := newest["detail"].(map[string]any)
	if newest["action"] != "issue.owner.override" || newestDetail["from"] != leaderC || newestDetail["to"] != "" ||
		newestDetail["reason"] != "Boss releases in-flight issue" || newestDetail["scope"] != "owner" {
		t.Fatalf("newest owner audit = %v", newest)
	}

	// --- after release, the MCP ownership path can claim the unowned
	// issue; the claim is audited too ---
	claimed, errPayload := env.toolData(tokenB, "issue_owner", map[string]any{
		"issueId": reqID, "action": "claim", "reason": "claim after Boss release",
	})
	if errPayload != nil {
		t.Fatalf("leader B claim after release: %v", errPayload)
	}
	claimedMap := claimed.(map[string]any)
	if claimedMap["changed"] != true || claimedMap["action"] != "claim" || claimedMap["previousOwnerAgentId"] != "" ||
		claimedMap["issue"].(map[string]any)["ownerAgentId"] != leaderB {
		t.Fatalf("claim after release result = %v", claimedMap)
	}
	requireHubReqProjection(t, claimedMap["issue"].(map[string]any), leaderB, "active", "Leader B", true, []string{taskID})

	status, body = env.do(http.MethodGet, auditsPath, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET owner audits after claim = %d %v", status, body)
	}
	audits = body["data"].(map[string]any)["audits"].([]any)
	if len(audits) != 3 {
		t.Fatalf("owner audits after claim = %d, want 3", len(audits))
	}
	claimAudit := audits[0].(map[string]any)
	claimDetail, _ := claimAudit["detail"].(map[string]any)
	if claimAudit["actorId"] != leaderB || claimAudit["action"] != "issue.claim" ||
		claimDetail["from"] != "" || claimDetail["to"] != leaderB || claimDetail["fromOwnerStatus"] != "none" ||
		claimDetail["reason"] != "claim after Boss release" {
		t.Fatalf("claim audit = %v", claimAudit)
	}

	// The claimed issue is active/in-flight again: leader A is blocked.
	_, errPayload = env.toolData(tokenA, "issue_owner", map[string]any{"issueId": reqID, "action": "release"})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("leader A release after B claim = %v, want FORBIDDEN", errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") || !strings.Contains(msg, "Leader B") {
		t.Fatalf("leader A release guard message = %q", msg)
	}
}

// TestIssueOwnerNonInFlightLeaderAndUpdateRejectionHTTP covers the
// corrected policy end to end over the real router + MCP: ownerRunning alone
// does not make an issue in flight; another leader may claim/transfer a
// non-in-flight issue owned by an active leader; and issue_update
// rejects an ownerAgentId key with BAD_ARG and no side effect.
func TestIssueOwnerNonInFlightLeaderAndUpdateRejectionHTTP(t *testing.T) {
	env := newTestEnv(t)
	leaderA, tokenA, _ := env.createLeader("Leader A", "dsh", "")
	leaderB, tokenB, _ := env.createLeader("Leader B", "dsh", "")
	leaderC, tokenC, _ := env.createLeader("Leader C", "dsh", "")

	projData, errPayload := env.toolData(tokenA, "project_create", map[string]any{"name": "owner-nonflight-http"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	reqData, errPayload := env.toolData(tokenA, "issue_create", map[string]any{
		"projectId": projectID, "title": "nonflight-req", "goal": "g", "acceptance": "a",
	})
	if errPayload != nil {
		t.Fatalf("issue_create: %v", errPayload)
	}
	reqID := reqData.(map[string]any)["id"].(string)

	// ownerRunning is informational only: leader A is running, there is no
	// task, so the issue is NOT in flight.
	if err := env.store.UpdateAgentStatus(context.Background(), leaderA, shared.AgentRunning, "sess-nonflight", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set leader A running: %v", err)
	}
	status, body := env.do(http.MethodGet, "/api/v1/issues/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue detail = %d %v", status, body)
	}
	detail := body["data"].(map[string]any)["issue"].(map[string]any)
	if detail["ownerRunning"] != true || detail["inFlight"] != false || detail["inFlightTaskCount"] != float64(0) {
		t.Fatalf("ownerRunning-only projection = %v", detail)
	}

	// Another leader may claim the active-other, non-in-flight issue
	// even while the current owner agent happens to be running.
	claimData, errPayload := env.toolData(tokenB, "issue_owner", map[string]any{
		"issueId": reqID, "action": "claim", "reason": "owner is only running, no in-progress task",
	})
	if errPayload != nil {
		t.Fatalf("leader B claim non-in-flight issue: %v", errPayload)
	}
	claimed := claimData.(map[string]any)
	if claimed["changed"] != true || claimed["action"] != "claim" || claimed["previousOwnerAgentId"] != leaderA {
		t.Fatalf("leader B claim result = %v", claimed)
	}
	requireHubReqProjection(t, claimed["issue"].(map[string]any), leaderB, "active", "Leader B", false, nil)
	if err := env.store.UpdateAgentStatus(context.Background(), leaderA, shared.AgentIdle, "sess-nonflight", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("reset leader A idle: %v", err)
	}

	// issue_update must reject an ownerAgentId key with an actionable
	// BAD_ARG; the same call's title change must not be applied.
	_, errPayload = env.toolData(tokenB, "issue_update", map[string]any{
		"issueId": reqID, "title": "should-not-apply", "ownerAgentId": leaderA,
	})
	if errPayload == nil {
		t.Fatalf("issue_update with ownerAgentId: want BAD_ARG")
	}
	if errPayload["code"] != shared.CodeBadArg {
		t.Fatalf("issue_update with ownerAgentId code = %v, want BAD_ARG", errPayload["code"])
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "issue_owner") || !strings.Contains(msg, "claim|transfer|release") {
		t.Fatalf("issue_update ownerAgentId message = %q", msg)
	}
	if hint, _ := errPayload["hint"].(string); !strings.Contains(hint, "issue_owner") ||
		!strings.Contains(hint, "claim|transfer|release") || !strings.Contains(hint, "/api/v1/issues/"+reqID+"/owner") {
		t.Fatalf("issue_update ownerAgentId hint = %q", hint)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue after rejected update = %d", status)
	}
	after := body["data"].(map[string]any)["issue"].(map[string]any)
	if after["ownerAgentId"] != leaderB || after["title"] != "nonflight-req" {
		t.Fatalf("rejected issue_update changed issue = %v", after)
	}

	// Another active-other non-in-flight change: leader A transfers to C and
	// leader C releases; both are allowed for leaders when nothing is in progress.
	transferData, errPayload := env.toolData(tokenA, "issue_owner", map[string]any{
		"issueId": reqID, "action": "transfer", "ownerAgentId": leaderC, "reason": "rebalance",
	})
	if errPayload != nil {
		t.Fatalf("leader A transfer active non-in-flight issue: %v", errPayload)
	}
	if got := transferData.(map[string]any); got["changed"] != true || got["action"] != "transfer" ||
		got["issue"].(map[string]any)["ownerAgentId"] != leaderC {
		t.Fatalf("leader A transfer result = %v", got)
	}
	relData, errPayload := env.toolData(tokenC, "issue_owner", map[string]any{
		"issueId": reqID, "action": "release", "reason": "return to pool",
	})
	if errPayload != nil {
		t.Fatalf("leader C release own non-in-flight issue: %v", errPayload)
	}
	if got := relData.(map[string]any); got["changed"] != true || got["action"] != "release" ||
		got["issue"].(map[string]any)["ownerAgentId"] != "" {
		t.Fatalf("leader C release result = %v", got)
	}

	// In-flight protection still applies once an in_progress task exists:
	// leader A claims the unowned issue, marks a task in progress, and
	// leader B is then blocked from claiming it.
	claimAgain, errPayload := env.toolData(tokenA, "issue_owner", map[string]any{
		"issueId": reqID, "action": "claim", "reason": "pick up released non-in-flight issue",
	})
	if errPayload != nil {
		t.Fatalf("leader A claim after release: %v", errPayload)
	}
	if got := claimAgain.(map[string]any); got["changed"] != true || got["issue"].(map[string]any)["ownerAgentId"] != leaderA {
		t.Fatalf("leader A claim after release result = %v", got)
	}
	taskData, errPayload := env.toolData(tokenA, "task_create", map[string]any{
		"issueId": reqID, "title": "in-progress task",
	})
	if errPayload != nil {
		t.Fatalf("task_create: %v", errPayload)
	}
	taskID := taskData.(map[string]any)["id"].(string)
	if _, errPayload := env.toolData(tokenA, "task_update", map[string]any{
		"taskId": taskID, "status": shared.TaskInProgress,
	}); errPayload != nil {
		t.Fatalf("task_update in_progress: %v", errPayload)
	}
	_, errPayload = env.toolData(tokenB, "issue_owner", map[string]any{
		"issueId": reqID, "action": "claim",
	})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("leader B claim after in_progress task = %v, want FORBIDDEN", errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") || !strings.Contains(msg, "in-progress task") {
		t.Fatalf("in-flight claim guard message = %q", msg)
	}
}
