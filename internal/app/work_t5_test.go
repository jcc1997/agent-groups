package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

func workT5FindIssue(t *testing.T, list []shared.Issue, id string) shared.Issue {
	t.Helper()
	for _, issue := range list {
		if issue.ID == id {
			return issue
		}
	}
	t.Fatalf("issue %s not found in %+v", id, list)
	return shared.Issue{}
}

func workT5NoticePayloads(t *testing.T, e *m7Env, agentID string) []map[string]any {
	t.Helper()
	notices, err := e.store.ListNotices(e.ctx, agentID, "", 500)
	if err != nil {
		t.Fatalf("list notices %s: %v", agentID, err)
	}
	out := make([]map[string]any, 0, len(notices))
	for _, n := range notices {
		if n.Kind != "work.changed" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(n.Payload, &payload); err != nil {
			t.Fatalf("decode notice payload: %v", err)
		}
		out = append(out, payload)
	}
	return out
}

func workT5FindNotice(payloads []map[string]any, needle string) map[string]any {
	for _, p := range payloads {
		if msg, _ := p["message"].(string); strings.Contains(msg, needle) {
			return p
		}
	}
	return nil
}

func workT5EventsSince(t *testing.T, e *m7Env, after int64, typ string) []map[string]any {
	t.Helper()
	out := make([]map[string]any, 0)
	for _, ev := range e.eventsSince(after) {
		if ev.Type != typ {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("decode %s event: %v", typ, err)
		}
		out = append(out, payload)
	}
	return out
}

func workT5CountEvents(events []map[string]any, issueID, action, taskID string) int {
	n := 0
	for _, ev := range events {
		if issueID != "" && ev["issueId"] != issueID {
			continue
		}
		if action != "" && ev["action"] != action {
			continue
		}
		if taskID != "" && ev["taskId"] != taskID {
			continue
		}
		n++
	}
	return n
}

