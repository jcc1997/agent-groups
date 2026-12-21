package hub

import (
	"net/http"
	"testing"

	"agent-groups/internal/domain/shared"
)

func hubClosureItem(t *testing.T, data map[string]any, acceptanceID string) map[string]any {
	t.Helper()
	rows, _ := data["acceptances"].([]any)
	for _, raw := range rows {
		item, _ := raw.(map[string]any)
		if item["id"] == acceptanceID {
			return item
		}
	}
	t.Fatalf("acceptance %s not in response data=%v", acceptanceID, data)
	return nil
}

func hubClosureStrings(t *testing.T, value any) []string {
	t.Helper()
	raw, ok := value.([]any)
	if !ok {
		t.Fatalf("expected JSON array, got %T (%v)", value, value)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("expected string in array, got %T (%v)", item, item)
		}
		out = append(out, s)
	}
	return out
}

func hubClosureHas(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func hubClosureSubmit(t *testing.T, env *testEnv, mcpToken, requirementID, summary string, evidence []string) (string, string) {
	t.Helper()
	data, errPayload := env.toolData(mcpToken, "acceptance_submit", map[string]any{
		"requirementId": requirementID,
		"summary":       summary,
		"howVerified":   "go test ./...\nmake check passed",
		"branch":        "feat/hub-closure",
		"evidence":      evidence,
	})
	if errPayload != nil {
		t.Fatalf("acceptance_submit failed: %v", errPayload)
	}
	m := data.(map[string]any)
	return m["acceptanceId"].(string), m["roomId"].(string)
}

func TestAcceptanceClosureHTTPListSignalsPermissionsAndOutcomes(t *testing.T) {
	env := newTestEnv(t)
	leaderID, mcpToken, _ := env.createLeader("H1 验收 leader", "dsh", "")

	// Empty list is a JSON array (not null) and carries total/generatedAt.
	status, body := env.do(http.MethodGet, "/api/v1/acceptances?status=submitted", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("empty list status = %d body=%v", status, body)
	}
	empty := body["data"].(map[string]any)
	if _, ok := empty["acceptances"].([]any); !ok {
		t.Fatalf("empty acceptances is not an array: %v", empty["acceptances"])
	}
	if empty["total"].(float64) != 0 || empty["generatedAt"] == "" {
		t.Fatalf("empty list metadata = %v", empty)
	}
	// Boss-only read model.
	if status, _ := env.do(http.MethodGet, "/api/v1/acceptances?status=submitted", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no-token list status = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/acceptances?status=submitted", mcpToken, nil); status != http.StatusForbidden {
		t.Fatalf("agent-token list status = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/acceptances?status=bogus", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid status list status = %d, want 400", status)
	}

	// Project + requirements via MCP.
	projData, errPayload := env.toolData(mcpToken, "project_create", map[string]any{"name": "H1 验收项目"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	newReq := func(title string) string {
		data, ep := env.toolData(mcpToken, "requirement_create", map[string]any{
			"projectId": projectID, "title": title, "goal": "g", "acceptance": "a",
		})
		if ep != nil {
			t.Fatalf("requirement_create %q: %v", title, ep)
		}
		return data.(map[string]any)["id"].(string)
	}

	reqA := newReq("登录页改造")
	reqB := newReq("图片池改造")
	reqC := newReq("图片池改造 v2")
	evidence := []string{
		"PR #18 https://github.com/jcc1997/agent-groups/pull/18",
		"commit:0123456789abcdef0123456789abcdef01234567",
		"preview: https://preview.example.com/login",
		"shot: https://cdn.example.com/login.png",
		"make check passed: 12 passed, 0 failed",
	}
	accA1, _ := hubClosureSubmit(t, env, mcpToken, reqA, "已完成登录页", evidence)
	// A card covering a different requirement set stays a separate pending
	// card (the n:1 duplicate case).
	dupData, dupErr := env.toolData(mcpToken, "acceptance_submit", map[string]any{
		"requirementIds": []string{reqA, reqC},
		"summary":        "重复提交",
		"howVerified":    "go test ./...",
		"branch":         "feat/hub-closure",
		"evidence":       evidence,
	})
	if dupErr != nil {
		t.Fatalf("duplicate acceptance_submit: %v", dupErr)
	}
	accA2 := dupData.(map[string]any)["acceptanceId"].(string)
	accB, _ := hubClosureSubmit(t, env, mcpToken, reqB, "旧图片池", []string{"PR #19 https://github.com/jcc1997/agent-groups/pull/19"})

	// Read model: all display fields, parsed links/images/PR/SHA/checks, flags.
	status, body = env.do(http.MethodGet, "/api/v1/acceptances?status=submitted", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d body=%v", status, body)
	}
	list := body["data"].(map[string]any)
	if list["total"].(float64) != 3 {
		t.Fatalf("list total = %v, want 3", list["total"])
	}
	item := hubClosureItem(t, list, accA1)
	if item["requirementId"] != reqA || item["requirementTitle"] != "登录页改造" ||
		item["projectId"] != projectID || item["projectName"] != "H1 验收项目" ||
		item["leaderId"] != leaderID || item["leaderName"] != "H1 验收 leader" ||
		item["round"].(float64) != 1 || item["status"] != shared.AcceptanceSubmitted ||
		item["roomStatus"] != shared.RoomOpen || item["submittedAt"] == "" {
		t.Fatalf("item fields = %v", item)
	}
	if _, ok := item["ageHours"].(float64); !ok {
		t.Fatalf("ageHours not numeric: %v", item["ageHours"])
	}
	if urls := hubClosureStrings(t, item["urls"]); !hubClosureHas(urls, "https://preview.example.com/login") ||
		!hubClosureHas(urls, "https://cdn.example.com/login.png") {
		t.Fatalf("item urls = %v", urls)
	}
	if images := hubClosureStrings(t, item["images"]); len(images) != 1 || images[0] != "https://cdn.example.com/login.png" {
		t.Fatalf("item images = %v", images)
	}
	if prs := hubClosureStrings(t, item["prs"]); !hubClosureHas(prs, "PR #18") {
		t.Fatalf("item prs = %v", prs)
	}
	if shas := hubClosureStrings(t, item["shas"]); !hubClosureHas(shas, "0123456789abcdef0123456789abcdef01234567") {
		t.Fatalf("item shas = %v", shas)
	}
	if checks := hubClosureStrings(t, item["checks"]); !hubClosureHas(checks, "make check passed: 12 passed, 0 failed") ||
		!hubClosureHas(checks, "go test ./...") {
		t.Fatalf("item checks = %v", checks)
	}
	flags := hubClosureStrings(t, item["flags"])
	if !hubClosureHas(flags, shared.AcceptanceFlagDuplicate) {
		t.Fatalf("item flags = %v", flags)
	}
	if second := hubClosureItem(t, list, accA2); !hubClosureHas(hubClosureStrings(t, second["flags"]), shared.AcceptanceFlagDuplicate) {
		t.Fatalf("second duplicate flags = %v", second["flags"])
	}
	// requirementId filter narrows to two cards.
	_, byReqBody := env.do(http.MethodGet, "/api/v1/acceptances?requirementId="+reqA, env.boss, nil)
	byReq := byReqBody["data"].(map[string]any)
	if byReq["total"].(float64) != 2 {
		t.Fatalf("requirementId filter total = %v, want 2", byReq["total"])
	}

	// Reject requires reason: missing/blank reason → 400 with no state change.
	for _, payload := range []any{nil, map[string]any{}, map[string]any{"reason": "   "}} {
		status, _ = env.do(http.MethodPost, "/api/v1/acceptances/"+accA1+"/reject", env.boss, payload)
		if status != http.StatusBadRequest {
			t.Fatalf("reject payload %v status = %d, want 400", payload, status)
		}
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/"+accA1+"/reject", mcpToken, map[string]any{"reason": "x"}); status != http.StatusForbidden {
		t.Fatalf("agent-token reject status = %d, want 403", status)
	}
	// Reject accA1: duplicate accA2 remains → requirement accepting.
	status, body = env.do(http.MethodPost, "/api/v1/acceptances/"+accA1+"/reject", env.boss, map[string]any{"reason": "移动端仍溢出"})
	if status != http.StatusOK {
		t.Fatalf("reject status = %d body=%v", status, body)
	}
	rejected := body["data"].(map[string]any)
	if rejected["changed"] != true || rejected["acceptance"].(map[string]any)["status"] != shared.AcceptanceRejected ||
		rejected["requirement"].(map[string]any)["status"] != shared.RequirementAccepting ||
		rejected["room"].(map[string]any)["status"] != shared.RoomOpen {
		t.Fatalf("reject result = %v", rejected)
	}
	// Audit trail via HTTP: decision actor=boss, reason/round/acceptance/requirement.
	status, body = env.do(http.MethodGet, "/api/v1/acceptances/"+accA1+"/audits", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("audits status = %d body=%v", status, body)
	}
	auditList := body["data"].(map[string]any)
	if auditList["acceptanceId"] != accA1 {
		t.Fatalf("audit acceptanceId = %v", auditList["acceptanceId"])
	}
	audits := auditList["audits"].([]any)
	var decisionAudit map[string]any
	for _, raw := range audits {
		a := raw.(map[string]any)
		if a["action"] == "decision" {
			decisionAudit = a
		}
	}
	if decisionAudit == nil {
		t.Fatalf("decision audit missing: %v", audits)
	}
	if decisionAudit["actorId"] != shared.BossMemberID {
		t.Fatalf("decision audit actor = %v", decisionAudit["actorId"])
	}
	detail, _ := decisionAudit["detail"].(map[string]any)
	if detail["decision"] != "rejected" || detail["reason"] != "移动端仍溢出" ||
		detail["acceptanceId"] != accA1 || detail["requirementId"] != reqA || detail["round"].(float64) != 1 {
		t.Fatalf("decision audit detail = %v", detail)
	}
	// Replay is idempotent (changed=false) and adds no audit row.
	status, body = env.do(http.MethodPost, "/api/v1/acceptances/"+accA1+"/reject", env.boss, map[string]any{"reason": "移动端仍溢出"})
	if status != http.StatusOK || body["data"].(map[string]any)["changed"] != false {
		t.Fatalf("reject replay status=%d body=%v", status, body)
	}
	_, afterReplayAudits := env.do(http.MethodGet, "/api/v1/acceptances/"+accA1+"/audits", env.boss, nil)
	if got := len(afterReplayAudits["data"].(map[string]any)["audits"].([]any)); got != len(audits) {
		t.Fatalf("reject replay audit rows = %d, want %d", got, len(audits))
	}
	// Conflicting outcome after reject → 409; unknown id → 404.
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/"+accA1+"/supersede", env.boss, map[string]any{"reason": "x"}); status != http.StatusConflict {
		t.Fatalf("supersede-after-reject status = %d, want 409", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/msg_missing/reject", env.boss, map[string]any{"reason": "x"}); status != http.StatusNotFound {
		t.Fatalf("reject unknown status = %d, want 404", status)
	}

	// Supersede old requirement card with replacement requirement id.
	status, body = env.do(http.MethodPost, "/api/v1/acceptances/"+accB+"/supersede", env.boss, map[string]any{
		"reason": "由图片池 v2 替代", "supersededBy": reqC,
	})
	if status != http.StatusOK {
		t.Fatalf("supersede status = %d body=%v", status, body)
	}
	super := body["data"].(map[string]any)
	if super["changed"] != true || super["acceptance"].(map[string]any)["status"] != shared.AcceptanceSuperseded ||
		super["requirement"].(map[string]any)["status"] != shared.RequirementCancelled ||
		super["requirement"].(map[string]any)["closedAt"] == "" {
		t.Fatalf("supersede result = %v", super)
	}
	// Replay supersede is idempotent before target validation.
	status, body = env.do(http.MethodPost, "/api/v1/acceptances/"+accB+"/supersede", env.boss, map[string]any{
		"reason": "由图片池 v2 替代", "supersededBy": reqC,
	})
	if status != http.StatusOK || body["data"].(map[string]any)["changed"] != false {
		t.Fatalf("supersede replay status=%d body=%v", status, body)
	}
	_, auditsSupersede := env.do(http.MethodGet, "/api/v1/acceptances/"+accB+"/audits", env.boss, nil)
	foundSupersede := false
	for _, raw := range auditsSupersede["data"].(map[string]any)["audits"].([]any) {
		a := raw.(map[string]any)
		if a["action"] != "acceptance.supersede" {
			continue
		}
		foundSupersede = true
		sd, _ := a["detail"].(map[string]any)
		if a["actorId"] != shared.BossMemberID || sd["reason"] != "由图片池 v2 替代" ||
			sd["supersededBy"] != reqC || sd["round"].(float64) != 1 || sd["outcome"] != "superseded" {
			t.Fatalf("supersede audit = actor %v detail %v", a["actorId"], sd)
		}
	}
	if !foundSupersede {
		t.Fatalf("supersede audit missing: %v", auditsSupersede["data"])
	}
	// Requirement id + outcome status queries expose outcomes (no SQL needed).
	_, reqList := env.do(http.MethodGet, "/api/v1/acceptances?requirementId="+reqB, env.boss, nil)
	if reqList["data"].(map[string]any)["total"].(float64) != 1 ||
		reqList["data"].(map[string]any)["acceptances"].([]any)[0].(map[string]any)["status"] != shared.AcceptanceSuperseded {
		t.Fatalf("requirement outcome query = %v", reqList["data"])
	}
	_, rejectedList := env.do(http.MethodGet, "/api/v1/acceptances?status=rejected", env.boss, nil)
	if rejectedList["data"].(map[string]any)["total"].(float64) != 1 {
		t.Fatalf("rejected list = %v", rejectedList["data"])
	}

	// Withdraw via leader MCP tool; outcome visible through status filter + audit.
	reqW := newReq("撤回需求")
	accW, _ := hubClosureSubmit(t, env, mcpToken, reqW, "先撤回", []string{"PR #20"})
	if _, ep := env.toolData(mcpToken, "acceptance_withdraw", map[string]any{"acceptanceId": accW}); ep != nil {
		t.Fatalf("acceptance_withdraw: %v", ep)
	}
	_, withdrawnList := env.do(http.MethodGet, "/api/v1/acceptances?status=withdrawn", env.boss, nil)
	wData := withdrawnList["data"].(map[string]any)
	if wData["total"].(float64) != 1 || wData["acceptances"].([]any)[0].(map[string]any)["id"] != accW {
		t.Fatalf("withdrawn list = %v", wData)
	}
	_, withdrawAudits := env.do(http.MethodGet, "/api/v1/acceptances/"+accW+"/audits", env.boss, nil)
	foundWithdraw := false
	for _, raw := range withdrawAudits["data"].(map[string]any)["audits"].([]any) {
		a := raw.(map[string]any)
		if a["action"] == "acceptance.withdraw" {
			foundWithdraw = true
			if a["actorId"] != leaderID {
				t.Fatalf("withdraw actor = %v, want %s", a["actorId"], leaderID)
			}
		}
	}
	if !foundWithdraw {
		t.Fatalf("withdraw audit missing: %v", withdrawAudits["data"])
	}
	_, submittedAfter := env.do(http.MethodGet, "/api/v1/acceptances?status=submitted", env.boss, nil)
	// Remaining submitted: accA2 (accB superseded, accA1 rejected, accW withdrawn).
	if submittedAfter["data"].(map[string]any)["total"].(float64) != 1 {
		t.Fatalf("remaining submitted = %v", submittedAfter["data"])
	}
}
