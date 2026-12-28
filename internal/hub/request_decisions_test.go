package hub

import (
	"context"
	"net/http"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// TestBossRequestDecisionHTTPContract pins the T10 HTTP contract for Boss
// request decisions via POST /api/v1/rooms/{id}/messages using content
// decision parts: success stores a CoS-authored message with Boss decidedBy,
// rejection requires text (BAD_ARG), and a duplicate decision returns
// CONFLICT with error.details.actual.
func TestBossRequestDecisionHTTPContract(t *testing.T) {
	env := newTestEnv(t)
	// This contract test exercises the HTTP decision mechanism, not the
	// final_rollup work callback; register a no-op handler and give the
	// request a valid owned issue target so room_say accepts it.
	env.app.RegisterRequestDecisionHandler(shared.RequestKindFinalRollup, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
		return shared.RequestResult{}, nil
	})
	_, leaderToken, roomID := env.createLeader("Leader", "dsh", "")
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "dsh"})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
	}
	projData, errPayload := env.createProjectAsBoss(map[string]any{"name": "HTTP Request Decisions"})
	if errPayload != nil {
		t.Fatalf("create project: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	issueData, errPayload := env.issueCreateLegacy(leaderToken, map[string]any{
		"projectId": projectID, "title": "request decision issue",
	})
	if errPayload != nil {
		t.Fatalf("issue_create: %v", errPayload)
	}
	issueID := issueData.(map[string]any)["id"].(string)

	sendRequest := func(body string) string {
		t.Helper()
		data, errPayload := env.toolData(leaderToken, "room_say", map[string]any{
			"roomId": roomID,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				map[string]any{
					"type": "request", "kind": shared.RequestKindFinalRollup, "body": body,
					"url": "https://example.com/final", "issueIds": []string{issueID},
				},
			}}},
		})
		if errPayload != nil {
			t.Fatalf("leader room_say request: %v", errPayload)
		}
		msgs := data.(map[string]any)["messages"].([]any)
		return msgs[0].(map[string]any)["id"].(string)
	}

	reqID := sendRequest("final report")
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"content": []any{
			map[string]any{"type": "decision", "request": reqID, "approve": true},
			"同意",
		},
	})
	if status != http.StatusOK {
		t.Fatalf("POST boss decision = %d %v", status, body)
	}
	msg := dataOf(t, body)["message"].(map[string]any)
	if msg["authorId"] != "cos" || msg["authorKind"] != shared.AuthorCoS {
		t.Fatalf("boss decision message author = %v/%v, want cos", msg["authorId"], msg["authorKind"])
	}
	if msg["threadRootId"] != reqID {
		t.Fatalf("boss decision threadRootId = %v, want auto thread %s", msg["threadRootId"], reqID)
	}
	decisions := msg["decisions"].([]any)
	summary := decisions[0].(map[string]any)
	actor := summary["decidedBy"].(map[string]any)
	if summary["approve"] != true || summary["kind"] != shared.RequestKindFinalRollup || summary["title"] != "final report" ||
		summary["url"] != "https://example.com/final" || actor["id"] != shared.BossMemberID || actor["isBoss"] != true {
		t.Fatalf("boss decision summary = %v", summary)
	}
	decID := msg["id"].(string)

	// GET /messages returns the read-only request projection.
	status, list := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET messages = %d %v", status, list)
	}
	var reqView map[string]any
	for _, item := range list["data"].(map[string]any)["messages"].([]any) {
		m := item.(map[string]any)
		if m["id"] == reqID {
			reqView = m["requests"].([]any)[0].(map[string]any)
		}
	}
	if reqView == nil || reqView["status"] != shared.RequestStatusApproved || reqView["decisionMessageId"] != decID ||
		reqView["decidedBy"].(map[string]any)["isBoss"] != true || reqView["reason"] != "同意" {
		t.Fatalf("request projection = %v", reqView)
	}

	// Boss rejection without text is BAD_ARG and stores nothing.
	req2 := sendRequest("second report")
	status, errBody := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"content": []any{map[string]any{"type": "decision", "request": req2, "approve": false}},
	})
	if status != http.StatusBadRequest || errCodeOf(errBody) != shared.CodeBadArg {
		t.Fatalf("boss reject without text = %d %v, want 400 BAD_ARG", status, errBody)
	}
	// Boss rejection with text succeeds.
	status, okBody := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"content": []any{
			map[string]any{"type": "decision", "request": req2, "approve": false},
			"请补充",
		},
	})
	if status != http.StatusOK {
		t.Fatalf("boss reject with text = %d %v", status, okBody)
	}
	rejMsg := dataOf(t, okBody)["message"].(map[string]any)
	rejID := rejMsg["id"].(string)

	// Already-decided request: CONFLICT with actual result details.
	status, conflictBody := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"content": []any{
			map[string]any{"type": "decision", "request": req2, "approve": true},
			"改主意",
		},
	})
	if status != http.StatusConflict || errCodeOf(conflictBody) != shared.CodeConflict {
		t.Fatalf("duplicate boss decision = %d %v, want 409 CONFLICT", status, conflictBody)
	}
	errObj := conflictBody["error"].(map[string]any)
	details := errObj["details"].(map[string]any)
	actual := details["actual"].(map[string]any)
	if details["requestId"] != req2 || actual["status"] != shared.RequestStatusRejected ||
		actual["approve"] != false || actual["decisionMessageId"] != rejID ||
		actual["decidedBy"].(map[string]any)["isBoss"] != true || actual["reason"] != "请补充" {
		t.Fatalf("conflict details = %v", details)
	}
}