func workT5AuditCount(t *testing.T, e *m7Env, target, action string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE target = ? AND action = ?`, target, action).Scan(&n); err != nil {
		t.Fatalf("count audit %s/%s: %v", target, action, err)
	}
	return n
}

func workT5CheckPending(t *testing.T, got *shared.IssuePendingRequest, wantID, wantRoom, wantAuthor, wantName, wantKind, wantBody, wantURL string) {
	t.Helper()
	if got == nil {
		t.Fatalf("pendingRequest = nil, want %s", wantID)
	}
	if got.MessageID != wantID || got.RoomID != wantRoom || got.AuthorID != wantAuthor ||
		got.AuthorName != wantName || got.Kind != wantKind || got.Body != wantBody ||
		got.URL != wantURL || got.CreatedAt == "" {
		t.Fatalf("pendingRequest = %+v, want id=%s room=%s author=%s/%s kind=%s body=%q url=%q createdAt nonempty",
			got, wantID, wantRoom, wantAuthor, wantName, wantKind, wantBody, wantURL)
	}
}

func TestWorkT5PendingRequestProjection(t *testing.T) {
	t.Run("read surfaces, multi-issue, project isolation, other kinds and lifecycle", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		p2 := f.seedProject("Project Two")
		issueA := f.seedIssue(f.p1, f.leader, "Issue A", nil)
		issueB := f.seedIssue(f.p1, f.leader, "Issue B", nil)
		issueD := f.seedIssue(p2.ID, f.leader, "Issue D", nil)
		taskA := f.seedTask(issueA.ID, f.niuma, "Task A", nil)

		reqMsg := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body":     "请批 A B",
			"issueIds": []string{issueA.ID, issueB.ID},
			"url":      "https://example.com/rollup",
		})
		reqID := messageID(t, reqMsg)

		readA, err := f.e.app.ReadIssue(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("ReadIssue A: %v", err)
		}
		workT5CheckPending(t, readA.Issue.PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")

		listP1, err := f.e.app.ListIssues(f.ctx, IssueListFilter{ProjectID: f.p1})
		if err != nil {
			t.Fatalf("ListIssues p1: %v", err)
		}
		workT5CheckPending(t, workT5FindIssue(t, listP1, issueA.ID).PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")
		workT5CheckPending(t, workT5FindIssue(t, listP1, issueB.ID).PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")

		bossIssues, err := f.e.app.BossIssues(f.ctx, f.p1)
		if err != nil {
			t.Fatalf("BossIssues: %v", err)
		}
		workT5CheckPending(t, workT5FindIssue(t, bossIssues, issueA.ID).PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")
		workT5CheckPending(t, workT5FindIssue(t, bossIssues, issueB.ID).PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")

		detailA, err := f.e.app.BossIssueDetail(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("BossIssueDetail: %v", err)
		}
		workT5CheckPending(t, detailA.Issue.PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")

		projectP1, err := f.e.app.BossProjectDetail(f.ctx, f.p1)
		if err != nil {
			t.Fatalf("BossProjectDetail p1: %v", err)
		}
		workT5CheckPending(t, workT5FindIssue(t, projectP1.Issues, issueA.ID).PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")
		workT5CheckPending(t, workT5FindIssue(t, projectP1.Issues, issueB.ID).PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")

		// Another project's issue is not affected, including its Boss surfaces.
		projectP2, err := f.e.app.BossProjectDetail(f.ctx, p2.ID)
		if err != nil {
			t.Fatalf("BossProjectDetail p2: %v", err)
		}
		if got := workT5FindIssue(t, projectP2.Issues, issueD.ID).PendingRequest; got != nil {
			t.Fatalf("issue D got another project's pendingRequest: %+v", got)
		}
		bossP2, err := f.e.app.BossIssues(f.ctx, p2.ID)
		if err != nil || workT5FindIssue(t, bossP2, issueD.ID).PendingRequest != nil {
			t.Fatalf("BossIssues p2 issue D pendingRequest = %+v err=%v", bossP2, err)
		}

		toolRead, terr := workCallToolFull(t, f.e, f.leader, "issue_read", map[string]any{"issueId": issueA.ID})
		if terr != nil {
			t.Fatalf("issue_read: %v", terr)
		}
		toolIssue := toolRead["issue"].(map[string]any)
		pendingMap, ok := toolIssue["pendingRequest"].(map[string]any)
		if !ok {
			t.Fatalf("issue_read pendingRequest = %#v", toolIssue["pendingRequest"])
		}
		if pendingMap["messageId"] != reqID || pendingMap["roomId"] != f.leaderRoom ||
			pendingMap["authorId"] != f.leader || pendingMap["authorName"] != "Leader" ||
			pendingMap["kind"] != shared.RequestKindFinalRollup || pendingMap["body"] != "请批 A B" ||
			pendingMap["url"] != "https://example.com/rollup" || pendingMap["createdAt"] == "" {
			t.Fatalf("issue_read pendingRequest = %v", pendingMap)
		}
		toolList, terr := workCallToolFull(t, f.e, f.niuma, "issue_list", map[string]any{"projectId": f.p1})
		if terr != nil {
			t.Fatalf("issue_list: %v", terr)
		}
		listItems := toolList["issues"].([]any)
		foundToolA := false
		for _, raw := range listItems {
			item := raw.(map[string]any)
			if item["id"] == issueA.ID {
				foundToolA = true
				pm, ok := item["pendingRequest"].(map[string]any)
				if !ok || pm["messageId"] != reqID || pm["kind"] != shared.RequestKindFinalRollup {
					t.Fatalf("issue_list pendingRequest = %#v", item["pendingRequest"])
				}
			}
		}
		if !foundToolA {
			t.Fatalf("issue_list missing issue A: %v", toolList)
		}

		// Other request kinds and a proposal do not create an issue pendingRequest.
		workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": taskA.ID})
		workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"title": "随手提案", "background": "背景", "desiredResult": "结果", "projectId": f.p1,
		})
		readA, err = f.e.app.ReadIssue(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("ReadIssue A after other kinds: %v", err)
		}
		workT5CheckPending(t, readA.Issue.PendingRequest, reqID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 A B", "https://example.com/rollup")

		// Approve: pendingRequest disappears from both issues.
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "t5-pending-approve"); terr != nil {
			t.Fatalf("approve final rollup: %v", terr)
		}
		for _, issueID := range []string{issueA.ID, issueB.ID} {
			read, rerr := f.e.app.ReadIssue(f.ctx, issueID)
			if rerr != nil {
				t.Fatalf("ReadIssue %s after approve: %v", issueID, rerr)
			}
			if read.Issue.PendingRequest != nil {
				t.Fatalf("issue %s pendingRequest after approve = %+v", issueID, read.Issue.PendingRequest)
			}
		}

		// Reject: pendingRequest disappears from the target issue.
		issueE := f.seedIssue(f.p1, f.leader, "Issue E", nil)
		reqE := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "请批 E", "issueIds": []string{issueE.ID},
		})
		reqEID := messageID(t, reqE)
		readE, _ := f.e.app.ReadIssue(f.ctx, issueE.ID)
		workT5CheckPending(t, readE.Issue.PendingRequest, reqEID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 E", "")
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqEID, false, "还差一项", "", "t5-pending-reject"); terr != nil {
			t.Fatalf("reject final rollup: %v", terr)
		}
		readE, _ = f.e.app.ReadIssue(f.ctx, issueE.ID)
		if readE.Issue.PendingRequest != nil {
			t.Fatalf("issue E pendingRequest after reject = %+v", readE.Issue.PendingRequest)
		}

		// Withdraw: pendingRequest disappears without a decision.
		issueF := f.seedIssue(f.p1, f.leader, "Issue F", nil)
		reqF := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "请批 F", "issueIds": []string{issueF.ID},
		})
		reqFID := messageID(t, reqF)
		readF, _ := f.e.app.ReadIssue(f.ctx, issueF.ID)
		workT5CheckPending(t, readF.Issue.PendingRequest, reqFID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 F", "")
		if err := f.e.app.WithdrawRequest(f.ctx, reqFID, ""); err != nil {
			t.Fatalf("withdraw request: %v", err)
		}
		readF, _ = f.e.app.ReadIssue(f.ctx, issueF.ID)
		if readF.Issue.PendingRequest != nil {
			t.Fatalf("issue F pendingRequest after withdraw = %+v", readF.Issue.PendingRequest)
		}

		// Cancelled and archived issues hide a pending request.
		issueG := f.seedIssue(f.p1, f.leader, "Issue G", nil)
		reqG := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "请批 G", "issueIds": []string{issueG.ID},
		})
		reqGID := messageID(t, reqG)
		readG, _ := f.e.app.ReadIssue(f.ctx, issueG.ID)
		workT5CheckPending(t, readG.Issue.PendingRequest, reqGID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 G", "")
		now := nowString()
		storedG := workStoredIssue(t, f.e, issueG.ID)
		storedG.Status = shared.IssueCancelled
		storedG.ClosedAt = now
		if err := f.e.store.UpdateIssue(f.ctx, storedG); err != nil {
			t.Fatalf("cancel issue G directly: %v", err)
		}
		readG, _ = f.e.app.ReadIssue(f.ctx, issueG.ID)
		if readG.Issue.PendingRequest != nil {
			t.Fatalf("cancelled issue G pendingRequest = %+v", readG.Issue.PendingRequest)
		}

		issueH := f.seedIssue(f.p1, f.leader, "Issue H", nil)
		reqH := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "请批 H", "issueIds": []string{issueH.ID},
		})
		reqHID := messageID(t, reqH)
		readH, _ := f.e.app.ReadIssue(f.ctx, issueH.ID)
		workT5CheckPending(t, readH.Issue.PendingRequest, reqHID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "请批 H", "")
		storedH := workStoredIssue(t, f.e, issueH.ID)
		storedH.ArchivedAt = now
		if err := f.e.store.UpdateIssue(f.ctx, storedH); err != nil {
			t.Fatalf("archive issue H directly: %v", err)
		}
		readH, _ = f.e.app.ReadIssue(f.ctx, issueH.ID)
		if readH.Issue.PendingRequest != nil {
			t.Fatalf("archived issue H pendingRequest = %+v", readH.Issue.PendingRequest)
		}
	})

	t.Run("multiple pending requests choose the newest and fall back after rejection", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "Issue multi", nil)
		oldReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "旧请求", "issueIds": []string{issue.ID},
		})
		oldID := messageID(t, oldReq)
		newReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "新请求", "issueIds": []string{issue.ID},
		})
		newID := messageID(t, newReq)
		read, err := f.e.app.ReadIssue(f.ctx, issue.ID)
		if err != nil {
			t.Fatalf("ReadIssue: %v", err)
		}
		workT5CheckPending(t, read.Issue.PendingRequest, newID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "新请求", "")
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, newID, false, "先驳回新请求", "", "t5-pending-newest-reject"); terr != nil {
			t.Fatalf("reject newest request: %v", terr)
		}
		read, err = f.e.app.ReadIssue(f.ctx, issue.ID)
		if err != nil {
			t.Fatalf("ReadIssue after rejecting newest: %v", err)
		}
		workT5CheckPending(t, read.Issue.PendingRequest, oldID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "旧请求", "")
		if err := f.e.app.WithdrawRequest(f.ctx, oldID, ""); err != nil {
			t.Fatalf("withdraw older request: %v", err)
		}
		read, _ = f.e.app.ReadIssue(f.ctx, issue.ID)
		if read.Issue.PendingRequest != nil {
			t.Fatalf("pendingRequest after approving/withdrawing both = %+v", read.Issue.PendingRequest)
		}
	})
}

func workT5CreateProject(t *testing.T, e *m7Env, name, status, createdAt string) shared.Project {
	t.Helper()
	p := shared.Project{
		ID: id.New("prj"), Name: name, Status: status, Playbook: work.StarterPlaybook(),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if err := e.store.CreateProject(e.ctx, p); err != nil {
		t.Fatalf("create project %s: %v", name, err)
	}
	return p
}

func TestWorkT5WorkOverview(t *testing.T) {
	f := newWorkDecisionEnv(t)
	// newWorkDecisionEnv seeds p1 with the same fixed timestamp; give the
	// active projects distinct creation order and put an archived project last.
	if _, err := f.e.db.Exec(`UPDATE projects SET created_at = ? WHERE id = ?`, "2026-01-01T00:00:00Z", f.p1); err != nil {
		t.Fatalf("set p1 created_at: %v", err)
	}
	p2 := workT5CreateProject(t, f.e, "Project Two", shared.ProjectActive, "2026-01-02T00:00:00Z")
	pArchived := workT5CreateProject(t, f.e, "Archived Project", shared.ProjectArchived, "2026-01-03T00:00:00Z")
	_ = pArchived

	issue1 := f.seedIssue(f.p1, "", "issue one", func(i *shared.Issue) {
		i.Status = shared.IssueDraft
		i.Priority = shared.IssuePriorityHigh
	})
	issue2 := f.seedIssue(f.p1, f.leader, "issue two", func(i *shared.Issue) {
		i.Status = shared.IssueInProgress
		i.WaitingOnIssueID = issue1.ID
	})
	taskDone := f.seedTask(issue2.ID, f.niuma, "done task", func(task *shared.Task) { task.Status = shared.TaskDone })
	_ = taskDone
	taskWorking := f.seedTask(issue2.ID, f.niuma, "working task", nil)
	issue3 := f.seedIssue(f.p1, f.leader, "issue three", func(i *shared.Issue) { i.Status = shared.IssueInProgress })
	issue4 := f.seedIssue(f.p1, f.leader, "issue four", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = "2026-01-04T00:00:00Z"
	})
	issue5 := f.seedIssue(f.p1, f.leader, "issue five", func(i *shared.Issue) {
		i.Status = shared.IssueCancelled
		i.ClosedAt = "2026-01-05T00:00:00Z"
	})
	issue6 := f.seedIssue(f.p1, f.leader, "issue six archived", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = "2026-01-06T00:00:00Z"
		i.ArchivedAt = "2026-01-06T00:00:00Z"
	})
	issue7 := f.seedIssue(f.p1, f.leader, "issue seven draft assigned", func(i *shared.Issue) {
		i.Status = shared.IssueDraft
	})
	_ = issue4
	_ = issue5
	_ = issue6

	reqFR1 := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "pending rollup", "issueIds": []string{issue2.ID, issue3.ID},
	})
	reqFR1ID := messageID(t, reqFR1)

	reqWithdrawn := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "withdrawn rollup", "issueIds": []string{issue2.ID},
	})
	reqWithdrawnID := messageID(t, reqWithdrawn)
	if err := f.e.app.WithdrawRequest(f.ctx, reqWithdrawnID, ""); err != nil {
		t.Fatalf("withdraw overview request: %v", err)
	}

	reqFR2 := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "rejected rollup", "issueIds": []string{issue3.ID},
	})
	reqFR2ID := messageID(t, reqFR2)
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqFR2ID, false, "先拒绝", "", "t5-overview-reject"); terr != nil {
		t.Fatalf("reject overview request: %v", terr)
	}

	reqProposal := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"body": "pending proposal", "title": "提案一", "background": "背景", "desiredResult": "结果", "projectId": f.p1,
	})
	reqProposalID := messageID(t, reqProposal)

	// A handback request in the Niuma office is not waiting on the CoS.
	workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": taskWorking.ID})

	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	if ov.Projects == nil || ov.AwaitingCoS == nil {
		t.Fatalf("WorkOverview arrays must be non-nil: projects=%v awaiting=%v", ov.Projects, ov.AwaitingCoS)
	}
	if len(ov.Projects) != 2 {
		t.Fatalf("projects = %+v, want 2 active projects (archived excluded)", ov.Projects)
	}
	if ov.Projects[0].ProjectID != f.p1 || ov.Projects[1].ProjectID != p2.ID {
		t.Fatalf("project order = %s,%s, want %s,%s", ov.Projects[0].ProjectID, ov.Projects[1].ProjectID, f.p1, p2.ID)
	}
	p1Out := ov.Projects[0]
	if p1Out.Name != "Project One" || p1Out.Status != shared.ProjectActive {
		t.Fatalf("p1 metadata = %+v", p1Out)
	}
	if p1Out.Todo != 2 || p1Out.InProgress != 2 || p1Out.Done != 1 || p1Out.Cancelled != 1 || p1Out.ArchivedIssues != 1 {
		t.Fatalf("p1 counts = %+v, want todo=2 inProgress=2 done=1 cancelled=1 archived=1", p1Out)
	}
	if p1Out.Issues == nil || len(p1Out.Issues) != 4 {
		t.Fatalf("p1 issue summaries = %+v, want 4 non-nil", p1Out.Issues)
	}
	wantNumbers := []int{1, 2, 3, 7}
	for i, summary := range p1Out.Issues {
		if summary.Number != wantNumbers[i] {
			t.Fatalf("summary[%d].number = %d, want %d (all=%+v)", i, summary.Number, wantNumbers[i], p1Out.Issues)
		}
	}
	if p1Out.Issues[0].ID != issue1.ID || p1Out.Issues[0].Status != shared.IssueDraft ||
		p1Out.Issues[0].Title != "issue one" || p1Out.Issues[0].Priority != shared.IssuePriorityHigh ||
		p1Out.Issues[0].OwnerAgentID != "" || p1Out.Issues[0].PendingRequest != nil {
		t.Fatalf("issue1 summary = %+v", p1Out.Issues[0])
	}
	summary2 := p1Out.Issues[1]
	if summary2.ID != issue2.ID || summary2.Status != shared.IssueInProgress || summary2.OwnerAgentID != f.leader ||
		summary2.OwnerName != "Leader" || summary2.WaitingOnIssueID != issue1.ID ||
		summary2.TaskDone != 1 || summary2.TaskTotal != 2 {
		t.Fatalf("issue2 summary = %+v", summary2)
	}
	workT5CheckPending(t, summary2.PendingRequest, reqFR1ID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "pending rollup", "")
	summary3 := p1Out.Issues[2]
	if summary3.ID != issue3.ID || summary3.Status != shared.IssueInProgress {
		t.Fatalf("issue3 summary = %+v", summary3)
	}
	workT5CheckPending(t, summary3.PendingRequest, reqFR1ID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "pending rollup", "")
	if p1Out.Issues[3].ID != issue7.ID || p1Out.Issues[3].Status != shared.IssueDraft || p1Out.Issues[3].PendingRequest != nil {
		t.Fatalf("issue7 summary = %+v", p1Out.Issues[3])
	}

	p2Out := ov.Projects[1]
	if p2Out.Name != "Project Two" || p2Out.Todo != 0 || p2Out.InProgress != 0 || p2Out.Done != 0 ||
		p2Out.Cancelled != 0 || p2Out.ArchivedIssues != 0 || p2Out.Issues == nil || len(p2Out.Issues) != 0 {
		t.Fatalf("empty project summary = %+v", p2Out)
	}

	if len(ov.AwaitingCoS) != 3 {
		t.Fatalf("awaitingCoS = %+v, want unassigned issue + final_rollup + proposal", ov.AwaitingCoS)
	}
	if ov.AwaitingCoS[0].Kind != "issue_unassigned" || ov.AwaitingCoS[0].ProjectID != f.p1 ||
		ov.AwaitingCoS[0].IssueID != issue1.ID || ov.AwaitingCoS[0].Number != 1 ||
		ov.AwaitingCoS[0].Title != "issue one" || ov.AwaitingCoS[0].Status != shared.IssueDraft ||
		ov.AwaitingCoS[0].CreatedAt == "" {
		t.Fatalf("unassigned awaiting item = %+v", ov.AwaitingCoS[0])
	}
	if ov.AwaitingCoS[1].Kind != shared.RequestKindFinalRollup || ov.AwaitingCoS[1].RequestMessageID != reqFR1ID ||
		ov.AwaitingCoS[1].RoomID != f.leaderRoom || ov.AwaitingCoS[1].AuthorID != f.leader ||
		ov.AwaitingCoS[1].AuthorName != "Leader" || ov.AwaitingCoS[1].Body != "pending rollup" ||
		!reflect.DeepEqual(ov.AwaitingCoS[1].IssueIDs, []string{issue2.ID, issue3.ID}) ||
		ov.AwaitingCoS[1].CreatedAt == "" {
		t.Fatalf("final_rollup awaiting item = %+v", ov.AwaitingCoS[1])
	}
	if ov.AwaitingCoS[2].Kind != shared.RequestKindProposal || ov.AwaitingCoS[2].RequestMessageID != reqProposalID ||
		ov.AwaitingCoS[2].RoomID != f.leaderRoom || ov.AwaitingCoS[2].AuthorID != f.leader ||
		ov.AwaitingCoS[2].AuthorName != "Leader" || ov.AwaitingCoS[2].Body != "pending proposal" ||
		ov.AwaitingCoS[2].Title != "提案一" || len(ov.AwaitingCoS[2].IssueIDs) != 0 ||
		ov.AwaitingCoS[2].CreatedAt == "" {
		t.Fatalf("proposal awaiting item = %+v", ov.AwaitingCoS[2])
	}
	for _, item := range ov.AwaitingCoS {
		if item.RequestMessageID == reqWithdrawnID || item.RequestMessageID == reqFR2ID || item.Kind == shared.RequestKindHandback {
			t.Fatalf("decided/withdrawn/other request leaked into awaitingCoS: %+v", item)
		}
	}
	for i := 1; i < len(ov.AwaitingCoS); i++ {
		if ov.AwaitingCoS[i].CreatedAt < ov.AwaitingCoS[i-1].CreatedAt {
			t.Fatalf("awaitingCoS not sorted by createdAt: %+v", ov.AwaitingCoS)
		}
	}
	ovAgain, err := f.e.app.WorkOverview(f.ctx)
	// PendingHandbacks carry clock-relative Age/AgeSeconds (computed at read
	// time); the two calls can straddle a second boundary under -race load, so
	// compare with those two derived fields normalized away.
	normalizeOverviewAge := func(o shared.WorkOverview) shared.WorkOverview {
		for i := range o.PendingHandbacks {
			o.PendingHandbacks[i].AgeSeconds = 0
			o.PendingHandbacks[i].Age = ""
		}
		return o
	}
	if err != nil || !reflect.DeepEqual(normalizeOverviewAge(ov), normalizeOverviewAge(ovAgain)) {
		t.Fatalf("WorkOverview not stable:\nfirst=%+v\nsecond=%+v\nerr=%v", ov, ovAgain, err)
	}

	// Tool output is the compact JSON shape, with [] for empty arrays.
	toolOut, terr := workCallToolFull(t, f.e, f.cosID, "work_overview", map[string]any{})
	if terr != nil {
		t.Fatalf("work_overview tool: %v", terr)
	}
	projectsAny, ok := toolOut["projects"].([]any)
	if !ok || len(projectsAny) != 2 {
		t.Fatalf("work_overview.projects = %#v", toolOut["projects"])
	}
	p1Map := projectsAny[0].(map[string]any)
	if p1Map["projectId"] != f.p1 || p1Map["todo"].(float64) != 2 || p1Map["inProgress"].(float64) != 2 ||
		p1Map["done"].(float64) != 1 || p1Map["cancelled"].(float64) != 1 || p1Map["archivedIssues"].(float64) != 1 {
		t.Fatalf("work_overview p1 = %v", p1Map)
	}
	issuesAny, ok := p1Map["issues"].([]any)
	if !ok || len(issuesAny) != 4 {
		t.Fatalf("work_overview p1 issues = %#v", p1Map["issues"])
	}
	p2Map := projectsAny[1].(map[string]any)
	emptyIssues, ok := p2Map["issues"].([]any)
	if !ok || len(emptyIssues) != 0 {
		t.Fatalf("work_overview empty project issues = %#v, want []", p2Map["issues"])
	}
	awaitingAny, ok := toolOut["awaitingCoS"].([]any)
	if !ok || len(awaitingAny) != 3 {
		t.Fatalf("work_overview awaitingCoS = %#v", toolOut["awaitingCoS"])
	}
	awaitMap := awaitingAny[1].(map[string]any)
	if awaitMap["kind"] != shared.RequestKindFinalRollup || awaitMap["requestMessageId"] != reqFR1ID ||
		awaitMap["roomId"] != f.leaderRoom || awaitMap["authorId"] != f.leader || awaitMap["authorName"] != "Leader" {
		t.Fatalf("work_overview awaiting entry = %v", awaitMap)
	}

	// Non-CoS is rejected and read-only calls leave data/events untouched.
	var messagesBefore, auditsBefore int
	if err := f.e.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messagesBefore); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if err := f.e.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditsBefore); err != nil {
		t.Fatalf("count audits: %v", err)
	}
	for _, actor := range []string{f.leader, f.niuma} {
		_, terr := workCallToolFull(t, f.e, actor, "work_overview", map[string]any{})
		if terr == nil || terr.Code != shared.CodeToolForbidden {
			t.Fatalf("work_overview as %s error = %v, want TOOL_FORBIDDEN", actor, terr)
		}
	}
	_, terr = workCallToolFull(t, f.e, f.cosID, "work_overview", map[string]any{"unexpected": true})
	if terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("work_overview with arg error = %v, want BAD_ARG", terr)
	}
	var messagesAfter, auditsAfter int
	if err := f.e.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messagesAfter); err != nil {
		t.Fatalf("count messages after: %v", err)
	}
	if err := f.e.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditsAfter); err != nil {
		t.Fatalf("count audits after: %v", err)
	}
	if messagesAfter != messagesBefore || auditsAfter != auditsBefore {
		t.Fatalf("work_overview mutation: messages %d->%d audits %d->%d", messagesBefore, messagesAfter, auditsBefore, auditsAfter)
	}

	// No projects at all still returns non-nil empty arrays.
	emptyEnv := newM7Env(t)
	emptyOv, err := emptyEnv.app.WorkOverview(emptyEnv.ctx)
	if err != nil {
		t.Fatalf("empty WorkOverview: %v", err)
	}
	if emptyOv.Projects == nil || len(emptyOv.Projects) != 0 || emptyOv.AwaitingCoS == nil || len(emptyOv.AwaitingCoS) != 0 {
		t.Fatalf("empty WorkOverview = %+v, want empty non-nil arrays", emptyOv)
	}
}

func TestWorkT5BossWritesAndNotifications(t *testing.T) {
	f := newWorkDecisionEnv(t)
	leaderB, _ := f.e.createLeader("Leader B")
	issue := f.seedIssue(f.p1, f.leader, "Boss 通知", nil)
	_ = leaderB

	// Cancel: Boss audit, CoS + responsible leader notices, issue.updated SSE.
	eventBefore := f.e.app.Bus().LastID()
	cancelled, err := f.e.app.BossCancelIssue(f.ctx, issue.ID, "不需要了")
	if err != nil {
		t.Fatalf("BossCancelIssue: %v", err)
	}
	if cancelled.Status != shared.IssueCancelled {
		t.Fatalf("cancelled status = %s", cancelled.Status)
	}
	cancelAudits := workDecisionAudits(t, f.e, "issue.cancel", issue.ID)
	if len(cancelAudits) != 1 || cancelAudits[0].actorID != shared.BossMemberID {
		t.Fatalf("issue.cancel audits = %+v, want actor Boss", cancelAudits)
	}
	cosNotices := workT5NoticePayloads(t, f.e, f.cosID)
	cancelNotice := workT5FindNotice(cosNotices, fmt.Sprintf("Boss 取消了 issue #%d『%s』", issue.Number, issue.Title))
	if cancelNotice == nil || cancelNotice["issueId"] != issue.ID || cancelNotice["projectId"] != f.p1 {
		t.Fatalf("CoS cancel notice = %v (all=%v)", cancelNotice, cosNotices)
	}
	leaderNotices := workT5NoticePayloads(t, f.e, f.leader)
	leaderCancel := workT5FindNotice(leaderNotices, fmt.Sprintf("你手上的 issue #%d『%s』改了", issue.Number, issue.Title))
	if leaderCancel == nil || leaderCancel["issueId"] != issue.ID {
		t.Fatalf("leader cancel notice = %v (all=%v)", leaderCancel, leaderNotices)
	}
	cancelEvents := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
	if workT5CountEvents(cancelEvents, issue.ID, "cancel", "") != 1 {
		t.Fatalf("cancel issue.updated events = %+v", cancelEvents)
	}
	for _, ev := range cancelEvents {
		if ev["issueId"] == issue.ID && (ev["projectId"] != f.p1 || ev["action"] != "cancel") {
			t.Fatalf("cancel event payload = %+v", ev)
		}
	}

	// Reopen: Boss audit, CoS + leader notices, issue.updated SSE.
	eventBefore = f.e.app.Bus().LastID()
	reopened, err := f.e.app.BossReopenIssue(f.ctx, issue.ID)
	if err != nil {
		t.Fatalf("BossReopenIssue: %v", err)
	}
	if reopened.Status != shared.IssueReady {
		t.Fatalf("reopened status = %s", reopened.Status)
	}
	reopenAudits := workDecisionAudits(t, f.e, "issue.reopen", issue.ID)
	if len(reopenAudits) != 1 || reopenAudits[0].actorID != shared.BossMemberID {
		t.Fatalf("issue.reopen audits = %+v, want actor Boss", reopenAudits)
	}
	cosNotices = workT5NoticePayloads(t, f.e, f.cosID)
	if workT5FindNotice(cosNotices, fmt.Sprintf("Boss 重新打开了 issue #%d", issue.Number)) == nil {
		t.Fatalf("CoS reopen notice missing: %v", cosNotices)
	}
	leaderNotices = workT5NoticePayloads(t, f.e, f.leader)
	if workT5FindNotice(leaderNotices, fmt.Sprintf("你手上的 issue #%d『%s』改了", issue.Number, issue.Title)) == nil {
		t.Fatalf("leader reopen notice missing: %v", leaderNotices)
	}
	reopenEvents := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
	if workT5CountEvents(reopenEvents, issue.ID, "reopen", "") != 1 {
		t.Fatalf("reopen issue.updated events = %+v", reopenEvents)
	}

	// Failed writes do not change state, audit, notices, or SSE.
	stored := workStoredIssue(t, f.e, issue.ID)
	cosBefore := len(workT5NoticePayloads(t, f.e, f.cosID))
	leaderBefore := len(workT5NoticePayloads(t, f.e, f.leader))
	leaderBBefore := len(workT5NoticePayloads(t, f.e, leaderB))
	auditBefore := workT5AuditCount(t, f.e, issue.ID, "issue.owner.override") + workT5AuditCount(t, f.e, issue.ID, "issue.reopen")
	eventBefore = f.e.app.Bus().LastID()
	if _, err := f.e.app.BossReopenIssue(f.ctx, issue.ID); err == nil {
		t.Fatalf("reopen open issue succeeded")
	}
	if _, err := f.e.app.BossOverrideIssueOwner(f.ctx, issue.ID, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr("ghost-leader"), Reason: "bad target", Scope: "owner",
	}); err == nil {
		t.Fatalf("override to ghost leader succeeded")
	}
	if _, err := f.e.app.BossOverrideIssueOwner(f.ctx, issue.ID, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(leaderB), Reason: "  ", Scope: "owner",
	}); err == nil {
		t.Fatalf("override without reason succeeded")
	}
	if _, err := f.e.app.BossCancelIssue(f.ctx, "iss_missing", ""); err == nil {
		t.Fatalf("cancel missing issue succeeded")
	}
	if got := workStoredIssue(t, f.e, issue.ID); !reflect.DeepEqual(got, stored) {
		t.Fatalf("failed Boss writes changed issue:\n got=%+v\nwant=%+v", got, stored)
	}
	if len(workT5NoticePayloads(t, f.e, f.cosID)) != cosBefore || len(workT5NoticePayloads(t, f.e, f.leader)) != leaderBefore || len(workT5NoticePayloads(t, f.e, leaderB)) != leaderBBefore {
		t.Fatalf("failed Boss writes sent notices")
	}
	auditAfter := workT5AuditCount(t, f.e, issue.ID, "issue.owner.override") + workT5AuditCount(t, f.e, issue.ID, "issue.reopen")
	if auditAfter != auditBefore {
		t.Fatalf("failed Boss writes wrote audits: %d -> %d", auditBefore, auditAfter)
	}
	if evs := append(workT5EventsSince(t, f.e, eventBefore, "issue.updated"), workT5EventsSince(t, f.e, eventBefore, "task.updated")...); len(evs) != 0 {
		t.Fatalf("failed Boss writes emitted events: %+v", evs)
	}

	// Boss owner override: Boss audit, CoS reassign notice, new leader notice, SSE.
	eventBefore = f.e.app.Bus().LastID()
	cosBefore = len(workT5NoticePayloads(t, f.e, f.cosID))
	leaderBefore = len(workT5NoticePayloads(t, f.e, f.leader))
	overrideAuditBefore := workT5AuditCount(t, f.e, issue.ID, "issue.owner.override")
	res, err := f.e.app.BossOverrideIssueOwner(f.ctx, issue.ID, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(leaderB), Reason: "Boss 改派给 Leader B", Scope: "owner",
	})
	if err != nil {
		t.Fatalf("BossOverrideIssueOwner: %v", err)
	}
	if !res.Changed || res.Issue.OwnerAgentID != leaderB {
		t.Fatalf("override result = %+v", res)
	}
	overrideAudits := workDecisionAudits(t, f.e, "issue.owner.override", issue.ID)
	if len(overrideAudits) != overrideAuditBefore+1 || overrideAudits[len(overrideAudits)-1].actorID != shared.BossMemberID {
		t.Fatalf("issue.owner.override audits = %+v", overrideAudits)
	}
	cosNotices = workT5NoticePayloads(t, f.e, f.cosID)
	if len(cosNotices) != cosBefore+1 {
		t.Fatalf("CoS notices after override = %d, want %d", len(cosNotices), cosBefore+1)
	}
	reassignNotice := workT5FindNotice(cosNotices, fmt.Sprintf("Boss 把 issue #%d 改派给Leader B", issue.Number))
	if reassignNotice == nil || reassignNotice["issueId"] != issue.ID || reassignNotice["projectId"] != f.p1 {
		t.Fatalf("CoS reassign notice = %v (all=%v)", reassignNotice, cosNotices)
	}
	leaderBNotices := workT5NoticePayloads(t, f.e, leaderB)
	if workT5FindNotice(leaderBNotices, fmt.Sprintf("你手上的 issue #%d『%s』改了", issue.Number, issue.Title)) == nil {
		t.Fatalf("new owner leader notice missing: %v", leaderBNotices)
	}
	if got := len(workT5NoticePayloads(t, f.e, f.leader)); got != leaderBefore {
		t.Fatalf("old owner got notice on reassignment: %d -> %d", leaderBefore, got)
	}
	ownerEvents := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
	if workT5CountEvents(ownerEvents, issue.ID, "owner", "") != 1 {
		t.Fatalf("owner issue.updated events = %+v", ownerEvents)
	}

	// Release override clears the owner and only notifies CoS.
	eventBefore = f.e.app.Bus().LastID()
	leaderBBefore = len(workT5NoticePayloads(t, f.e, leaderB))
	res, err = f.e.app.BossOverrideIssueOwner(f.ctx, issue.ID, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(""), Reason: "Boss 释放", Scope: "owner",
	})
	if err != nil || !res.Changed || res.Issue.OwnerAgentID != "" {
		t.Fatalf("release override result = %+v err=%v", res, err)
	}
	cosNotices = workT5NoticePayloads(t, f.e, f.cosID)
	if workT5FindNotice(cosNotices, fmt.Sprintf("Boss 把 issue #%d 的负责人置空", issue.Number)) == nil {
		t.Fatalf("CoS release notice missing: %v", cosNotices)
	}
	if len(workT5NoticePayloads(t, f.e, leaderB)) != leaderBBefore {
		t.Fatalf("released leader got notice")
	}
	if evs := workT5EventsSince(t, f.e, eventBefore, "issue.updated"); workT5CountEvents(evs, issue.ID, "owner", "") != 1 {
		t.Fatalf("release owner events = %+v", evs)
	}

	// CoS tool ownership write does not send Boss work.changed notices.
	cosBefore = len(workT5NoticePayloads(t, f.e, f.cosID))
	leaderBefore = len(workT5NoticePayloads(t, f.e, f.leader))
	leaderBBefore = len(workT5NoticePayloads(t, f.e, leaderB))
	if _, terr := workCallToolFull(t, f.e, f.cosID, "issue_owner", map[string]any{
		"issueId": issue.ID, "action": "claim", "ownerAgentId": f.leader, "reason": "cos claims back",
	}); terr != nil {
		t.Fatalf("cos issue_owner claim: %v", terr)
	}
	cosAfter := len(workT5NoticePayloads(t, f.e, f.cosID))
	leaderAfter := len(workT5NoticePayloads(t, f.e, f.leader))
	leaderBAfter := len(workT5NoticePayloads(t, f.e, leaderB))
	if cosAfter != cosBefore || leaderAfter != leaderBefore || leaderBAfter != leaderBBefore {
		t.Fatalf("CoS tool issue_owner sent notices: cos %d->%d leader %d->%d leaderB %d->%d", cosBefore, cosAfter, leaderBefore, leaderAfter, leaderBBefore, leaderBAfter)
	}
}

func TestWorkT5IssueChangesAnchorsAndT4Entries(t *testing.T) {
	f := newWorkDecisionEnv(t)

	issueA := f.seedIssue(f.p1, f.leader, "Issue A changes", nil)
	taskA := f.seedTask(issueA.ID, f.niuma, "Task A changes", nil)
	reqHB := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": taskA.ID})
	reqHBID := messageID(t, reqHB)
	t5CatchUp(t, f.e, f.leader, f.office)
	decHB, terr := t5SayDecision(t, f.e, f.leader, f.office, reqHBID, true, "", "", "t5-changes-hb")
	if terr != nil {
		t.Fatalf("approve handback: %v", terr)
	}
	decHBID := messageID(t, decHB)

	issueB := f.seedIssue(f.p1, f.leader, "Issue B changes", nil)
	reqFR := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "rollup B", "issueIds": []string{issueB.ID},
	})
	reqFRID := messageID(t, reqFR)
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	decFR, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqFRID, true, "", "", "t5-changes-fr")
	if terr != nil {
		t.Fatalf("approve final rollup: %v", terr)
	}
	decFRID := messageID(t, decFR)

	beforeIssues, err := f.e.store.ListIssues(f.ctx, f.p1)
	if err != nil {
		t.Fatalf("list issues before proposal: %v", err)
	}
	reqProp := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"body": "proposal body", "title": "提案新建 issue", "background": "背景", "desiredResult": "结果", "projectId": f.p1,
	})
	reqPropID := messageID(t, reqProp)
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	decProp, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqPropID, true, "", "", "t5-changes-prop")
	if terr != nil {
		t.Fatalf("approve proposal: %v", terr)
	}
	decPropID := messageID(t, decProp)
	afterIssues, err := f.e.store.ListIssues(f.ctx, f.p1)
	if err != nil {
		t.Fatalf("list issues after proposal: %v", err)
	}
	if len(afterIssues) != len(beforeIssues)+1 {
		t.Fatalf("proposal issue count = %d, want %d", len(afterIssues), len(beforeIssues)+1)
	}
	newIssue := afterIssues[len(afterIssues)-1]
	for _, existing := range beforeIssues {
		if existing.ID == newIssue.ID {
			t.Fatalf("new issue id coincided with existing %s", newIssue.ID)
		}
	}
	if newIssue.Title != "提案新建 issue" {
		t.Fatalf("new proposal issue = %+v", newIssue)
	}

	changesA, err := f.e.app.BossIssueChanges(f.ctx, issueA.ID, 0)
	if err != nil {
		t.Fatalf("BossIssueChanges A: %v", err)
	}
	findAction := func(changes []shared.IssueChange, action string) *shared.IssueChange {
		for i := range changes {
			if changes[i].Action == action {
				return &changes[i]
			}
		}
		return nil
	}
	taskComplete := findAction(changesA, "task.complete")
	if taskComplete == nil {
		t.Fatalf("changes A missing task.complete: %+v", changesA)
	}
	if taskComplete.ActorID != f.leader || taskComplete.ActorName != "Leader" ||
		!strings.Contains(taskComplete.Summary, "完成了") || !strings.Contains(taskComplete.Summary, "Task A changes") ||
		taskComplete.RoomID != f.office || taskComplete.MessageID != decHBID || taskComplete.CreatedAt == "" {
		t.Fatalf("task.complete change = %+v", *taskComplete)
	}
	if findAction(changesA, "issue.complete") != nil || findAction(changesA, "issue.create") != nil {
		t.Fatalf("changes A contains another issue's entries: %+v", changesA)
	}

	changesB, err := f.e.app.BossIssueChanges(f.ctx, issueB.ID, 0)
	if err != nil {
		t.Fatalf("BossIssueChanges B: %v", err)
	}
	issueComplete := findAction(changesB, "issue.complete")
	if issueComplete == nil {
		t.Fatalf("changes B missing issue.complete: %+v", changesB)
	}
	if issueComplete.ActorID != f.cosID || issueComplete.ActorRole != shared.RoleCoS || issueComplete.ActorName == "" ||
		!strings.Contains(issueComplete.Summary, "完成了") || !strings.Contains(issueComplete.Summary, "Issue B changes") ||
		issueComplete.RoomID != f.leaderRoom || issueComplete.MessageID != decFRID {
		t.Fatalf("issue.complete change = %+v", *issueComplete)
	}
	if findAction(changesB, "task.complete") != nil || findAction(changesB, "issue.create") != nil {
		t.Fatalf("changes B carries cross-issue entries: %+v", changesB)
	}

	changesNew, err := f.e.app.BossIssueChanges(f.ctx, newIssue.ID, 0)
	if err != nil {
		t.Fatalf("BossIssueChanges new issue: %v", err)
	}
	createChange := findAction(changesNew, "issue.create")
	if createChange == nil {
		t.Fatalf("changes new issue missing issue.create: %+v", changesNew)
	}
	if createChange.ActorID != f.cosID || createChange.ActorRole != shared.RoleCoS || createChange.ActorName == "" ||
		!strings.Contains(createChange.Summary, "创建了") || !strings.Contains(createChange.Summary, "提案新建 issue") ||
		createChange.RoomID != f.leaderRoom || createChange.MessageID != decPropID {
		t.Fatalf("issue.create change = %+v", *createChange)
	}
	var createDetail map[string]any
	if err := json.Unmarshal(createChange.Detail, &createDetail); err != nil || createDetail["source"] != "proposal" {
		t.Fatalf("issue.create detail = %s err=%v", createChange.Detail, err)
	}

	// Limit is honored and keeps newest-first order.
	low := shared.IssuePriorityLow
	if _, err := f.e.app.BossUpdateIssue(f.ctx, issueA.ID, IssuePatchInput{Priority: &low}); err != nil {
		t.Fatalf("BossUpdateIssue priority: %v", err)
	}
	fullA, err := f.e.app.BossIssueChanges(f.ctx, issueA.ID, 0)
	if err != nil {
		t.Fatalf("BossIssueChanges full A: %v", err)
	}
	limitedA, err := f.e.app.BossIssueChanges(f.ctx, issueA.ID, 2)
	if err != nil || len(limitedA) != 2 || limitedA[0].ID != fullA[0].ID || limitedA[1].ID != fullA[1].ID {
		t.Fatalf("limited changes = %+v full=%+v err=%v", limitedA, fullA, err)
	}
	if limitedA[0].Action != "issue.update" {
		t.Fatalf("newest change action = %s, want issue.update", limitedA[0].Action)
	}

	// Detail fallback anchors: no source columns, only detail message ids.
	issueC := f.seedIssue(f.p1, f.leader, "Issue C fallback", nil)
	detail, _ := json.Marshal(map[string]any{
		"requestMessageId": reqHBID, "decisionMessageId": decHBID,
	})
	if err := f.e.store.InsertAuditEntry(f.ctx, shared.AuditEntry{
		ActorID: f.cosID, Action: "issue.note", Target: issueC.ID, Detail: string(detail), CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert fallback audit: %v", err)
	}
	changesC, err := f.e.app.BossIssueChanges(f.ctx, issueC.ID, 0)
	if err != nil || len(changesC) != 1 {
		t.Fatalf("fallback changes = %+v err=%v", changesC, err)
	}
	if changesC[0].RoomID != f.office || changesC[0].MessageID != decHBID {
		t.Fatalf("fallback anchors = room %q message %q, want office %q decision %q", changesC[0].RoomID, changesC[0].MessageID, f.office, decHBID)
	}
}

func TestWorkT5DecisionEvents(t *testing.T) {
	t.Run("agent handback approval emits task and issue events; failure emits none", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "handback events", nil)
		task := f.seedTask(issue.ID, f.niuma, "handback task", nil)
		req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": task.ID})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.leader, f.office)
		eventBefore := f.e.app.Bus().LastID()
		if _, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "t5-event-hb"); terr != nil {
			t.Fatalf("handback approve: %v", terr)
		}
		taskEvents := workT5EventsSince(t, f.e, eventBefore, "task.updated")
		if workT5CountEvents(taskEvents, issue.ID, "complete", task.ID) != 1 {
			t.Fatalf("task.updated events = %+v", taskEvents)
		}
		for _, ev := range taskEvents {
			if ev["taskId"] == task.ID && (ev["projectId"] != f.p1 || ev["issueId"] != issue.ID || ev["action"] != "complete") {
				t.Fatalf("task.updated payload = %+v", ev)
			}
		}
		issueEvents := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(issueEvents, issue.ID, "task-complete", "") != 1 {
			t.Fatalf("issue.updated events = %+v", issueEvents)
		}
		for _, ev := range issueEvents {
			if ev["issueId"] == issue.ID && (ev["projectId"] != f.p1 || ev["action"] != "task-complete") {
				t.Fatalf("issue.updated payload = %+v", ev)
			}
		}

		// Repeated approval fails conflict and emits no new events.
		eventBefore = f.e.app.Bus().LastID()
		_, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "t5-event-hb-repeat")
		if terr == nil || terr.Code != shared.CodeConflict {
			t.Fatalf("repeat handback approval error = %v, want CONFLICT", terr)
		}
		if evs := append(workT5EventsSince(t, f.e, eventBefore, "task.updated"), workT5EventsSince(t, f.e, eventBefore, "issue.updated")...); len(evs) != 0 {
			t.Fatalf("failed handback approval emitted events: %+v", evs)
		}
	})

	t.Run("agent final_rollup approve and reject emit per-issue events; failure emits none", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issueA := f.seedIssue(f.p1, f.leader, "rollup event A", nil)
		issueB := f.seedIssue(f.p1, f.leader, "rollup event B", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"issueIds": []string{issueA.ID, issueB.ID},
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		eventBefore := f.e.app.Bus().LastID()
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "t5-event-fr"); terr != nil {
			t.Fatalf("final_rollup approve: %v", terr)
		}
		events := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(events, issueA.ID, "complete", "") != 1 || workT5CountEvents(events, issueB.ID, "complete", "") != 1 {
			t.Fatalf("final_rollup approve events = %+v", events)
		}
		if len(events) != 2 {
			t.Fatalf("final_rollup approve issue.updated count = %d, want 2: %+v", len(events), events)
		}
		for _, ev := range events {
			if ev["projectId"] != f.p1 || ev["action"] != "complete" {
				t.Fatalf("final_rollup approve payload = %+v", ev)
			}
		}

		issueC := f.seedIssue(f.p1, f.leader, "rollup reject C", nil)
		rejReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"issueIds": []string{issueC.ID},
		})
		rejID := messageID(t, rejReq)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		eventBefore = f.e.app.Bus().LastID()
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, rejID, false, "先等等", "", "t5-event-fr-rej"); terr != nil {
			t.Fatalf("final_rollup reject: %v", terr)
		}
		events = workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(events, issueC.ID, "decision-rejected", "") != 1 || workT5CountEvents(events, issueC.ID, "complete", "") != 0 {
			t.Fatalf("final_rollup reject events = %+v", events)
		}
		for _, ev := range events {
			if ev["projectId"] != f.p1 || ev["action"] != "decision-rejected" {
				t.Fatalf("final_rollup reject payload = %+v", ev)
			}
		}

		// Missing-target approval fails inside the transaction and emits none.
		// The request is stored directly to simulate a legacy message (sending
		// it now is rejected at room_say time).
		badReq := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom,
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{"iss_missing_event"}}))
		badID := badReq.ID
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		eventBefore = f.e.app.Bus().LastID()
		_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, badID, true, "", "", "t5-event-fr-fail")
		if terr == nil || terr.Code != shared.CodeNotFound {
			t.Fatalf("bad final_rollup approval error = %v, want NOT_FOUND", terr)
		}
		if evs := append(workT5EventsSince(t, f.e, eventBefore, "issue.updated"), workT5EventsSince(t, f.e, eventBefore, "task.updated")...); len(evs) != 0 {
			t.Fatalf("failed final_rollup approval emitted events: %+v", evs)
		}
	})

	t.Run("agent proposal approval emits create event; failure emits none", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"title": "事件提案", "background": "背景", "desiredResult": "结果", "projectId": f.p1,
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		eventBefore := f.e.app.Bus().LastID()
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "t5-event-prop"); terr != nil {
			t.Fatalf("proposal approve: %v", terr)
		}
		issues, err := f.e.store.ListIssues(f.ctx, f.p1)
		if err != nil || len(issues) != 1 {
			t.Fatalf("proposal issues = %+v err=%v", issues, err)
		}
		createdID := issues[0].ID
		events := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(events, createdID, "create", "") != 1 {
			t.Fatalf("proposal approve events = %+v", events)
		}
		for _, ev := range events {
			if ev["projectId"] != f.p1 || ev["action"] != "create" {
				t.Fatalf("proposal approve payload = %+v", ev)
			}
		}

		badReq := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom,
			workReqPart(shared.RequestKindProposal, map[string]any{
				"title": "   ", "background": "背景", "desiredResult": "结果", "projectId": f.p1,
			}))
		badID := badReq.ID
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		eventBefore = f.e.app.Bus().LastID()
		_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, badID, true, "", "", "t5-event-prop-fail")
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("bad proposal approval error = %v, want BAD_ARG", terr)
		}
		if evs := workT5EventsSince(t, f.e, eventBefore, "issue.updated"); len(evs) != 0 {
			t.Fatalf("failed proposal approval emitted events: %+v", evs)
		}
	})

	t.Run("boss HTTP decision path emits complete, decision-rejected and create events", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issueA := f.seedIssue(f.p1, f.leader, "boss event A", nil)
		issueB := f.seedIssue(f.p1, f.leader, "boss event B", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"issueIds": []string{issueA.ID, issueB.ID},
		})
		reqID := messageID(t, req)
		eventBefore := f.e.app.Bus().LastID()
		if _, err := f.e.app.BossSendMessage(f.ctx, f.leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}), shared.TextPart("同意")},
		}); err != nil {
			t.Fatalf("boss final_rollup approve: %v", err)
		}
		events := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if len(events) != 2 || workT5CountEvents(events, issueA.ID, "complete", "") != 1 || workT5CountEvents(events, issueB.ID, "complete", "") != 1 {
			t.Fatalf("boss approve events = %+v", events)
		}

		issueC := f.seedIssue(f.p1, f.leader, "boss reject C", nil)
		rejReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"issueIds": []string{issueC.ID},
		})
		rejID := messageID(t, rejReq)
		eventBefore = f.e.app.Bus().LastID()
		if _, err := f.e.app.BossSendMessage(f.ctx, f.leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: rejID, Approve: false}), shared.TextPart("先补证据")},
		}); err != nil {
			t.Fatalf("boss final_rollup reject: %v", err)
		}
		events = workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(events, issueC.ID, "decision-rejected", "") != 1 || len(events) != 1 {
			t.Fatalf("boss reject events = %+v", events)
		}

		propReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"title": "Boss 事件提案", "background": "背景", "desiredResult": "结果", "projectId": f.p1,
		})
		propID := messageID(t, propReq)
		eventBefore = f.e.app.Bus().LastID()
		if _, err := f.e.app.BossSendMessage(f.ctx, f.leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: propID, Approve: true}), shared.TextPart("同意")},
		}); err != nil {
			t.Fatalf("boss proposal approve: %v", err)
		}
		issues, err := f.e.store.ListIssues(f.ctx, f.p1)
		if err != nil || len(issues) != 4 {
			t.Fatalf("boss proposal issues = %+v err=%v", issues, err)
		}
		created := issues[len(issues)-1]
		if created.Title != "Boss 事件提案" {
			t.Fatalf("boss proposal created = %+v", created)
		}
		events = workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(events, created.ID, "create", "") != 1 || len(events) != 1 {
			t.Fatalf("boss proposal events = %+v", events)
		}

		// Failing Boss decision emits no events. The request is stored directly
		// to simulate a legacy message (sending it now is rejected at send time).
		badReq := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom,
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{"iss_missing_boss_event"}}))
		badID := badReq.ID
		eventBefore = f.e.app.Bus().LastID()
		if _, err := f.e.app.BossSendMessage(f.ctx, f.leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: badID, Approve: true}), shared.TextPart("同意")},
		}); err == nil {
			t.Fatalf("boss bad final_rollup approval succeeded")
		}
		if evs := workT5EventsSince(t, f.e, eventBefore, "issue.updated"); len(evs) != 0 {
			t.Fatalf("failed boss decision emitted events: %+v", evs)
		}
	})
}

func TestWorkT5InvalidFinalRollupTargetsNotProjected(t *testing.T) {
	f := newWorkDecisionEnv(t)
	leaderB, _ := f.e.createLeader("Leader B")
	p2 := f.seedProject("Project Two")
	now := "2026-01-01T00:00:00Z"

	issueB := f.seedIssue(f.p1, leaderB, "Leader B issue", nil)
	issueOtherProject := f.seedIssue(p2.ID, f.leader, "Leader A other project", nil)
	issueA1 := f.seedIssue(f.p1, f.leader, "Leader A issue 1", nil)
	issueA2 := f.seedIssue(f.p1, f.leader, "Leader A issue 2", nil)
	issueToAccept := f.seedIssue(f.p1, f.leader, "Leader A issue to accept", nil)
	issueDone := f.seedIssue(f.p1, f.leader, "done issue", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = now
	})
	issueClosed := f.seedIssue(f.p1, f.leader, "closed issue", func(i *shared.Issue) {
		i.Status = shared.IssueClosed
		i.ClosedAt = now
	})
	issueCancelled := f.seedIssue(f.p1, f.leader, "cancelled issue", func(i *shared.Issue) {
		i.Status = shared.IssueCancelled
		i.ClosedAt = now
	})
	issueArchived := f.seedIssue(f.p1, f.leader, "archived issue", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = now
		i.ArchivedAt = now
	})

	type invalidReq struct {
		name     string
		msgID    string
		issueIDs []string
	}
	var invalidReqs []invalidReq
	sendInvalid := func(name, wantCode string, issueIDs []string) {
		fields := map[string]any{"body": "invalid " + name, "issueIds": issueIDs}
		part := workReqPart(shared.RequestKindFinalRollup, fields)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)
		beforeEvents := f.e.app.Bus().LastID()
		_, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId":   f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{part}}},
		})
		if terr == nil || terr.Code != wantCode || strings.TrimSpace(terr.Hint) == "" {
			t.Fatalf("send invalid final_rollup %s error = %v, want %s with non-empty hint", name, terr, wantCode)
		}
		if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
			t.Fatalf("rejected final_rollup %s changed latestSeq %d -> %d", name, beforeSeq, got)
		}
		if evs := f.e.eventsSince(beforeEvents); len(evs) != 0 {
			// Background agent lifecycle events from fixture startup are unrelated
			// to the rejected send; no room/message/decision/work event may appear.
			for _, ev := range evs {
				if ev.Type == "agent.status" || ev.Type == "agent.working" {
					continue
				}
				t.Fatalf("rejected final_rollup %s published events: %+v", name, evs)
			}
		}
		// Store the same invalid card directly to verify legacy stored
		// requests still never project onto issues or await the CoS.
		legacy := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, part)
		invalidReqs = append(invalidReqs, invalidReq{name: name, msgID: legacy.ID, issueIDs: issueIDs})
	}
	sendInvalid("missing-issueIds", shared.CodeBadArg, nil)
	sendInvalid("empty-issueIds", shared.CodeBadArg, []string{"", "  "})
	sendInvalid("cross-leader", shared.CodeBadArg, []string{issueB.ID})
	sendInvalid("cross-project", shared.CodeBadArg, []string{issueA1.ID, issueOtherProject.ID})
	sendInvalid("missing", shared.CodeNotFound, []string{issueA1.ID, "iss_missing_review"})
	sendInvalid("accepted", shared.CodeConflict, []string{issueDone.ID})
	sendInvalid("closed", shared.CodeConflict, []string{issueClosed.ID})
	sendInvalid("cancelled", shared.CodeConflict, []string{issueCancelled.ID})
	sendInvalid("archived", shared.CodeConflict, []string{issueArchived.ID})

	// No invalid request may project onto any issue or await the CoS.
	for _, tc := range []struct{ issueID string }{
		{issueB.ID}, {issueOtherProject.ID}, {issueA1.ID}, {issueDone.ID},
		{issueClosed.ID}, {issueCancelled.ID}, {issueArchived.ID},
	} {
		read, err := f.e.app.ReadIssue(f.ctx, tc.issueID)
		if err != nil {
			t.Fatalf("ReadIssue %s after invalid requests: %v", tc.issueID, err)
		}
		if read.Issue.PendingRequest != nil {
			t.Fatalf("issue %s got pendingRequest from invalid request: %+v", tc.issueID, read.Issue.PendingRequest)
		}
	}
	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview after invalid requests: %v", err)
	}
	for _, item := range ov.AwaitingCoS {
		for _, inv := range invalidReqs {
			if item.RequestMessageID == inv.msgID {
				t.Fatalf("invalid request %s leaked into awaitingCoS: %+v", inv.name, item)
			}
		}
	}
	for _, inv := range invalidReqs {
		if len(inv.issueIDs) == 0 || strings.TrimSpace(inv.issueIDs[0]) == "" {
			continue
		}
		read, rerr := f.e.app.ReadIssue(f.ctx, inv.issueIDs[0])
		if rerr != nil {
			t.Fatalf("ReadIssue %s: %v", inv.issueIDs[0], rerr)
		}
		if read.Issue.PendingRequest != nil {
			t.Fatalf("invalid request %s projected pendingRequest: %+v", inv.name, read.Issue.PendingRequest)
		}
	}

	// A valid request still projects normally and only onto its own issue.
	validReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "valid rollup", "issueIds": []string{issueA1.ID},
	})
	validID := messageID(t, validReq)
	readA1, err := f.e.app.ReadIssue(f.ctx, issueA1.ID)
	if err != nil {
		t.Fatalf("ReadIssue valid A1: %v", err)
	}
	workT5CheckPending(t, readA1.Issue.PendingRequest, validID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "valid rollup", "")
	ov, err = f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview with valid request: %v", err)
	}
	if len(ov.AwaitingCoS) != 1 || ov.AwaitingCoS[0].RequestMessageID != validID {
		t.Fatalf("awaitingCoS with one valid request = %+v", ov.AwaitingCoS)
	}

	// Rejecting a valid request emits decision-rejected for its validated target.
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	eventBefore := f.e.app.Bus().LastID()
	if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, validID, false, "合法目标拒绝", "", "t5-invalid-valid-reject"); terr != nil {
		t.Fatalf("reject valid request: %v", terr)
	}
	validRejectEvents := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
	if len(validRejectEvents) != 1 || validRejectEvents[0]["issueId"] != issueA1.ID || validRejectEvents[0]["action"] != "decision-rejected" {
		t.Fatalf("valid reject events = %+v", validRejectEvents)
	}

	// Rejecting invalid/foreign-target requests commits the decision but emits
	// no issue/task update events for foreign or unvalidated issues.
	eventBefore = f.e.app.Bus().LastID()
	for i, inv := range invalidReqs {
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, inv.msgID, false, "无效目标拒绝", "", fmt.Sprintf("t5-invalid-reject-%d", i)); terr != nil {
			t.Fatalf("reject invalid request %s: %v", inv.name, terr)
		}
	}
	if evs := append(workT5EventsSince(t, f.e, eventBefore, "issue.updated"), workT5EventsSince(t, f.e, eventBefore, "task.updated")...); len(evs) != 0 {
		t.Fatalf("invalid target rejects emitted events: %+v", evs)
	}
	for _, inv := range invalidReqs {
		rec, found, rerr := f.e.store.GetRequestDecision(f.ctx, inv.msgID)
		if rerr != nil || !found || rec.Status != shared.RequestStatusRejected {
			t.Fatalf("invalid reject decision %s = %+v found=%v err=%v", inv.name, rec, found, rerr)
		}
	}

	// A request that was valid when sent disappears from both projections once
	// the issue becomes accepted (real-time current-state validation).
	acceptReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "then accepted", "issueIds": []string{issueToAccept.ID},
	})
	acceptID := messageID(t, acceptReq)
	readAccept, _ := f.e.app.ReadIssue(f.ctx, issueToAccept.ID)
	workT5CheckPending(t, readAccept.Issue.PendingRequest, acceptID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "then accepted", "")
	storedAccept := workStoredIssue(t, f.e, issueToAccept.ID)
	storedAccept.Status = shared.IssueAccepted
	storedAccept.ClosedAt = now
	if err := f.e.store.UpdateIssue(f.ctx, storedAccept); err != nil {
		t.Fatalf("accept issue for projection test: %v", err)
	}
	readAccept, _ = f.e.app.ReadIssue(f.ctx, issueToAccept.ID)
	if readAccept.Issue.PendingRequest != nil {
		t.Fatalf("accepted issue still has pendingRequest: %+v", readAccept.Issue.PendingRequest)
	}
	ov, _ = f.e.app.WorkOverview(f.ctx)
	for _, item := range ov.AwaitingCoS {
		if item.RequestMessageID == acceptID {
			t.Fatalf("accepted target request leaked into awaitingCoS: %+v", item)
		}
	}
	eventBefore = f.e.app.Bus().LastID()
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, acceptID, false, "已接受不再展示", "", "t5-invalid-accepted-reject"); terr != nil {
		t.Fatalf("reject request whose target became accepted: %v", terr)
	}
	if evs := workT5EventsSince(t, f.e, eventBefore, "issue.updated"); len(evs) != 0 {
		t.Fatalf("reject after target became accepted emitted events: %+v", evs)
	}

	// An author whose role is no longer Leader no longer projects or awaits.
	roleReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "role changes", "issueIds": []string{issueA2.ID},
	})
	roleID := messageID(t, roleReq)
	readA2, _ := f.e.app.ReadIssue(f.ctx, issueA2.ID)
	workT5CheckPending(t, readA2.Issue.PendingRequest, roleID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "role changes", "")
	if _, err := f.e.db.Exec(`UPDATE agents SET role = ? WHERE id = ?`, shared.RoleNiuma, f.leader); err != nil {
		t.Fatalf("downgrade leader role: %v", err)
	}
	readA2, _ = f.e.app.ReadIssue(f.ctx, issueA2.ID)
	if readA2.Issue.PendingRequest != nil {
		t.Fatalf("pendingRequest survived author role downgrade: %+v", readA2.Issue.PendingRequest)
	}
	ov, _ = f.e.app.WorkOverview(f.ctx)
	for _, item := range ov.AwaitingCoS {
		if item.RequestMessageID == roleID {
			t.Fatalf("request survived author role downgrade in awaitingCoS: %+v", item)
		}
	}
}

func TestWorkT5WorkOverviewProjectTieBreak(t *testing.T) {
	e := newM7Env(t)
	createdAt := "2026-01-01T00:00:00Z"
	p1 := workT5CreateProject(t, e, "Same Second One", shared.ProjectActive, createdAt)
	p2 := workT5CreateProject(t, e, "Same Second Two", shared.ProjectActive, createdAt)
	want := []string{p1.ID, p2.ID}
	if want[1] < want[0] {
		want[0], want[1] = want[1], want[0]
	}
	ov, err := e.app.WorkOverview(e.ctx)
	if err != nil {
		t.Fatalf("WorkOverview tie-break: %v", err)
	}
	if len(ov.Projects) != 2 || ov.Projects[0].ProjectID != want[0] || ov.Projects[1].ProjectID != want[1] {
		t.Fatalf("project order = %+v, want created_at,id order %v", ov.Projects, want)
	}
}

func TestWorkT5BossSmallCases(t *testing.T) {
	t.Run("PATCH reopen uses reopen wording", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "PATCH reopen", func(i *shared.Issue) {
			i.Status = shared.IssueAccepted
			i.ClosedAt = "2026-01-01T00:00:00Z"
		})
		inProgress := shared.IssueInProgress
		eventBefore := f.e.app.Bus().LastID()
		updated, err := f.e.app.BossUpdateIssue(f.ctx, issue.ID, IssuePatchInput{Status: &inProgress})
		if err != nil {
			t.Fatalf("PATCH reopen: %v", err)
		}
		if updated.Status != shared.IssueInProgress {
			t.Fatalf("PATCH reopen status = %s", updated.Status)
		}
		cosNotices := workT5NoticePayloads(t, f.e, f.cosID)
		if workT5FindNotice(cosNotices, fmt.Sprintf("Boss 重新打开了 issue #%d", issue.Number)) == nil {
			t.Fatalf("PATCH reopen CoS notice missing: %v", cosNotices)
		}
		leaderNotices := workT5NoticePayloads(t, f.e, f.leader)
		if workT5FindNotice(leaderNotices, fmt.Sprintf("你手上的 issue #%d『%s』改了", issue.Number, issue.Title)) == nil {
			t.Fatalf("PATCH reopen leader notice missing: %v", leaderNotices)
		}
		events := workT5EventsSince(t, f.e, eventBefore, "issue.updated")
		if workT5CountEvents(events, issue.ID, "", "") != 1 {
			t.Fatalf("PATCH reopen events = %+v", events)
		}
	})

	t.Run("repeat cancel no-op sends no notices audits or events", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "Cancel no-op", nil)
		if _, err := f.e.app.BossCancelIssue(f.ctx, issue.ID, "第一次取消"); err != nil {
			t.Fatalf("first cancel: %v", err)
		}
		cosBefore := len(workT5NoticePayloads(t, f.e, f.cosID))
		leaderBefore := len(workT5NoticePayloads(t, f.e, f.leader))
		auditBefore := workT5AuditCount(t, f.e, issue.ID, "issue.cancel")
		eventBefore := f.e.app.Bus().LastID()
		again, err := f.e.app.BossCancelIssue(f.ctx, issue.ID, "重复取消")
		if err != nil || again.Status != shared.IssueCancelled {
			t.Fatalf("repeat cancel = %+v err=%v", again, err)
		}
		if len(workT5NoticePayloads(t, f.e, f.cosID)) != cosBefore || len(workT5NoticePayloads(t, f.e, f.leader)) != leaderBefore {
			t.Fatalf("repeat cancel sent notices")
		}
		if workT5AuditCount(t, f.e, issue.ID, "issue.cancel") != auditBefore {
			t.Fatalf("repeat cancel wrote audit")
		}
		if evs := append(workT5EventsSince(t, f.e, eventBefore, "issue.updated"), workT5EventsSince(t, f.e, eventBefore, "task.updated")...); len(evs) != 0 {
			t.Fatalf("repeat cancel emitted events: %+v", evs)
		}
	})

	t.Run("missing CoS skips CoS notice but still notifies owner", func(t *testing.T) {
		e := newM7Env(t)
		leader, _ := e.createLeader("Leader")
		project := workT5CreateProject(t, e, "No CoS project", shared.ProjectActive, "2026-01-01T00:00:00Z")
		now := "2026-01-01T00:00:00Z"
		issue := shared.Issue{
			ID: id.New("iss"), ProjectID: project.ID, Title: "No CoS issue",
			OwnerAgentID: leader, Priority: shared.IssuePriorityMedium, Status: shared.IssueOpen,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := e.store.CreateIssue(e.ctx, issue); err != nil {
			t.Fatalf("create no-CoS issue: %v", err)
		}
		stored, found, err := e.store.GetIssue(e.ctx, issue.ID)
		if err != nil || !found {
			t.Fatalf("read no-CoS issue: found=%v err=%v", found, err)
		}
		cancelled, err := e.app.BossCancelIssue(e.ctx, stored.ID, "no cos")
		if err != nil || cancelled.Status != shared.IssueCancelled {
			t.Fatalf("cancel without CoS = %+v err=%v", cancelled, err)
		}
		leaderNotices := workT5NoticePayloads(t, e, leader)
		if workT5FindNotice(leaderNotices, fmt.Sprintf("你手上的 issue #%d『%s』改了", stored.Number, stored.Title)) == nil {
			t.Fatalf("owner notice missing without CoS: %v", leaderNotices)
		}
	})
}

type workT5FaultQueries struct {
	ports.Queries
	getIssueErr   error
	getProjectErr error
	getAgentErr   error
}

func (q workT5FaultQueries) GetIssue(ctx context.Context, id string) (shared.Issue, bool, error) {
	if q.getIssueErr != nil {
		return shared.Issue{}, false, q.getIssueErr
	}
	return q.Queries.GetIssue(ctx, id)
}

func (q workT5FaultQueries) GetProject(ctx context.Context, id string) (shared.Project, bool, error) {
	if q.getProjectErr != nil {
		return shared.Project{}, false, q.getProjectErr
	}
	return q.Queries.GetProject(ctx, id)
}

func (q workT5FaultQueries) GetAgent(ctx context.Context, id string) (shared.Agent, bool, error) {
	if q.getAgentErr != nil {
		return shared.Agent{}, false, q.getAgentErr
	}
	return q.Queries.GetAgent(ctx, id)
}

func workT5InsertRequestMessage(t *testing.T, e *m7Env, roomID, msgID, authorID, authorKind string, req shared.RequestContent) shared.Message {
	t.Helper()
	msg := shared.Message{
		ID: msgID, RoomID: roomID, Seq: t5Latest(t, e, roomID) + 1,
		AuthorID: authorID, AuthorKind: authorKind,
		Content: shared.Content{shared.RequestPart(req)},
		Kind:    shared.MessageText, Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"),
		CreatedAt: nowString(),
	}
	if err := e.store.InsertMessage(e.ctx, msg); err != nil {
		t.Fatalf("insert request message %s: %v", msgID, err)
	}
	return msg
}

func workT5AwaitingByRequestID(ov shared.WorkOverview, requestMessageID string) []shared.WorkOverviewAwaiting {
	out := make([]shared.WorkOverviewAwaiting, 0)
	for _, item := range ov.AwaitingCoS {
		if item.RequestMessageID == requestMessageID {
			out = append(out, item)
		}
	}
	return out
}

func TestWorkT5ProposalValidationProjection(t *testing.T) {
	t.Run("invalid proposals stay out of awaitingCoS", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		cases := []struct {
			name     string
			fields   map[string]any
			wantCode string
		}{
			{"missing title", map[string]any{"projectId": f.p1, "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
			{"missing background", map[string]any{"projectId": f.p1, "title": "t", "desiredResult": "d"}, shared.CodeBadArg},
			{"missing desiredResult", map[string]any{"projectId": f.p1, "title": "t", "background": "b"}, shared.CodeBadArg},
			{"blank title", map[string]any{"projectId": f.p1, "title": "  ", "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
			{"blank background", map[string]any{"projectId": f.p1, "title": "t", "background": " \n", "desiredResult": "d"}, shared.CodeBadArg},
			{"blank desiredResult", map[string]any{"projectId": f.p1, "title": "t", "background": "b", "desiredResult": "\t"}, shared.CodeBadArg},
			{"title too long", map[string]any{"projectId": f.p1, "title": strings.Repeat("t", work.TitleMaxLen+1), "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
			{"merged text too long", map[string]any{"projectId": f.p1, "title": "t", "background": strings.Repeat("b", work.DescriptionMaxLen), "desiredResult": "d"}, shared.CodeBadArg},
			{"project not found", map[string]any{"projectId": "prj_missing_proposal", "title": "t", "background": "b", "desiredResult": "d"}, shared.CodeNotFound},
			{"no project and no owned issue to infer", map[string]any{"title": "t", "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
		}
		ids := make([]string, 0, len(cases))
		for _, tc := range cases {
			part := workReqPart(shared.RequestKindProposal, tc.fields)
			_, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
				"roomId":   f.leaderRoom,
				"messages": []map[string]any{{"kind": "text", "content": []any{part}}},
			})
			if terr == nil || terr.Code != tc.wantCode || strings.TrimSpace(terr.Hint) == "" {
				t.Fatalf("send invalid proposal %q error = %v, want %s with non-empty hint", tc.name, terr, tc.wantCode)
			}
			// Store the invalid card directly to verify projection hardening on
			// legacy stored requests.
			legacy := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, part)
			ids = append(ids, legacy.ID)
		}
		ov, err := f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview: %v", err)
		}
		for i, id := range ids {
			if got := workT5AwaitingByRequestID(ov, id); len(got) != 0 {
				t.Fatalf("invalid proposal %q leaked into awaitingCoS: %+v", cases[i].name, got)
			}
		}
		if len(ov.AwaitingCoS) != 0 {
			t.Fatalf("awaitingCoS = %+v, want empty", ov.AwaitingCoS)
		}
	})

	t.Run("valid explicit and inferred proposals appear and approval still works", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		explicit := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f.p1, "title": " 明确提案 ", "background": "背景", "desiredResult": "结果",
		})
		explicitID := messageID(t, explicit)
		// Inference requires an owned issue in a project.
		f.seedIssue(f.p1, f.leader, "owned for inference", nil)
		inferred := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"title": "推断提案", "background": "背景", "desiredResult": "结果",
		})
		inferredID := messageID(t, inferred)

		ov, err := f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview: %v", err)
		}
		gotExplicit := workT5AwaitingByRequestID(ov, explicitID)
		if len(gotExplicit) != 1 || gotExplicit[0].Kind != shared.RequestKindProposal ||
			gotExplicit[0].Title != "明确提案" || gotExplicit[0].Body != "proposal body" {
			t.Fatalf("explicit proposal awaiting = %+v", gotExplicit)
		}
		gotInferred := workT5AwaitingByRequestID(ov, inferredID)
		if len(gotInferred) != 1 || gotInferred[0].Kind != shared.RequestKindProposal ||
			gotInferred[0].Title != "推断提案" {
			t.Fatalf("inferred proposal awaiting = %+v", gotInferred)
		}

		// Approval still creates the issue with the validated title/goal.
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, explicitID, true, "", "", "t5-proposal-valid-explicit"); terr != nil {
			t.Fatalf("approve valid proposal: %v", terr)
		}
		issues, err := f.e.store.ListIssues(f.ctx, f.p1)
		if err != nil || len(issues) != 2 {
			t.Fatalf("issues after proposal approval = %+v err=%v", issues, err)
		}
		foundCreated := false
		for _, issue := range issues {
			if issue.Title == "明确提案" {
				foundCreated = true
			}
		}
		if !foundCreated {
			t.Fatalf("approved proposal did not create trimmed-title issue: %+v", issues)
		}
		ov, err = f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview after approval: %v", err)
		}
		if got := workT5AwaitingByRequestID(ov, explicitID); len(got) != 0 {
			t.Fatalf("approved proposal still in awaitingCoS: %+v", got)
		}
		if got := workT5AwaitingByRequestID(ov, inferredID); len(got) != 1 {
			t.Fatalf("unapproved inferred proposal missing: %+v", got)
		}
	})
}

func TestWorkT5ArchivedLeaderProjectionConsistency(t *testing.T) {
	f := newWorkDecisionEnv(t)
	draft := f.seedIssue(f.p1, f.leader, "draft owned by leader", func(i *shared.Issue) {
		i.Status = shared.IssueDraft
	})
	reqFR := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "archived leader rollup", "issueIds": []string{draft.ID},
	})
	reqFRID := messageID(t, reqFR)
	reqProp := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"projectId": f.p1, "title": "archived leader proposal", "background": "b", "desiredResult": "d",
	})
	reqPropID := messageID(t, reqProp)

	read, err := f.e.app.ReadIssue(f.ctx, draft.ID)
	if err != nil {
		t.Fatalf("ReadIssue before archive: %v", err)
	}
	workT5CheckPending(t, read.Issue.PendingRequest, reqFRID, f.leaderRoom, f.leader, "Leader", shared.RequestKindFinalRollup, "archived leader rollup", "")
	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview before archive: %v", err)
	}
	if len(workT5AwaitingByRequestID(ov, reqFRID)) != 1 || len(workT5AwaitingByRequestID(ov, reqPropID)) != 1 {
		t.Fatalf("awaiting before archive = %+v, want final_rollup and proposal", ov.AwaitingCoS)
	}
	for _, item := range ov.AwaitingCoS {
		if item.Kind == "issue_unassigned" && item.IssueID == draft.ID {
			t.Fatalf("active-owner draft unexpectedly unassigned: %+v", item)
		}
	}

	if err := f.e.store.UpdateAgentStatus(f.ctx, f.leader, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader: %v", err)
	}
	read, err = f.e.app.ReadIssue(f.ctx, draft.ID)
	if err != nil {
		t.Fatalf("ReadIssue after archive: %v", err)
	}
	if read.Issue.PendingRequest != nil {
		t.Fatalf("archived leader pendingRequest = %+v, want nil", read.Issue.PendingRequest)
	}
	ov, err = f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview after archive: %v", err)
	}
	if got := workT5AwaitingByRequestID(ov, reqFRID); len(got) != 0 {
		t.Fatalf("archived leader final_rollup leaked into awaitingCoS: %+v", got)
	}
	if got := workT5AwaitingByRequestID(ov, reqPropID); len(got) != 0 {
		t.Fatalf("archived leader proposal leaked into awaitingCoS: %+v", got)
	}
	unassigned := 0
	for _, item := range ov.AwaitingCoS {
		if item.Kind == "issue_unassigned" && item.IssueID == draft.ID {
			unassigned++
			if item.ProjectID != f.p1 || item.Number != draft.Number || item.Status != shared.IssueDraft {
				t.Fatalf("unassigned archived-owner item = %+v", item)
			}
		}
	}
	if unassigned != 1 || len(ov.AwaitingCoS) != 1 {
		t.Fatalf("awaiting after archive = %+v, want exactly one issue_unassigned", ov.AwaitingCoS)
	}

	// Approval revalidates the active Leader rule and rejects archived authors.
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqFRID, true, "", "", "t5-archived-fr-approve")
	if terr == nil || terr.Code != shared.CodeForbidden {
		t.Fatalf("archived leader final_rollup approval error = %v, want FORBIDDEN", terr)
	}
	if _, found, derr := f.e.store.GetRequestDecision(f.ctx, reqFRID); derr != nil || found {
		t.Fatalf("archived leader approval stored decision found=%v err=%v", found, derr)
	}
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	_, terr = t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqPropID, true, "", "", "t5-archived-prop-approve")
	if terr == nil || terr.Code != shared.CodeForbidden {
		t.Fatalf("archived leader proposal approval error = %v, want FORBIDDEN", terr)
	}
	if _, found, derr := f.e.store.GetRequestDecision(f.ctx, reqPropID); derr != nil || found {
		t.Fatalf("archived leader proposal approval stored decision found=%v err=%v", found, derr)
	}
	issues, err := f.e.store.ListIssues(f.ctx, f.p1)
	if err != nil || len(issues) != 1 {
		t.Fatalf("issues after rejected archived proposals = %+v err=%v", issues, err)
	}
}

func TestWorkT5ProjectionHardening(t *testing.T) {
	t.Run("forged empty body and non-member author are skipped", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issueA := f.seedIssue(f.p1, f.leader, "forged target", nil)
		empty := workT5InsertRequestMessage(t, f.e, f.leaderRoom, "msg_t5_forged_empty",
			f.leader, shared.AuthorLeader,
			shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "  ", IssueIDs: []string{issueA.ID}})
		readA, err := f.e.app.ReadIssue(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("ReadIssue A: %v", err)
		}
		if readA.Issue.PendingRequest != nil {
			t.Fatalf("empty-body forged request projected: %+v", readA.Issue.PendingRequest)
		}
		ov, err := f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview forged empty: %v", err)
		}
		if got := workT5AwaitingByRequestID(ov, empty.ID); len(got) != 0 {
			t.Fatalf("empty-body forged request leaked into awaitingCoS: %+v", got)
		}

		otherLeader, _ := f.e.createLeader("Other Leader")
		issueB := f.seedIssue(f.p1, otherLeader, "other leader issue", nil)
		nonmember := workT5InsertRequestMessage(t, f.e, f.leaderRoom, "msg_t5_forged_nonmember",
			otherLeader, shared.AuthorLeader,
			shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "nonmember", IssueIDs: []string{issueB.ID}})
		readB, err := f.e.app.ReadIssue(f.ctx, issueB.ID)
		if err != nil {
			t.Fatalf("ReadIssue B: %v", err)
		}
		if readB.Issue.PendingRequest != nil {
			t.Fatalf("non-member author request projected: %+v", readB.Issue.PendingRequest)
		}
		ov, err = f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview forged nonmember: %v", err)
		}
		if got := workT5AwaitingByRequestID(ov, nonmember.ID); len(got) != 0 {
			t.Fatalf("non-member author request leaked into awaitingCoS: %+v", got)
		}
	})

	t.Run("mixed request parts are all-or-nothing", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issueA := f.seedIssue(f.p1, f.leader, "mixed target", nil)
		mixedParts := []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueA.ID}}),
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{"iss_missing_mixed"}}),
		}
		if _, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId":   f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{mixedParts[0], mixedParts[1]}}},
		}); terr == nil || terr.Code != shared.CodeNotFound || strings.TrimSpace(terr.Hint) == "" {
			t.Fatalf("send mixed invalid final_rollup error = %v, want NOT_FOUND with hint", terr)
		}
		// Legacy stored mixed message is still never projected.
		mixed := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, mixedParts...)
		mixedID := mixed.ID
		readA, err := f.e.app.ReadIssue(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("ReadIssue mixed target: %v", err)
		}
		if readA.Issue.PendingRequest != nil {
			t.Fatalf("mixed invalid message projected pendingRequest: %+v", readA.Issue.PendingRequest)
		}
		ov, err := f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview mixed: %v", err)
		}
		if got := workT5AwaitingByRequestID(ov, mixedID); len(got) != 0 {
			t.Fatalf("mixed invalid message leaked into awaitingCoS: %+v", got)
		}

		// Duplicate final_rollup targets in one message would fail approval on
		// the second part; they are rejected at send time and a legacy stored
		// message is not projected either.
		dupParts := []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueA.ID}}),
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueA.ID}}),
		}
		if _, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId":   f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{dupParts[0], dupParts[1]}}},
		}); terr == nil || terr.Code != shared.CodeBadArg || strings.TrimSpace(terr.Hint) == "" {
			t.Fatalf("send overlapping final_rollup error = %v, want BAD_ARG with hint", terr)
		}
		dup := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, dupParts...)
		dupID := dup.ID
		readA, err = f.e.app.ReadIssue(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("ReadIssue duplicate target: %v", err)
		}
		if readA.Issue.PendingRequest != nil {
			t.Fatalf("duplicate-overlap message projected pendingRequest: %+v", readA.Issue.PendingRequest)
		}
		ov, err = f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview duplicate overlap: %v", err)
		}
		if got := workT5AwaitingByRequestID(ov, dupID); len(got) != 0 {
			t.Fatalf("duplicate-overlap message leaked into awaitingCoS: %+v", got)
		}

		// A fully valid multi-part message is still projected.
		validMixed := workSendRequestParts(t, f.e, f.leader, f.leaderRoom, []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueA.ID}}),
			workReqPart(shared.RequestKindProposal, map[string]any{
				"title": "mixed proposal", "background": "b", "desiredResult": "d", "projectId": f.p1,
			}),
		})
		validMixedID := messageID(t, validMixed)
		readA, err = f.e.app.ReadIssue(f.ctx, issueA.ID)
		if err != nil {
			t.Fatalf("ReadIssue valid mixed target: %v", err)
		}
		if readA.Issue.PendingRequest == nil || readA.Issue.PendingRequest.MessageID != validMixedID {
			t.Fatalf("valid mixed message pendingRequest = %+v", readA.Issue.PendingRequest)
		}
		ov, err = f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview valid mixed: %v", err)
		}
		items := workT5AwaitingByRequestID(ov, validMixedID)
		kinds := map[string]int{}
		for _, item := range items {
			kinds[item.Kind]++
		}
		if kinds[shared.RequestKindFinalRollup] != 1 || kinds[shared.RequestKindProposal] != 1 {
			t.Fatalf("valid mixed awaiting = %+v, want one final_rollup and one proposal", ov.AwaitingCoS)
		}
	})
}

func TestWorkT5InternalValidationErrorsPropagate(t *testing.T) {
	t.Run("final_rollup reject and approve propagate INTERNAL", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "internal target", nil)
		reqMsg := shared.Message{
			ID: "msg_t5_internal_req", RoomID: f.leaderRoom,
			Seq:      t5Latest(t, f.e, f.leaderRoom) + 1,
			AuthorID: f.leader, AuthorKind: shared.AuthorLeader,
			Content: shared.Content{shared.RequestPart(shared.RequestContent{
				Kind: shared.RequestKindFinalRollup, Body: "x", IssueIDs: []string{issue.ID},
			})},
			Kind: shared.MessageText, Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
		}
		if err := f.e.store.InsertMessage(f.ctx, reqMsg); err != nil {
			t.Fatalf("insert internal reject request: %v", err)
		}
		decMsg := shared.Message{
			ID: "msg_t5_internal_dec", RoomID: f.leaderRoom,
			AuthorID: f.cosID, AuthorKind: shared.AuthorCoS,
			Kind: shared.MessageText, Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
		}
		fault := workT5FaultQueries{Queries: f.e.store, getIssueErr: errors.New("injected final_rollup issue lookup failure")}
		for _, approve := range []bool{false, true} {
			ctx, collector := withDecisionEventCollector(f.ctx)
			_, err := f.e.app.decideFinalRollupRequest(ctx, fault, reqMsg, *reqMsg.Content[0].Request,
				shared.DecisionContent{Request: reqMsg.ID, Approve: approve}, decMsg)
			se, ok := shared.AsError(err)
			if err == nil || !ok || se.Code != shared.CodeInternal {
				t.Fatalf("approve=%v error = %v, want INTERNAL", approve, err)
			}
			if len(collector.events) != 0 {
				t.Fatalf("approve=%v staged events despite INTERNAL error: %+v", approve, collector.events)
			}
		}
	})

	t.Run("pending snapshot propagates INTERNAL for final_rollup and proposal", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "internal pending issue", nil)
		workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}})
		faultFR := workT5FaultQueries{Queries: f.e.store, getIssueErr: errors.New("injected snapshot issue failure")}
		if _, err := f.e.app.pendingRequestSnapshot(f.ctx, faultFR); err == nil {
			t.Fatalf("pending snapshot swallowed injected final_rollup INTERNAL error")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeInternal {
			t.Fatalf("pending snapshot final_rollup error = %v, want INTERNAL", err)
		}

		f2 := newWorkDecisionEnv(t)
		workSendRequest(t, f2.e, f2.leader, f2.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f2.p1, "title": "internal proposal", "background": "b", "desiredResult": "d",
		})
		faultProp := workT5FaultQueries{Queries: f2.e.store, getProjectErr: errors.New("injected snapshot project failure")}
		if _, err := f2.e.app.pendingRequestSnapshot(f2.ctx, faultProp); err == nil {
			t.Fatalf("pending snapshot swallowed injected proposal INTERNAL error")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeInternal {
			t.Fatalf("pending snapshot proposal error = %v, want INTERNAL", err)
		}
	})

	t.Run("GetAgent INTERNAL propagates on reject and pending snapshot", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "get agent internal", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "get agent fault", "issueIds": []string{issue.ID},
		})
		reqID := messageID(t, req)
		fault := workT5FaultQueries{Queries: f.e.store, getAgentErr: errors.New("injected get agent failure")}
		if _, err := f.e.app.pendingRequestSnapshot(f.ctx, fault); err == nil {
			t.Fatalf("pending snapshot swallowed injected GetAgent INTERNAL error")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeInternal {
			t.Fatalf("pending snapshot GetAgent error = %v, want INTERNAL", err)
		}
		storedMsg, found, err := f.e.store.GetMessage(f.ctx, reqID)
		if err != nil || !found {
			t.Fatalf("read stored request: found=%v err=%v", found, err)
		}
		decMsg := shared.Message{
			ID: "msg_t5_get_agent_dec", RoomID: f.leaderRoom,
			AuthorID: f.cosID, AuthorKind: shared.AuthorCoS,
			Kind: shared.MessageText, Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
		}
		ctx, collector := withDecisionEventCollector(f.ctx)
		_, err = f.e.app.decideFinalRollupRequest(ctx, fault, storedMsg, *storedMsg.Content[0].Request,
			shared.DecisionContent{Request: reqID, Approve: false}, decMsg)
		if se, ok := shared.AsError(err); err == nil || !ok || se.Code != shared.CodeInternal {
			t.Fatalf("reject GetAgent error = %v, want INTERNAL", err)
		}
		if len(collector.events) != 0 {
			t.Fatalf("reject GetAgent INTERNAL staged events: %+v", collector.events)
		}
	})
}

func TestWorkT5RejectEventConsistency(t *testing.T) {
	rejectEvents := func(t *testing.T, f *workDecisionEnv, reqID, clientID string) ([]map[string]any, *shared.Error) {
		t.Helper()
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		eventBefore := f.e.app.Bus().LastID()
		_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, false, "拒绝请求", "", clientID)
		if terr != nil {
			return nil, terr
		}
		events := append(workT5EventsSince(t, f.e, eventBefore, "issue.updated"),
			workT5EventsSince(t, f.e, eventBefore, "task.updated")...)
		return events, nil
	}

	t.Run("mixed valid and invalid final parts emit no reject events", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "mixed reject target", nil)
		parts := []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}}),
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{"iss_missing_reject_mixed"}}),
		}
		if _, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId":   f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{parts[0], parts[1]}}},
		}); terr == nil || terr.Code != shared.CodeNotFound {
			t.Fatalf("send mixed invalid final_rollup error = %v, want NOT_FOUND", terr)
		}
		// Legacy stored message: rejecting it must still emit no events.
		msg := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, parts...)
		msgID := msg.ID
		events, terr := rejectEvents(t, f, msgID, "t5-reject-mixed")
		if terr != nil {
			t.Fatalf("reject mixed message: %v", terr)
		}
		if len(events) != 0 {
			t.Fatalf("mixed invalid reject emitted events: %+v", events)
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, msgID)
		if err != nil || !found || rec.Status != shared.RequestStatusRejected {
			t.Fatalf("mixed reject decision = %+v found=%v err=%v", rec, found, err)
		}
	})

	t.Run("valid final plus invalid proposal emits no reject events", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "mixed proposal reject target", nil)
		parts := []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}}),
			workReqPart(shared.RequestKindProposal, map[string]any{"background": "b", "desiredResult": "d", "projectId": f.p1}),
		}
		if _, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId":   f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{parts[0], parts[1]}}},
		}); terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("send mixed invalid proposal error = %v, want BAD_ARG", terr)
		}
		msg := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, parts...)
		msgID := msg.ID
		events, terr := rejectEvents(t, f, msgID, "t5-reject-mixed-proposal")
		if terr != nil {
			t.Fatalf("reject mixed proposal message: %v", terr)
		}
		if len(events) != 0 {
			t.Fatalf("mixed invalid proposal reject emitted events: %+v", events)
		}
	})

	t.Run("overlapping final parts emit no reject events", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "overlap reject target", nil)
		parts := []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}}),
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}}),
		}
		if _, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId":   f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{parts[0], parts[1]}}},
		}); terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("send overlapping final_rollup error = %v, want BAD_ARG", terr)
		}
		msg := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, parts...)
		msgID := msg.ID
		events, terr := rejectEvents(t, f, msgID, "t5-reject-overlap")
		if terr != nil {
			t.Fatalf("reject overlapping message: %v", terr)
		}
		if len(events) != 0 {
			t.Fatalf("overlapping reject emitted events: %+v", events)
		}
	})

	t.Run("disjoint valid final parts emit one event per target issue", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issueA := f.seedIssue(f.p1, f.leader, "disjoint A", nil)
		issueB := f.seedIssue(f.p1, f.leader, "disjoint B", nil)
		msg := workSendRequestParts(t, f.e, f.leader, f.leaderRoom, []map[string]any{
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueA.ID}}),
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueB.ID}}),
		})
		msgID := messageID(t, msg)
		for _, issueID := range []string{issueA.ID, issueB.ID} {
			read, err := f.e.app.ReadIssue(f.ctx, issueID)
			if err != nil || read.Issue.PendingRequest == nil || read.Issue.PendingRequest.MessageID != msgID {
				t.Fatalf("disjoint valid part pending for %s = %+v err=%v", issueID, read.Issue.PendingRequest, err)
			}
		}
		events, terr := rejectEvents(t, f, msgID, "t5-reject-disjoint")
		if terr != nil {
			t.Fatalf("reject disjoint message: %v", terr)
		}
		if len(events) != 2 {
			t.Fatalf("disjoint reject events = %+v, want exactly 2", events)
		}
		counts := map[string]int{}
		for _, ev := range events {
			if ev["action"] != "decision-rejected" || ev["projectId"] != f.p1 {
				t.Fatalf("disjoint reject payload = %+v", ev)
			}
			if id, _ := ev["issueId"].(string); id != "" {
				counts[id]++
			}
		}
		if counts[issueA.ID] != 1 || counts[issueB.ID] != 1 || len(counts) != 2 {
			t.Fatalf("disjoint reject issue counts = %+v, want each issue once", counts)
		}
	})

	t.Run("proposal reject emits no issue events", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f.p1, "title": "reject proposal", "background": "b", "desiredResult": "d",
		})
		reqID := messageID(t, req)
		events, terr := rejectEvents(t, f, reqID, "t5-reject-proposal")
		if terr != nil {
			t.Fatalf("reject proposal: %v", terr)
		}
		if len(events) != 0 {
			t.Fatalf("proposal reject emitted issue events: %+v", events)
		}
		issues, err := f.e.store.ListIssues(f.ctx, f.p1)
		if err != nil || len(issues) != 0 {
			t.Fatalf("proposal reject created issues = %+v err=%v", issues, err)
		}
	})
}
