package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestBossProposalDecisionHTTPCreatesIssue proves the real proposal callback
// registered by app.New runs through the Boss HTTP decision path: approving
// creates a draft issue with its audit and stores the result on the request.
func TestBossProposalDecisionHTTPCreatesIssue(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, roomID := env.createLeader("Leader", "dsh", "")
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "dsh"})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
	}
	projData, errPayload := env.createProjectAsBoss(map[string]any{"name": "HTTP Work Decisions"})
	if errPayload != nil {
		t.Fatalf("create project: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)

	data, errPayload := env.toolData(leaderToken, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			map[string]any{
				"type": "request", "kind": shared.RequestKindProposal, "body": "proposal body",
				"projectId": projectID, "title": "HTTP proposal issue",
				"background": "HTTP background", "desiredResult": "HTTP desired result",
			},
		}}},
	})
	if errPayload != nil {
		t.Fatalf("leader room_say proposal: %v", errPayload)
	}
	reqID := data.(map[string]any)["messages"].([]any)[0].(map[string]any)["id"].(string)

	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"content": []any{
			map[string]any{"type": "decision", "request": reqID, "approve": true},
			"同意",
		},
	})
	if status != http.StatusOK {
		t.Fatalf("POST boss proposal decision = %d %v", status, body)
	}
	issues, err := env.store.ListIssues(context.Background(), projectID)
	if err != nil {
		t.Fatalf("list issues: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("proposal HTTP issues = %d, want 1: %+v", len(issues), issues)
	}
	issue := issues[0]
	if issue.Number != 1 || issue.Title != "HTTP proposal issue" || issue.Status != shared.IssueDraft ||
		issue.Priority != shared.IssuePriorityMedium || issue.OwnerAgentID != "" ||
		!strings.Contains(issue.Goal, "HTTP background") || !strings.Contains(issue.Goal, "HTTP desired result") {
		t.Fatalf("proposal HTTP issue = %+v", issue)
	}
	var actor, detail string
	if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'issue.create' AND target = ?`, issue.ID).Scan(&actor, &detail); err != nil {
		t.Fatalf("proposal HTTP audit: %v", err)
	}
	if actor != shared.BossMemberID || !strings.Contains(detail, `"source":"proposal"`) ||
		!strings.Contains(detail, reqID) || !strings.Contains(detail, projectID) {
		t.Fatalf("proposal HTTP audit actor=%q detail=%s", actor, detail)
	}

	status, list := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET messages = %d %v", status, list)
	}
	var view map[string]any
	for _, item := range list["data"].(map[string]any)["messages"].([]any) {
		m := item.(map[string]any)
		if m["id"] == reqID {
			view = m["requests"].([]any)[0].(map[string]any)
		}
	}
	result, _ := view["result"].(map[string]any)
	wantURL := "/projects/" + projectID + "/issues/" + issue.ID
	if view == nil || view["status"] != shared.RequestStatusApproved || result["label"] != "已新建 issue #1" ||
		result["refId"] != issue.ID || result["url"] != wantURL {
		t.Fatalf("proposal HTTP request projection = %v, want result %v", view, result)
	}
}
