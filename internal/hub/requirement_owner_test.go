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

// TestRequirementOwnerAPIAndBossOverrideHTTP drives the real router:
// list/detail projection, the MCP requirement_owner tool under the in-flight
// guard, the Boss-only override endpoint (auth + required reason/scope +
// direct owner change + audit), and the Boss audit read.
func TestRequirementOwnerAPIAndBossOverrideHTTP(t *testing.T) {
	env := newTestEnv(t)
	leaderA, tokenA, _ := env.createLeader("Leader A", "dsh", "")
	leaderB, tokenB, _ := env.createLeader("Leader B", "dsh", "")
	leaderC, _, _ := env.createLeader("Leader C", "dsh", "")

	projData, errPayload := env.toolData(tokenA, "project_create", map[string]any{"name": "owner-http"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	reqData, errPayload := env.toolData(tokenA, "requirement_create", map[string]any{
		"projectId": projectID, "title": "owner-http-req", "goal": "g", "acceptance": "a",
	})
	if errPayload != nil {
		t.Fatalf("requirement_create: %v", errPayload)
	}
	reqMap := reqData.(map[string]any)
	reqID := reqMap["id"].(string)
	requireHubReqProjection(t, reqMap, leaderA, "active", "Leader A", false, nil)

	taskData, errPayload := env.toolData(tokenA, "task_create", map[string]any{
		"requirementId": reqID, "title": "in-progress task", "branch": "feat/owner-http",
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
	status, body := env.do(http.MethodGet, "/api/v1/requirements?projectId="+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirements = %d %v", status, body)
	}
	list := body["data"].(map[string]any)["requirements"].([]any)
	if len(list) != 1 {
		t.Fatalf("requirements list = %v", list)
	}
	requireHubReqProjection(t, list[0].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	status, body = env.do(http.MethodGet, "/api/v1/requirements/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirement detail = %d %v", status, body)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["requirement"].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET project detail = %d %v", status, body)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["requirements"].([]any)[0].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	readData, errPayload := env.toolData(tokenA, "requirement_read", map[string]any{"requirementId": reqID})
	if errPayload != nil {
		t.Fatalf("requirement_read: %v", errPayload)
	}
	requireHubReqProjection(t, readData.(map[string]any)["requirement"].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})

	// --- MCP guard: another leader cannot claim or start work (actionable) ---
	_, errPayload = env.toolData(tokenB, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "claim", "reason": "try to take over",
	})
	if errPayload == nil {
		t.Fatalf("leader B claim on in-flight requirement: want error")
	}
	if errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("claim on in-flight code = %v, want %s (%v)", errPayload["code"], shared.CodeForbidden, errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") || !strings.Contains(msg, "Leader A") ||
		!strings.Contains(msg, "1 in-progress task(s): "+taskID) {
		t.Fatalf("claim on in-flight message = %q", msg)
	}
	if hint, _ := errPayload["hint"].(string); !strings.Contains(hint, "Boss") || !strings.Contains(hint, "/api/v1/requirements/"+reqID+"/owner") {
		t.Fatalf("claim on in-flight hint = %q", hint)
	}
	details, _ := errPayload["details"].(map[string]any)
	if details["protected"] != true || details["ownerAgentId"] != leaderA || details["inFlight"] != true {
		t.Fatalf("claim on in-flight details = %#v", errPayload["details"])
	}

	_, errPayload = env.toolData(tokenB, "task_create", map[string]any{"requirementId": reqID, "title": "hijack work"})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("leader B task_create on in-flight requirement = %v, want FORBIDDEN", errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") {
		t.Fatalf("task_create guard message = %q", msg)
	}

	// --- Boss override HTTP: auth + required fields ---
	overridePath := "/api/v1/requirements/" + reqID + "/owner"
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
	status, body = env.do(http.MethodGet, "/api/v1/requirements/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirement after bad overrides = %d", status)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["requirement"].(map[string]any), leaderA, "active", "Leader A", true, []string{taskID})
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
	requireHubReqProjection(t, out["requirement"].(map[string]any), leaderC, "active", "Leader C", true, []string{taskID})

	// The new owner is visible on detail and protected from non-Boss actors;
	// the override did not issue any bypass token.
	status, body = env.do(http.MethodGet, "/api/v1/requirements/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirement after override = %d", status)
	}
	requireHubReqProjection(t, body["data"].(map[string]any)["requirement"].(map[string]any), leaderC, "active", "Leader C", true, []string{taskID})
	_, errPayload = env.toolData(tokenB, "requirement_owner", map[string]any{"requirementId": reqID, "action": "claim"})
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
	if audit["actorId"] != shared.BossMemberID || audit["action"] != "requirement.owner.override" ||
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
	if status, _ := env.do(http.MethodGet, "/api/v1/requirements/req_missing_owner/owner/audits", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("owner audits of unknown requirement = %d, want 404", status)
	}

	// --- Boss release override (explicit empty ownerAgentId) ---
	status, body = env.do(http.MethodPost, overridePath, env.boss, map[string]any{
		"ownerAgentId": "", "reason": "Boss releases in-flight requirement", "scope": "owner",
	})
	if status != http.StatusOK {
		t.Fatalf("Boss release override = %d %v", status, body)
	}
	out = body["data"].(map[string]any)
	if out["changed"] != true || out["action"] != "override" || out["previousOwnerAgentId"] != leaderC {
		t.Fatalf("Boss release result meta = %v", out)
	}
	requireHubReqProjection(t, out["requirement"].(map[string]any), "", "none", "", true, []string{taskID})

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
	if newest["action"] != "requirement.owner.override" || newestDetail["from"] != leaderC || newestDetail["to"] != "" ||
		newestDetail["reason"] != "Boss releases in-flight requirement" || newestDetail["scope"] != "owner" {
		t.Fatalf("newest owner audit = %v", newest)
	}

	// --- after release, the MCP ownership path can claim the unowned
	// requirement; the claim is audited too ---
	claimed, errPayload := env.toolData(tokenB, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "claim", "reason": "claim after Boss release",
	})
	if errPayload != nil {
		t.Fatalf("leader B claim after release: %v", errPayload)
	}
	claimedMap := claimed.(map[string]any)
	if claimedMap["changed"] != true || claimedMap["action"] != "claim" || claimedMap["previousOwnerAgentId"] != "" ||
		claimedMap["requirement"].(map[string]any)["ownerAgentId"] != leaderB {
		t.Fatalf("claim after release result = %v", claimedMap)
	}
	requireHubReqProjection(t, claimedMap["requirement"].(map[string]any), leaderB, "active", "Leader B", true, []string{taskID})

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
	if claimAudit["actorId"] != leaderB || claimAudit["action"] != "requirement.claim" ||
		claimDetail["from"] != "" || claimDetail["to"] != leaderB || claimDetail["fromOwnerStatus"] != "none" ||
		claimDetail["reason"] != "claim after Boss release" {
		t.Fatalf("claim audit = %v", claimAudit)
	}

	// The claimed requirement is active/in-flight again: leader A is blocked.
	_, errPayload = env.toolData(tokenA, "requirement_owner", map[string]any{"requirementId": reqID, "action": "release"})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("leader A release after B claim = %v, want FORBIDDEN", errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") || !strings.Contains(msg, "Leader B") {
		t.Fatalf("leader A release guard message = %q", msg)
	}
}

// TestRequirementOwnerNonInFlightLeaderAndUpdateRejectionHTTP covers the
// corrected policy end to end over the real router + MCP: ownerRunning alone
// does not make a requirement in flight; another leader may claim/transfer a
// non-in-flight requirement owned by an active leader; and requirement_update
// rejects an ownerAgentId key with BAD_ARG and no side effect.
func TestRequirementOwnerNonInFlightLeaderAndUpdateRejectionHTTP(t *testing.T) {
	env := newTestEnv(t)
	leaderA, tokenA, _ := env.createLeader("Leader A", "dsh", "")
	leaderB, tokenB, _ := env.createLeader("Leader B", "dsh", "")
	leaderC, tokenC, _ := env.createLeader("Leader C", "dsh", "")

	projData, errPayload := env.toolData(tokenA, "project_create", map[string]any{"name": "owner-nonflight-http"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	reqData, errPayload := env.toolData(tokenA, "requirement_create", map[string]any{
		"projectId": projectID, "title": "nonflight-req", "goal": "g", "acceptance": "a",
	})
	if errPayload != nil {
		t.Fatalf("requirement_create: %v", errPayload)
	}
	reqID := reqData.(map[string]any)["id"].(string)

	// ownerRunning is informational only: leader A is running, there is no
	// task, so the requirement is NOT in flight.
	if err := env.store.UpdateAgentStatus(context.Background(), leaderA, shared.AgentRunning, "sess-nonflight", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set leader A running: %v", err)
	}
	status, body := env.do(http.MethodGet, "/api/v1/requirements/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirement detail = %d %v", status, body)
	}
	detail := body["data"].(map[string]any)["requirement"].(map[string]any)
	if detail["ownerRunning"] != true || detail["inFlight"] != false || detail["inFlightTaskCount"] != float64(0) {
		t.Fatalf("ownerRunning-only projection = %v", detail)
	}

	// Another leader may claim the active-other, non-in-flight requirement
	// even while the current owner agent happens to be running.
	claimData, errPayload := env.toolData(tokenB, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "claim", "reason": "owner is only running, no in-progress task",
	})
	if errPayload != nil {
		t.Fatalf("leader B claim non-in-flight requirement: %v", errPayload)
	}
	claimed := claimData.(map[string]any)
	if claimed["changed"] != true || claimed["action"] != "claim" || claimed["previousOwnerAgentId"] != leaderA {
		t.Fatalf("leader B claim result = %v", claimed)
	}
	requireHubReqProjection(t, claimed["requirement"].(map[string]any), leaderB, "active", "Leader B", false, nil)
	if err := env.store.UpdateAgentStatus(context.Background(), leaderA, shared.AgentIdle, "sess-nonflight", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("reset leader A idle: %v", err)
	}

	// requirement_update must reject an ownerAgentId key with an actionable
	// BAD_ARG; the same call's title change must not be applied.
	_, errPayload = env.toolData(tokenB, "requirement_update", map[string]any{
		"requirementId": reqID, "title": "should-not-apply", "ownerAgentId": leaderA,
	})
	if errPayload == nil {
		t.Fatalf("requirement_update with ownerAgentId: want BAD_ARG")
	}
	if errPayload["code"] != shared.CodeBadArg {
		t.Fatalf("requirement_update with ownerAgentId code = %v, want BAD_ARG", errPayload["code"])
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "requirement_owner") || !strings.Contains(msg, "claim|transfer|release") {
		t.Fatalf("requirement_update ownerAgentId message = %q", msg)
	}
	if hint, _ := errPayload["hint"].(string); !strings.Contains(hint, "requirement_owner") ||
		!strings.Contains(hint, "claim|transfer|release") || !strings.Contains(hint, "/api/v1/requirements/"+reqID+"/owner") {
		t.Fatalf("requirement_update ownerAgentId hint = %q", hint)
	}
	status, body = env.do(http.MethodGet, "/api/v1/requirements/"+reqID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET requirement after rejected update = %d", status)
	}
	after := body["data"].(map[string]any)["requirement"].(map[string]any)
	if after["ownerAgentId"] != leaderB || after["title"] != "nonflight-req" {
		t.Fatalf("rejected requirement_update changed requirement = %v", after)
	}

	// Another active-other non-in-flight change: leader A transfers to C and
	// leader C releases; both are allowed for leaders when nothing is in progress.
	transferData, errPayload := env.toolData(tokenA, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "transfer", "ownerAgentId": leaderC, "reason": "rebalance",
	})
	if errPayload != nil {
		t.Fatalf("leader A transfer active non-in-flight requirement: %v", errPayload)
	}
	if got := transferData.(map[string]any); got["changed"] != true || got["action"] != "transfer" ||
		got["requirement"].(map[string]any)["ownerAgentId"] != leaderC {
		t.Fatalf("leader A transfer result = %v", got)
	}
	relData, errPayload := env.toolData(tokenC, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "release", "reason": "return to pool",
	})
	if errPayload != nil {
		t.Fatalf("leader C release own non-in-flight requirement: %v", errPayload)
	}
	if got := relData.(map[string]any); got["changed"] != true || got["action"] != "release" ||
		got["requirement"].(map[string]any)["ownerAgentId"] != "" {
		t.Fatalf("leader C release result = %v", got)
	}

	// In-flight protection still applies once an in_progress task exists:
	// leader A claims the unowned requirement, marks a task in progress, and
	// leader B is then blocked from claiming it.
	claimAgain, errPayload := env.toolData(tokenA, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "claim", "reason": "pick up released non-in-flight requirement",
	})
	if errPayload != nil {
		t.Fatalf("leader A claim after release: %v", errPayload)
	}
	if got := claimAgain.(map[string]any); got["changed"] != true || got["requirement"].(map[string]any)["ownerAgentId"] != leaderA {
		t.Fatalf("leader A claim after release result = %v", got)
	}
	taskData, errPayload := env.toolData(tokenA, "task_create", map[string]any{
		"requirementId": reqID, "title": "in-progress task",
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
	_, errPayload = env.toolData(tokenB, "requirement_owner", map[string]any{
		"requirementId": reqID, "action": "claim",
	})
	if errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("leader B claim after in_progress task = %v, want FORBIDDEN", errPayload)
	}
	if msg, _ := errPayload["message"].(string); !strings.Contains(msg, "in-flight") || !strings.Contains(msg, "in-progress task") {
		t.Fatalf("in-flight claim guard message = %q", msg)
	}
}
