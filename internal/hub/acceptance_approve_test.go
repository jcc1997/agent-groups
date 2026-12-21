package hub

import (
	"context"
	"net/http"
	"testing"

	"agent-groups/internal/domain/shared"
)

// H4: POST /api/v1/acceptances/{id}/approve — Boss-only direct approval that
// does not need an acceptance room or a leader member row. Covers normal
// approval, idempotent replay, role/state errors, and an orphan fixture with no
// leader row and no room row.

func TestAcceptanceApproveHTTPDirectAndOrphan(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	leaderID, mcpToken, _ := env.createLeader("H4 HTTP 直接通过 leader", "dsh", "")

	projData, ep := env.toolData(mcpToken, "project_create", map[string]any{"name": "H4 HTTP 直接通过项目"})
	if ep != nil {
		t.Fatalf("project_create: %v", ep)
	}
	projectID := projData.(map[string]any)["id"].(string)
	newReq := func(title string) string {
		t.Helper()
		data, errPayload := env.toolData(mcpToken, "requirement_create", map[string]any{
			"projectId": projectID, "title": title, "goal": "g", "acceptance": "a",
		})
		if errPayload != nil {
			t.Fatalf("requirement_create %q: %v", title, errPayload)
		}
		return data.(map[string]any)["id"].(string)
	}
	approvedReq := newReq("H4 HTTP 直接通过需求")
	accApprove, accApproveRoom := hubClosureSubmit(t, env, mcpToken, approvedReq, "完成直接通过", []string{"PR #40 https://github.com/jcc1997/agent-groups/pull/40"})
	approvePath := "/api/v1/acceptances/" + accApprove + "/approve"
	unreadCount := func(roomID string) int {
		t.Helper()
		_, roomBody := env.do(http.MethodGet, "/api/v1/rooms/"+roomID, env.boss, nil)
		raw, ok := roomBody["data"].(map[string]any)
		if !ok {
			t.Fatalf("room detail missing for %s: %v", roomID, roomBody)
		}
		n, _ := raw["unreadCount"].(float64)
		return int(n)
	}
	// The submitted card is unread before approval (it lights the Leader nav dot).
	if got := unreadCount(accApproveRoom); got == 0 {
		t.Fatalf("acceptance room unreadCount before approve = 0, want > 0")
	}

	// Boss-only: no token -> 401, agent token -> 403; unknown id -> 404.
	if status, _ := env.do(http.MethodPost, approvePath, "", map[string]any{}); status != http.StatusUnauthorized {
		t.Fatalf("approve no-token status = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodPost, approvePath, mcpToken, map[string]any{}); status != http.StatusForbidden {
		t.Fatalf("approve agent-token status = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/msg_missing/approve", env.boss, map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("approve unknown status = %d, want 404", status)
	}

	status, body := env.do(http.MethodPost, approvePath, env.boss, map[string]any{"note": "HTTP 直接通过"})
	if status != http.StatusOK {
		t.Fatalf("approve status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	if data["changed"] != true ||
		data["acceptance"].(map[string]any)["status"] != shared.AcceptanceAccepted ||
		data["acceptance"].(map[string]any)["resolvedAt"] == "" ||
		data["requirement"].(map[string]any)["status"] != shared.RequirementAccepted ||
		data["requirement"].(map[string]any)["closedAt"] == "" ||
		data["room"].(map[string]any)["status"] != shared.RoomOpen {
		t.Fatalf("approve result = %v", data)
	}
	if _, present := data["message"]; present {
		t.Fatalf("direct approve wrote a decision message: %v", data["message"])
	}
	req, found, err := env.store.GetRequirement(ctx, approvedReq)
	if err != nil || !found || req.Status != shared.RequirementAccepted || req.ClosedAt == "" {
		t.Fatalf("approved requirement = %+v found=%v err=%v", req, found, err)
	}
	room, found, err := env.store.GetRoom(ctx, accApproveRoom)
	if err != nil || !found || room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
		t.Fatalf("approved room = %+v found=%v err=%v, want the open leader room", room, found, err)
	}
	// The decision updates the card in place (no decision message), so the Boss
	// cursor is not advanced and the leader room stays unread until read.
	if got := unreadCount(accApproveRoom); got == 0 {
		t.Fatalf("leader room unreadCount after approve = %d, want > 0", got)
	}

	// Audit: action=decision, outcome=accepted, actor=boss, round/ids/reason.
	status, body = env.do(http.MethodGet, "/api/v1/acceptances/"+accApprove+"/audits", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("audits status = %d body=%v", status, body)
	}
	audits := body["data"].(map[string]any)["audits"].([]any)
	var decision map[string]any
	for _, raw := range audits {
		a := raw.(map[string]any)
		if a["action"] == "decision" {
			decision = a
		}
	}
	if decision == nil {
		t.Fatalf("approve decision audit missing: %v", audits)
	}
	detail, _ := decision["detail"].(map[string]any)
	if decision["actorId"] != shared.BossMemberID || detail["outcome"] != shared.AcceptanceAccepted ||
		detail["decision"] != shared.DecisionApproved || detail["reason"] != "HTTP 直接通过" ||
		detail["acceptanceId"] != accApprove || detail["requirementId"] != approvedReq ||
		detail["round"].(float64) != 1 {
		t.Fatalf("approve audit = actor %v detail %v", decision["actorId"], detail)
	}
	auditCount := len(audits)

	// Replay: 200 changed=false and exactly no extra audit rows.
	status, body = env.do(http.MethodPost, approvePath, env.boss, map[string]any{"note": "HTTP 直接通过"})
	if status != http.StatusOK || body["data"].(map[string]any)["changed"] != false {
		t.Fatalf("approve replay status=%d body=%v", status, body)
	}
	_, replayAudits := env.do(http.MethodGet, "/api/v1/acceptances/"+accApprove+"/audits", env.boss, nil)
	if got := len(replayAudits["data"].(map[string]any)["audits"].([]any)); got != auditCount {
		t.Fatalf("approve replay audit rows = %d, want %d", got, auditCount)
	}
	// Wrong state: other outcomes now conflict.
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/"+accApprove+"/reject", env.boss, map[string]any{"reason": "x"}); status != http.StatusConflict {
		t.Fatalf("reject-after-approve status = %d, want 409", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/"+accApprove+"/approve", env.boss, map[string]any{"note": "重复审批"}); status != http.StatusOK {
		t.Fatalf("approve replay with different note status = %d, want 200 idempotent", status)
	}

	// Rejected card: approve conflicts (409).
	rejectedReq := newReq("H4 HTTP 已打回需求")
	accRejected, accRejectedRoom := hubClosureSubmit(t, env, mcpToken, rejectedReq, "已打回", []string{"PR #41"})
	if status, body := env.do(http.MethodPost, "/api/v1/acceptances/"+accRejected+"/reject", env.boss, map[string]any{"reason": "返工"}); status != http.StatusOK {
		t.Fatalf("reject status = %d body=%v", status, body)
	}
	if got := unreadCount(accRejectedRoom); got == 0 {
		t.Fatalf("leader room unreadCount after reject = %d, want > 0", got)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/acceptances/"+accRejected+"/approve", env.boss, map[string]any{}); status != http.StatusConflict {
		t.Fatalf("approve rejected card status = %d, want 409", status)
	}

	// Orphan: missing leader row + missing room row (legacy records only).
	orphanReq := newReq("H4 HTTP 孤儿需求")
	accOrphan, _ := hubClosureSubmit(t, env, mcpToken, orphanReq, "孤儿提交", []string{"PR #42"})
	if _, err := env.db.Exec(`UPDATE acceptances SET leader_id = ?, room_id = ? WHERE id = ?`,
		"leader_missing_h4_http", "room_missing_h4_http", accOrphan); err != nil {
		t.Fatalf("orphan fixture: %v", err)
	}
	status, body = env.do(http.MethodPost, "/api/v1/acceptances/"+accOrphan+"/approve", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("orphan approve status = %d body=%v", status, body)
	}
	orphanData := body["data"].(map[string]any)
	if orphanData["changed"] != true ||
		orphanData["acceptance"].(map[string]any)["status"] != shared.AcceptanceAccepted ||
		orphanData["requirement"].(map[string]any)["status"] != shared.RequirementAccepted ||
		orphanData["requirement"].(map[string]any)["closedAt"] == "" {
		t.Fatalf("orphan approve result = %v", orphanData)
	}
	if roomVal, present := orphanData["room"]; present && roomVal != nil {
		t.Fatalf("orphan approve returned a room: %v", roomVal)
	}
	orphanReqState, found, err := env.store.GetRequirement(ctx, orphanReq)
	if err != nil || !found || orphanReqState.Status != shared.RequirementAccepted || orphanReqState.ClosedAt == "" {
		t.Fatalf("orphan requirement after approve = %+v found=%v err=%v", orphanReqState, found, err)
	}
	// Queue no longer exposes the orphan as submitted.
	_, listBody := env.do(http.MethodGet, "/api/v1/acceptances?status=submitted", env.boss, nil)
	for _, raw := range listBody["data"].(map[string]any)["acceptances"].([]any) {
		item := raw.(map[string]any)
		if item["id"] == accOrphan {
			t.Fatalf("approved orphan still in submitted queue: %v", item)
		}
	}
	// Orphan replay is idempotent too.
	status, body = env.do(http.MethodPost, "/api/v1/acceptances/"+accOrphan+"/approve", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["changed"] != false {
		t.Fatalf("orphan approve replay status=%d body=%v", status, body)
	}
	// No acceptance.resolved notice for the missing leader.
	var noticeCount int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM notices WHERE agent_id = ? AND kind = ?`, "leader_missing_h4_http", "acceptance.resolved").Scan(&noticeCount); err != nil {
		t.Fatalf("notice count: %v", err)
	}
	if noticeCount != 0 {
		t.Fatalf("missing leader got %d acceptance.resolved notices", noticeCount)
	}
	// Leader exists for the normal card: exactly one notice for this acceptance
	// was written (the separate reject above also notified the same leader).
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM notices WHERE agent_id = ? AND kind = ? AND payload LIKE ?`,
		leaderID, "acceptance.resolved", "%"+accApprove+"%").Scan(&noticeCount); err != nil {
		t.Fatalf("leader notice count: %v", err)
	}
	if noticeCount != 1 {
		t.Fatalf("leader acceptance.resolved notices = %d, want 1", noticeCount)
	}
}
