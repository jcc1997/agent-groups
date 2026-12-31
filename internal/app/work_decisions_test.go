package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// workDecisionEnv builds a real app.New environment WITHOUT stub handlers, so
// the handlers registered by New are the ones under test.
type workDecisionEnv struct {
	t          *testing.T
	ctx        context.Context
	e          *m7Env
	leader     string
	leaderRoom string
	niuma      string
	office     string
	cosID      string
	p1         string
}

func newWorkDecisionEnv(t *testing.T) *workDecisionEnv {
	t.Helper()
	e := newM7Env(t)
	f := &workDecisionEnv{t: t, ctx: e.ctx, e: e}
	f.leader, f.leaderRoom = e.createLeader("Leader")
	f.niuma, f.office = e.createNiuma(f.leader, "阿牛")
	f.cosID, _ = e.seedCoS()
	f.p1 = f.seedProject("Project One").ID
	return f
}

func (f *workDecisionEnv) seedProject(name string) shared.Project {
	f.t.Helper()
	now := "2026-01-01T00:00:00Z"
	p := shared.Project{
		ID: id.New("prj"), Name: name, Status: shared.ProjectActive,
		Playbook: work.StarterPlaybook(), CreatedAt: now, UpdatedAt: now,
	}
	if err := f.e.store.CreateProject(f.ctx, p); err != nil {
		f.t.Fatalf("seed project %s: %v", name, err)
	}
	return p
}

func (f *workDecisionEnv) seedIssue(projectID, ownerID, title string, mutate func(*shared.Issue)) shared.Issue {
	f.t.Helper()
	now := "2026-01-01T00:00:00Z"
	issue := shared.Issue{
		ID: id.New("iss"), ProjectID: projectID, Title: title, Goal: "goal " + title,
		OwnerAgentID: ownerID, Priority: shared.IssuePriorityMedium, Status: shared.IssueOpen,
		CreatedAt: now, UpdatedAt: now,
	}
	if mutate != nil {
		mutate(&issue)
	}
	if issue.CreatedAt == "" {
		issue.CreatedAt = now
	}
	if issue.UpdatedAt == "" {
		issue.UpdatedAt = now
	}
	if err := f.e.store.CreateIssue(f.ctx, issue); err != nil {
		f.t.Fatalf("seed issue %s: %v", title, err)
	}
	got, found, err := f.e.store.GetIssue(f.ctx, issue.ID)
	if err != nil || !found {
		f.t.Fatalf("read seeded issue %s: found=%v err=%v", issue.ID, found, err)
	}
	return got
}

func (f *workDecisionEnv) seedTask(issueID, ownerID, title string, mutate func(*shared.Task)) shared.Task {
	f.t.Helper()
	now := "2026-01-01T00:00:00Z"
	task := shared.Task{
		ID: id.New("tsk"), IssueID: issueID, Title: title, Description: "desc " + title,
		CompletionCriteria: "criteria " + title, Brief: "brief " + title,
		Status: shared.TaskInProgress, OwnerAgentID: ownerID, Branch: "feat/" + title, MRURL: "",
		DependsOn: "[]", CreatedAt: now, UpdatedAt: now,
	}
	if mutate != nil {
		mutate(&task)
	}
	if task.CreatedAt == "" {
		task.CreatedAt = now
	}
	if task.UpdatedAt == "" {
		task.UpdatedAt = now
	}
	if err := f.e.store.CreateTask(f.ctx, task); err != nil {
		f.t.Fatalf("seed task %s: %v", title, err)
	}
	got, found, err := f.e.store.GetTask(f.ctx, task.ID)
	if err != nil || !found {
		f.t.Fatalf("read seeded task %s: found=%v err=%v", task.ID, found, err)
	}
	return got
}

func workCallToolFull(t *testing.T, e *m7Env, agentID, tool string, args any) (map[string]any, *shared.Error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal %s args: %v", tool, err)
	}
	data, cerr := e.app.CallTool(e.ctx, agentID, tool, raw)
	if cerr != nil {
		se, ok := shared.AsError(cerr)
		if !ok {
			t.Fatalf("tool %s returned non-domain error: %v", tool, cerr)
		}
		return nil, se
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("encode %s result: %v", tool, err)
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("decode %s result: %v", tool, err)
	}
	if out["truncated"] == true {
		if dir, _ := out["tmpDir"].(string); dir != "" {
			if rawOut, rerr := os.ReadFile(filepath.Join(dir, "output.txt")); rerr == nil {
				var full map[string]any
				if json.Unmarshal(rawOut, &full) == nil {
					return full, nil
				}
			}
		}
	}
	return out, nil
}

func workSendRequest(t *testing.T, e *m7Env, agentID, roomID, kind string, fields map[string]any) map[string]any {
	t.Helper()
	part := map[string]any{"type": "request", "kind": kind, "body": kind + " body"}
	for k, v := range fields {
		part[k] = v
	}
	out, terr := workCallToolFull(t, e, agentID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{part}}},
	})
	if terr != nil {
		t.Fatalf("send %s request by %s in %s: %v", kind, agentID, roomID, terr)
	}
	return officeSentMessages(t, out)[0]
}

func workSendRequestParts(t *testing.T, e *m7Env, agentID, roomID string, parts []map[string]any) map[string]any {
	t.Helper()
	content := make([]any, 0, len(parts))
	for _, p := range parts {
		content = append(content, p)
	}
	out, terr := workCallToolFull(t, e, agentID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": content}},
	})
	if terr != nil {
		t.Fatalf("send request parts by %s in %s: %v", agentID, roomID, terr)
	}
	return officeSentMessages(t, out)[0]
}

func workReqPart(kind string, fields map[string]any) map[string]any {
	part := map[string]any{"type": "request", "kind": kind, "body": kind + " body"}
	for k, v := range fields {
		part[k] = v
	}
	return part
}

func workRequestView(t *testing.T, e *m7Env, reqID string) map[string]any {
	t.Helper()
	return t5RequestsOf(t, t5MessageMap(t, e, reqID))[0]
}

type workDecisionAuditRow struct {
	actorID, delegatedBy, detail, sourceRoomID, sourceMessageID string
}

func workDecisionAudits(t *testing.T, e *m7Env, action, target string) []workDecisionAuditRow {
	t.Helper()
	rows, err := e.db.Query(
		`SELECT actor_id, COALESCE(delegated_by, ''), detail, COALESCE(source_room_id, ''), COALESCE(source_message_id, '')
		   FROM audit_log WHERE action = ? AND target = ? ORDER BY id`, action, target)
	if err != nil {
		t.Fatalf("query audits %s/%s: %v", action, target, err)
	}
	defer func() { _ = rows.Close() }()
	var out []workDecisionAuditRow
	for rows.Next() {
		var row workDecisionAuditRow
		if err := rows.Scan(&row.actorID, &row.delegatedBy, &row.detail, &row.sourceRoomID, &row.sourceMessageID); err != nil {
			t.Fatalf("scan audit: %v", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit rows: %v", err)
	}
	return out
}

func workDecisionAuditCount(t *testing.T, e *m7Env, action, target string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND target = ?`, action, target).Scan(&n); err != nil {
		t.Fatalf("count audit %s/%s: %v", action, target, err)
	}
	return n
}

func workAuditDetail(t *testing.T, row workDecisionAuditRow) map[string]any {
	t.Helper()
	var detail map[string]any
	if err := json.Unmarshal([]byte(row.detail), &detail); err != nil {
		t.Fatalf("decode audit detail %q: %v", row.detail, err)
	}
	return detail
}

func workStoredTask(t *testing.T, e *m7Env, id string) shared.Task {
	t.Helper()
	task, found, err := e.store.GetTask(e.ctx, id)
	if err != nil || !found {
		t.Fatalf("get task %s: found=%v err=%v", id, found, err)
	}
	return task
}

func workStoredIssue(t *testing.T, e *m7Env, id string) shared.Issue {
	t.Helper()
	issue, found, err := e.store.GetIssue(e.ctx, id)
	if err != nil || !found {
		t.Fatalf("get issue %s: found=%v err=%v", id, found, err)
	}
	return issue
}

func TestWorkDecisionHandback(t *testing.T) {
	t.Run("approve marks task done and records result and audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue A", nil)
		task := f.seedTask(issue.ID, f.niuma, "task A", func(task *shared.Task) {
			task.UpdatedAt = "2026-01-01T00:00:00Z"
		})
		otherTask := f.seedTask(issue.ID, f.niuma, "task B", nil)
		issueBefore := workStoredIssue(t, f.e, issue.ID)

		req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": task.ID})
		reqID := messageID(t, req)
		stored, found, err := f.e.store.GetMessage(f.ctx, reqID)
		if err != nil || !found || len(stored.Content) != 1 || stored.Content[0].Request == nil ||
			stored.Content[0].Request.TaskID != task.ID {
			t.Fatalf("stored handback request content = %+v found=%v err=%v", stored.Content, found, err)
		}

		t5CatchUp(t, f.e, f.leader, f.office)
		dec, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "work-hb-approve")
		if terr != nil {
			t.Fatalf("leader approve handback: %v", terr)
		}
		decID := messageID(t, dec)

		after := workStoredTask(t, f.e, task.ID)
		if after.Status != shared.TaskDone || after.UpdatedAt == task.UpdatedAt {
			t.Fatalf("approved task = status %q updatedAt %q, want done and updated (> %q)", after.Status, after.UpdatedAt, task.UpdatedAt)
		}
		// Approval stamps the authoritative completion time (done_at).
		if after.DoneAt != after.UpdatedAt || after.DoneSource != "recorded" {
			t.Fatalf("approved task done_at = %q source %q, want %q recorded", after.DoneAt, after.DoneSource, after.UpdatedAt)
		}
		wantAfter := task
		wantAfter.Status = shared.TaskDone
		wantAfter.UpdatedAt = after.UpdatedAt
		wantAfter.DoneAt = after.DoneAt
		wantAfter.DoneSource = after.DoneSource
		if !reflect.DeepEqual(after, wantAfter) {
			t.Fatalf("task fields changed beyond status/updatedAt:\n got=%+v\nwant=%+v", after, wantAfter)
		}
		if got := workStoredTask(t, f.e, otherTask.ID); !reflect.DeepEqual(got, otherTask) {
			t.Fatalf("other task changed: got=%+v want=%+v", got, otherTask)
		}
		if got := workStoredIssue(t, f.e, issue.ID); !reflect.DeepEqual(got, issueBefore) {
			t.Fatalf("issue changed by handback: got=%+v want=%+v", got, issueBefore)
		}

		audits := workDecisionAudits(t, f.e, "task.complete", task.ID)
		if len(audits) != 1 {
			t.Fatalf("task.complete audits = %d, want 1", len(audits))
		}
		row := audits[0]
		if row.actorID != f.leader || row.delegatedBy != "" || row.sourceRoomID != f.office || row.sourceMessageID != decID {
			t.Fatalf("task.complete audit = %+v, want actor %s room %s source %s", row, f.leader, f.office, decID)
		}
		detail := workAuditDetail(t, row)
		if detail["issueId"] != issue.ID || detail["requestMessageId"] != reqID || detail["decisionMessageId"] != decID {
			t.Fatalf("task.complete audit detail = %v", detail)
		}
		if n := workDecisionAuditCount(t, f.e, "task.complete", otherTask.ID); n != 0 {
			t.Fatalf("other task.complete audits = %d, want 0", n)
		}

		view := workRequestView(t, f.e, reqID)
		result, _ := view["result"].(map[string]any)
		wantURL := "/projects/" + f.p1 + "/issues/" + issue.ID + fmt.Sprintf("#task-%d", task.Number)
		if view["status"] != shared.RequestStatusApproved || view["decisionMessageId"] != decID ||
			result["label"] != "task 已完成" || result["refId"] != task.ID || result["url"] != wantURL {
			t.Fatalf("handback request projection = %v, want result url %s", view, wantURL)
		}
		summaries := t5DecisionsOf(t, dec)
		if len(summaries) != 1 || summaries[0]["kind"] != shared.RequestKindHandback || summaries[0]["approve"] != true ||
			summaries[0]["request"] != reqID {
			t.Fatalf("handback decision projection = %v", summaries)
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, reqID)
		if err != nil || !found || rec.Status != shared.RequestStatusApproved || rec.Result.Label != "task 已完成" {
			t.Fatalf("stored request decision = %+v found=%v err=%v", rec, found, err)
		}
	})

	t.Run("legacy blocked task is accepted", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue blocked", nil)
		task := f.seedTask(issue.ID, f.niuma, "legacy blocked", func(task *shared.Task) {
			task.Status = shared.TaskBlocked
		})
		req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": task.ID})
		t5CatchUp(t, f.e, f.leader, f.office)
		if _, terr := t5SayDecision(t, f.e, f.leader, f.office, messageID(t, req), true, "", "", ""); terr != nil {
			t.Fatalf("approve legacy blocked handback: %v", terr)
		}
		if got := workStoredTask(t, f.e, task.ID); got.Status != shared.TaskDone {
			t.Fatalf("legacy blocked task status = %q, want done", got.Status)
		}
	})

	t.Run("reject keeps task in progress and records reason", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue reject", nil)
		task := f.seedTask(issue.ID, f.niuma, "task reject", nil)
		req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": task.ID})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.leader, f.office)
		if _, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, false, "请补充测试", "", ""); terr != nil {
			t.Fatalf("leader reject handback: %v", terr)
		}
		if got := workStoredTask(t, f.e, task.ID); !reflect.DeepEqual(got, task) {
			t.Fatalf("rejected task changed: got=%+v want=%+v", got, task)
		}
		if n := workDecisionAuditCount(t, f.e, "task.complete", task.ID); n != 0 {
			t.Fatalf("rejected handback task.complete audits = %d, want 0", n)
		}
		view := workRequestView(t, f.e, reqID)
		if view["status"] != shared.RequestStatusRejected || view["reason"] != "请补充测试" {
			t.Fatalf("rejected handback view = %v", view)
		}
		if _, has := view["result"]; has {
			t.Fatalf("rejected handback unexpectedly has result: %v", view)
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, reqID)
		if err != nil || !found || rec.Status != shared.RequestStatusRejected || rec.Approve || rec.Reason != "请补充测试" {
			t.Fatalf("rejected decision record = %+v found=%v err=%v", rec, found, err)
		}
	})

	t.Run("invalid approvals reject with readable errors and no side effects", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		other, _ := f.e.createNiuma(f.leader, "阿花")
		issue := f.seedIssue(f.p1, f.leader, "issue invalid", nil)
		cancelledIssue := f.seedIssue(f.p1, f.leader, "issue cancelled", func(i *shared.Issue) {
			i.Status = shared.IssueCancelled
		})
		archivedIssue := f.seedIssue(f.p1, f.leader, "issue archived", func(i *shared.Issue) {
			i.ArchivedAt = "2026-01-02T00:00:00Z"
		})
		otherTask := f.seedTask(issue.ID, other, "other task", nil)
		doneTask := f.seedTask(issue.ID, f.niuma, "done task", func(task *shared.Task) {
			task.Status = shared.TaskDone
		})
		cancelledTask := f.seedTask(issue.ID, f.niuma, "cancelled task", func(task *shared.Task) {
			task.Status = shared.TaskCancelled
		})
		backlogTask := f.seedTask(issue.ID, f.niuma, "backlog task", func(task *shared.Task) {
			task.Status = shared.TaskBacklog
		})
		cancelledIssueTask := f.seedTask(cancelledIssue.ID, f.niuma, "cancelled issue task", nil)
		archivedIssueTask := f.seedTask(archivedIssue.ID, f.niuma, "archived issue task", nil)

		cases := []struct {
			name     string
			fields   map[string]any
			task     shared.Task
			issue    shared.Issue
			wantCode string
		}{
			{"missing taskId", nil, shared.Task{}, shared.Issue{}, shared.CodeBadArg},
			{"unknown task", map[string]any{"taskId": "tsk_missing"}, shared.Task{}, shared.Issue{}, shared.CodeNotFound},
			{"task not owned by author", map[string]any{"taskId": otherTask.ID}, otherTask, issue, shared.CodeBadArg},
			{"task done", map[string]any{"taskId": doneTask.ID}, doneTask, issue, shared.CodeConflict},
			{"task cancelled", map[string]any{"taskId": cancelledTask.ID}, cancelledTask, issue, shared.CodeConflict},
			{"task backlog", map[string]any{"taskId": backlogTask.ID}, backlogTask, issue, shared.CodeConflict},
			{"issue cancelled", map[string]any{"taskId": cancelledIssueTask.ID}, cancelledIssueTask, cancelledIssue, shared.CodeConflict},
			{"issue archived", map[string]any{"taskId": archivedIssueTask.ID}, archivedIssueTask, archivedIssue, shared.CodeConflict},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Legacy stored request: send-time validation rejects these
				// targets separately; approval must still fail safely.
				req := workInsertRequestMessage(t, f.e, f.niuma, f.office, workReqPart(shared.RequestKindHandback, tc.fields))
				reqID := req.ID
				t5CatchUp(t, f.e, f.leader, f.office)
				beforeSeq := t5Latest(t, f.e, f.office)
				_, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "invalid-"+tc.name)
				if terr == nil || terr.Code != tc.wantCode || strings.TrimSpace(terr.Message) == "" {
					t.Fatalf("approve error = %v, want %s with readable message", terr, tc.wantCode)
				}
				if got := t5Latest(t, f.e, f.office); got != beforeSeq {
					t.Fatalf("failed approval stored a message: seq %d -> %d", beforeSeq, got)
				}
				if _, found, _ := f.e.store.GetRequestDecision(f.ctx, reqID); found {
					t.Fatalf("failed approval stored a decision record for %s", reqID)
				}
				if tc.task.ID != "" {
					if got := workStoredTask(t, f.e, tc.task.ID); !reflect.DeepEqual(got, tc.task) {
						t.Fatalf("failed approval changed task:\n got=%+v\nwant=%+v", got, tc.task)
					}
					if n := workDecisionAuditCount(t, f.e, "task.complete", tc.task.ID); n != 0 {
						t.Fatalf("failed approval wrote task.complete audit: %d", n)
					}
				}
				if tc.issue.ID != "" {
					if got := workStoredIssue(t, f.e, tc.issue.ID); !reflect.DeepEqual(got, tc.issue) {
						t.Fatalf("failed approval changed issue:\n got=%+v\nwant=%+v", got, tc.issue)
					}
				}
			})
		}
		// None of the invalid attempts may touch any fixture task/issue.
		for _, task := range []shared.Task{otherTask, doneTask, cancelledTask, backlogTask, cancelledIssueTask, archivedIssueTask} {
			if got := workStoredTask(t, f.e, task.ID); !reflect.DeepEqual(got, task) {
				t.Fatalf("task %s changed after invalid approvals: got=%+v want=%+v", task.ID, got, task)
			}
			if n := workDecisionAuditCount(t, f.e, "task.complete", task.ID); n != 0 {
				t.Fatalf("task %s has task.complete audit after invalid approvals", task.ID)
			}
		}
	})

	t.Run("repeat approval conflicts without side effects", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue repeat", nil)
		task := f.seedTask(issue.ID, f.niuma, "task repeat", nil)
		req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": task.ID})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.leader, f.office)
		first, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "repeat-first")
		if terr != nil {
			t.Fatalf("first approve: %v", terr)
		}
		firstID := messageID(t, first)
		done := workStoredTask(t, f.e, task.ID)
		beforeSeq := t5Latest(t, f.e, f.office)
		_, again := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "repeat-second")
		if again == nil || again.Code != shared.CodeConflict {
			t.Fatalf("second approve error = %v, want CONFLICT", again)
		}
		if got := t5Latest(t, f.e, f.office); got != beforeSeq {
			t.Fatalf("conflicting repeat stored a message: seq %d -> %d", beforeSeq, got)
		}
		if got := workStoredTask(t, f.e, task.ID); !reflect.DeepEqual(got, done) {
			t.Fatalf("repeat approval changed task: got=%+v want=%+v", got, done)
		}
		if audits := workDecisionAudits(t, f.e, "task.complete", task.ID); len(audits) != 1 {
			t.Fatalf("repeat approval task.complete audits = %d, want 1", len(audits))
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, reqID)
		if err != nil || !found || rec.DecisionMessageID != firstID || rec.Status != shared.RequestStatusApproved {
			t.Fatalf("repeat decision record = %+v found=%v err=%v, want first %s", rec, found, err, firstID)
		}
	})

	t.Run("concurrent leader and boss approval only one wins", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue race", nil)
		task := f.seedTask(issue.ID, f.niuma, "task race", nil)
		req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{"taskId": task.ID})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.leader, f.office)
		beforeSeq := t5Latest(t, f.e, f.office)

		args, _ := json.Marshal(map[string]any{
			"roomId": f.office,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				map[string]any{"type": "decision", "request": reqID, "approve": true},
			}}},
			"clientRequestId": "work-race-leader",
		})
		type outcome struct {
			who string
			err error
		}
		start := make(chan struct{})
		results := make(chan outcome, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.e.app.CallTool(context.Background(), f.leader, "room_say", args)
			results <- outcome{who: "leader", err: err}
		}()
		go func() {
			defer wg.Done()
			<-start
			_, err := f.e.app.BossSendMessage(context.Background(), f.office, shared.BossMessageInput{
				Kind:            shared.MessageText,
				Content:         shared.Content{shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true})},
				ClientRequestID: "work-race-boss",
			})
			results <- outcome{who: "boss", err: err}
		}()
		close(start)
		wg.Wait()
		close(results)

		winner, loser := "", ""
		var loserErr error
		for res := range results {
			if res.err == nil {
				if winner != "" {
					t.Fatalf("both approvals succeeded")
				}
				winner = res.who
			} else {
				if loser != "" {
					t.Fatalf("both approvals failed: %v / %v", loserErr, res.err)
				}
				loser = res.who
				loserErr = res.err
			}
		}
		if winner == "" || loser == "" {
			t.Fatalf("race winner=%q loser=%q", winner, loser)
		}
		se, ok := shared.AsError(loserErr)
		if !ok || se.Code != shared.CodeConflict {
			t.Fatalf("race loser %s error = %v, want CONFLICT", loser, loserErr)
		}
		if got := t5Latest(t, f.e, f.office); got != beforeSeq+1 {
			t.Fatalf("race latest seq = %d, want %d (one decision message)", got, beforeSeq+1)
		}
		if got := workStoredTask(t, f.e, task.ID); got.Status != shared.TaskDone {
			t.Fatalf("race task status = %q, want done", got.Status)
		}
		audits := workDecisionAudits(t, f.e, "task.complete", task.ID)
		if len(audits) != 1 {
			t.Fatalf("race task.complete audits = %d, want 1", len(audits))
		}
		wantActor := f.leader
		if winner == "boss" {
			wantActor = shared.BossMemberID
		}
		if audits[0].actorID != wantActor {
			t.Fatalf("race winner %s audit actor = %q, want %q", winner, audits[0].actorID, wantActor)
		}
	})
}

func TestWorkDecisionFinalRollup(t *testing.T) {
	t.Run("single issue approve marks accepted and records result and audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue single", nil)
		other := f.seedIssue(f.p1, f.leader, "issue untouched", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		dec, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "work-fr-single")
		if terr != nil {
			t.Fatalf("cos approve final_rollup: %v", terr)
		}
		decID := messageID(t, dec)
		after := workStoredIssue(t, f.e, issue.ID)
		if after.Status != shared.IssueAccepted || after.ClosedAt == "" || after.UpdatedAt == issue.UpdatedAt {
			t.Fatalf("approved issue = status %q closedAt %q updatedAt %q, want accepted/closed/updated", after.Status, after.ClosedAt, after.UpdatedAt)
		}
		wantAfter := issue
		wantAfter.Status = shared.IssueAccepted
		wantAfter.ClosedAt = after.ClosedAt
		wantAfter.UpdatedAt = after.UpdatedAt
		if !reflect.DeepEqual(after, wantAfter) {
			t.Fatalf("issue fields changed beyond completion:\n got=%+v\nwant=%+v", after, wantAfter)
		}
		if got := workStoredIssue(t, f.e, other.ID); !reflect.DeepEqual(got, other) {
			t.Fatalf("other issue changed: got=%+v want=%+v", got, other)
		}
		audits := workDecisionAudits(t, f.e, "issue.complete", issue.ID)
		if len(audits) != 1 {
			t.Fatalf("issue.complete audits = %d, want 1", len(audits))
		}
		row := audits[0]
		if row.actorID != f.cosID || row.delegatedBy != shared.BossMemberID || row.sourceRoomID != f.leaderRoom || row.sourceMessageID != decID {
			t.Fatalf("issue.complete audit = %+v, want actor %s delegated %s room %s source %s", row, f.cosID, shared.BossMemberID, f.leaderRoom, decID)
		}
		detail := workAuditDetail(t, row)
		if detail["requestMessageId"] != reqID || detail["decisionMessageId"] != decID || detail["result"] != "issue 已完成" {
			t.Fatalf("issue.complete audit detail = %v", detail)
		}
		if n := workDecisionAuditCount(t, f.e, "issue.complete", other.ID); n != 0 {
			t.Fatalf("other issue.complete audits = %d, want 0", n)
		}
		view := workRequestView(t, f.e, reqID)
		result, _ := view["result"].(map[string]any)
		wantURL := "/projects/" + f.p1 + "/issues/" + issue.ID
		if view["status"] != shared.RequestStatusApproved || view["decisionMessageId"] != decID ||
			result["label"] != "issue 已完成" || result["refId"] != issue.ID || result["url"] != wantURL {
			t.Fatalf("final_rollup request projection = %v, want result url %s", view, wantURL)
		}
		summaries := t5DecisionsOf(t, dec)
		if len(summaries) != 1 || summaries[0]["kind"] != shared.RequestKindFinalRollup || summaries[0]["approve"] != true {
			t.Fatalf("final_rollup decision projection = %v", summaries)
		}
	})

	t.Run("multiple deduped issues all complete with combined result", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		first := f.seedIssue(f.p1, f.leader, "issue first", nil)
		second := f.seedIssue(f.p1, f.leader, "issue second", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"issueIds": []string{second.ID, first.ID, second.ID},
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		dec, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "work-fr-multi")
		if terr != nil {
			t.Fatalf("cos approve multi final_rollup: %v", terr)
		}
		decID := messageID(t, dec)
		for _, issue := range []shared.Issue{first, second} {
			after := workStoredIssue(t, f.e, issue.ID)
			if after.Status != shared.IssueAccepted || after.ClosedAt == "" || after.UpdatedAt == issue.UpdatedAt {
				t.Fatalf("issue %s after multi approve = %+v, want accepted/closed/updated", issue.ID, after)
			}
			audits := workDecisionAudits(t, f.e, "issue.complete", issue.ID)
			if len(audits) != 1 {
				t.Fatalf("issue %s issue.complete audits = %d, want 1", issue.ID, len(audits))
			}
			detail := workAuditDetail(t, audits[0])
			if audits[0].actorID != f.cosID || detail["requestMessageId"] != reqID ||
				detail["decisionMessageId"] != decID || detail["result"] != "2 个 issue 已完成" {
				t.Fatalf("issue %s audit = %+v detail=%v", issue.ID, audits[0], detail)
			}
		}
		view := workRequestView(t, f.e, reqID)
		result, _ := view["result"].(map[string]any)
		if result["label"] != "2 个 issue 已完成" || result["refId"] != second.ID ||
			result["url"] != "/projects/"+f.p1+"/issues/"+second.ID {
			t.Fatalf("multi final_rollup result = %v, want first (deduped) issue %s", result, second.ID)
		}
	})

	t.Run("reject keeps issues open and records no completion audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue reject rollup", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, false, "还差一项", "", ""); terr != nil {
			t.Fatalf("cos reject final_rollup: %v", terr)
		}
		if got := workStoredIssue(t, f.e, issue.ID); !reflect.DeepEqual(got, issue) {
			t.Fatalf("rejected final_rollup changed issue: got=%+v want=%+v", got, issue)
		}
		if n := workDecisionAuditCount(t, f.e, "issue.complete", issue.ID); n != 0 {
			t.Fatalf("rejected final_rollup issue.complete audits = %d, want 0", n)
		}
		view := workRequestView(t, f.e, reqID)
		if view["status"] != shared.RequestStatusRejected || view["reason"] != "还差一项" {
			t.Fatalf("rejected final_rollup view = %v", view)
		}
		if _, has := view["result"]; has {
			t.Fatalf("rejected final_rollup unexpectedly has result: %v", view)
		}
	})

	t.Run("invalid approvals reject whole request with no partial effects", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		otherLeader, _ := f.e.createLeader("Leader B")
		p2 := f.seedProject("Project Two").ID
		valid := f.seedIssue(f.p1, f.leader, "valid", nil)
		p2Issue := f.seedIssue(p2, f.leader, "p2", nil)
		otherOwned := f.seedIssue(f.p1, otherLeader, "other owned", nil)
		cancelled := f.seedIssue(f.p1, f.leader, "cancelled", func(i *shared.Issue) {
			i.Status = shared.IssueCancelled
		})
		archived := f.seedIssue(f.p1, f.leader, "archived", func(i *shared.Issue) {
			i.ArchivedAt = "2026-01-02T00:00:00Z"
		})
		accepted := f.seedIssue(f.p1, f.leader, "accepted", func(i *shared.Issue) {
			i.Status = shared.IssueAccepted
			i.ClosedAt = "2026-01-02T00:00:00Z"
		})
		closed := f.seedIssue(f.p1, f.leader, "closed", func(i *shared.Issue) {
			i.Status = shared.IssueClosed
			i.ClosedAt = "2026-01-02T00:00:00Z"
		})
		tracked := []shared.Issue{valid, p2Issue, otherOwned, cancelled, archived, accepted, closed}

		cases := []struct {
			name     string
			issueIDs []string
			wantCode string
		}{
			{"missing issueIds", nil, shared.CodeBadArg},
			{"empty issueIds", []string{"", "  "}, shared.CodeBadArg},
			{"unknown issue", []string{valid.ID, "iss_missing"}, shared.CodeNotFound},
			{"cross project", []string{valid.ID, p2Issue.ID}, shared.CodeBadArg},
			{"not owned", []string{valid.ID, otherOwned.ID}, shared.CodeBadArg},
			{"cancelled issue", []string{valid.ID, cancelled.ID}, shared.CodeConflict},
			{"archived issue", []string{valid.ID, archived.ID}, shared.CodeConflict},
			{"accepted issue", []string{valid.ID, accepted.ID}, shared.CodeConflict},
			{"closed issue", []string{valid.ID, closed.ID}, shared.CodeConflict},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fields := map[string]any{}
				if tc.issueIDs != nil {
					fields["issueIds"] = tc.issueIDs
				}
				// Legacy stored request: send-time validation rejects these
				// targets separately; approval must still reject the whole
				// request with no partial effects.
				req := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, workReqPart(shared.RequestKindFinalRollup, fields))
				reqID := req.ID
				t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
				beforeSeq := t5Latest(t, f.e, f.leaderRoom)
				_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "invalid-fr-"+tc.name)
				if terr == nil || terr.Code != tc.wantCode || strings.TrimSpace(terr.Message) == "" {
					t.Fatalf("approve error = %v, want %s with readable message", terr, tc.wantCode)
				}
				if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
					t.Fatalf("failed final_rollup stored message: seq %d -> %d", beforeSeq, got)
				}
				if _, found, _ := f.e.store.GetRequestDecision(f.ctx, reqID); found {
					t.Fatalf("failed final_rollup stored a decision record")
				}
				for _, issue := range tracked {
					if got := workStoredIssue(t, f.e, issue.ID); !reflect.DeepEqual(got, issue) {
						t.Fatalf("issue %s changed after failed final_rollup: got=%+v want=%+v", issue.ID, got, issue)
					}
					if n := workDecisionAuditCount(t, f.e, "issue.complete", issue.ID); n != 0 {
						t.Fatalf("issue %s has issue.complete audit after failed final_rollup", issue.ID)
					}
				}
			})
		}
	})

	t.Run("repeat approval conflicts and only one audit survives", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue repeat rollup", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		first, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "fr-repeat-1")
		if terr != nil {
			t.Fatalf("first final_rollup approve: %v", terr)
		}
		done := workStoredIssue(t, f.e, issue.ID)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)
		_, again := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "fr-repeat-2")
		if again == nil || again.Code != shared.CodeConflict {
			t.Fatalf("second final_rollup approve = %v, want CONFLICT", again)
		}
		if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
			t.Fatalf("repeat final_rollup stored message: %d -> %d", beforeSeq, got)
		}
		if got := workStoredIssue(t, f.e, issue.ID); !reflect.DeepEqual(got, done) {
			t.Fatalf("repeat final_rollup changed issue: got=%+v want=%+v", got, done)
		}
		if audits := workDecisionAudits(t, f.e, "issue.complete", issue.ID); len(audits) != 1 {
			t.Fatalf("repeat final_rollup audits = %d, want 1", len(audits))
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, reqID)
		if err != nil || !found || rec.DecisionMessageID != messageID(t, first) {
			t.Fatalf("repeat final_rollup record = %+v found=%v err=%v", rec, found, err)
		}
	})

	t.Run("boss final_rollup approval audits as Boss", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue boss rollup", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}})
		reqID := messageID(t, req)
		dec, err := f.e.app.BossSendMessage(f.ctx, f.leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}), shared.TextPart("同意")},
		})
		if err != nil {
			t.Fatalf("boss final_rollup approve: %v", err)
		}
		if got := workStoredIssue(t, f.e, issue.ID); got.Status != shared.IssueAccepted || got.ClosedAt == "" {
			t.Fatalf("boss approved issue = %+v, want accepted with closedAt", got)
		}
		audits := workDecisionAudits(t, f.e, "issue.complete", issue.ID)
		if len(audits) != 1 || audits[0].actorID != shared.BossMemberID || audits[0].sourceMessageID != dec.ID {
			t.Fatalf("boss issue.complete audit = %+v, want actor Boss source %s", audits, dec.ID)
		}
		view := workRequestView(t, f.e, reqID)
		result, _ := view["result"].(map[string]any)
		if view["status"] != shared.RequestStatusApproved || result["label"] != "issue 已完成" {
			t.Fatalf("boss final_rollup request view = %v", view)
		}
	})
}

func workIssueCount(t *testing.T, e *m7Env, projectID string) int {
	t.Helper()
	issues, err := e.store.ListIssues(e.ctx, projectID)
	if err != nil {
		t.Fatalf("list issues %s: %v", projectID, err)
	}
	return len(issues)
}

func workIssueCreateAuditCount(t *testing.T, e *m7Env) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'issue.create'`).Scan(&n); err != nil {
		t.Fatalf("count issue.create audits: %v", err)
	}
	return n
}

func workFindIssue(t *testing.T, e *m7Env, projectID, issueID string) shared.Issue {
	t.Helper()
	issues, err := e.store.ListIssues(e.ctx, projectID)
	if err != nil {
		t.Fatalf("list issues %s: %v", projectID, err)
	}
	for _, issue := range issues {
		if issue.ID == issueID {
			return issue
		}
	}
	t.Fatalf("issue %s not found in project %s", issueID, projectID)
	return shared.Issue{}
}

func TestWorkDecisionProposal(t *testing.T) {
	t.Run("approve creates draft issue with merged goal and audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		existing := f.seedIssue(f.p1, f.leader, "existing issue", nil)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId":     f.p1,
			"title":         "  新增报表导出  ",
			"background":    "  用户需要导出月度报表  ",
			"desiredResult": "  支持 CSV 导出  ",
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		dec, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "work-prop-approve")
		if terr != nil {
			t.Fatalf("cos approve proposal: %v", terr)
		}
		decID := messageID(t, dec)

		issues, err := f.e.store.ListIssues(f.ctx, f.p1)
		if err != nil {
			t.Fatalf("list issues: %v", err)
		}
		if len(issues) != 2 {
			t.Fatalf("project issues = %d, want 2 (existing + proposal): %+v", len(issues), issues)
		}
		var created shared.Issue
		for _, issue := range issues {
			if issue.ID != existing.ID {
				created = issue
			}
		}
		if created.ID == "" || !strings.HasPrefix(created.ID, "iss_") {
			t.Fatalf("created issue id = %q, want iss_ prefix", created.ID)
		}
		if created.ProjectID != f.p1 || created.Number != existing.Number+1 || created.Title != "新增报表导出" ||
			created.Status != shared.IssueDraft || created.Priority != shared.IssuePriorityMedium ||
			created.OwnerAgentID != "" || created.Frame != "" || created.Track != "" ||
			created.WaitingOnIssueID != "" || created.AcceptanceRound != 0 || created.ClosedAt != "" || created.ArchivedAt != "" ||
			created.CreatedAt == "" || created.UpdatedAt == "" {
			t.Fatalf("created proposal issue = %+v", created)
		}
		if !strings.Contains(created.Goal, "用户需要导出月度报表") || !strings.Contains(created.Goal, "支持 CSV 导出") ||
			!strings.Contains(created.Goal, "背景") || !strings.Contains(created.Goal, "想要的结果") ||
			!strings.Contains(created.Goal, "\n\n") {
			t.Fatalf("proposal Goal = %q, want background + desired result in clear sections", created.Goal)
		}
		if got := workFindIssue(t, f.e, f.p1, existing.ID); !reflect.DeepEqual(got, existing) {
			t.Fatalf("existing issue changed by proposal: got=%+v want=%+v", got, existing)
		}

		audits := workDecisionAudits(t, f.e, "issue.create", created.ID)
		if len(audits) != 1 {
			t.Fatalf("issue.create audits = %d, want 1", len(audits))
		}
		row := audits[0]
		if row.actorID != f.cosID || row.delegatedBy != shared.BossMemberID || row.sourceRoomID != f.leaderRoom || row.sourceMessageID != decID {
			t.Fatalf("issue.create audit = %+v, want actor %s delegated %s room %s source %s", row, f.cosID, shared.BossMemberID, f.leaderRoom, decID)
		}
		detail := workAuditDetail(t, row)
		if detail["source"] != "proposal" || detail["requestMessageId"] != reqID ||
			detail["decisionMessageId"] != decID || detail["projectId"] != f.p1 {
			t.Fatalf("issue.create audit detail = %v", detail)
		}

		view := workRequestView(t, f.e, reqID)
		result, _ := view["result"].(map[string]any)
		wantLabel := fmt.Sprintf("已新建 issue #%d", created.Number)
		wantURL := "/projects/" + f.p1 + "/issues/" + created.ID
		if view["status"] != shared.RequestStatusApproved || view["decisionMessageId"] != decID ||
			result["label"] != wantLabel || result["refId"] != created.ID || result["url"] != wantURL {
			t.Fatalf("proposal request projection = %v, want label %q url %q", view, wantLabel, wantURL)
		}
		summaries := t5DecisionsOf(t, dec)
		if len(summaries) != 1 || summaries[0]["kind"] != shared.RequestKindProposal || summaries[0]["approve"] != true {
			t.Fatalf("proposal decision projection = %v", summaries)
		}
	})

	t.Run("project is inferred from leader most recently updated owned issue", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		p2 := f.seedProject("Project Two").ID
		otherLeader, _ := f.e.createLeader("Leader B")
		oldP1 := f.seedIssue(f.p1, f.leader, "leader old p1", func(i *shared.Issue) {
			i.UpdatedAt = "2026-01-01T01:00:00Z"
		})
		p2Issue := f.seedIssue(p2, f.leader, "leader newer p2", func(i *shared.Issue) {
			i.UpdatedAt = "2026-02-01T00:00:00Z"
		})
		// Another leader's even newer issue must not influence the inference.
		f.seedIssue(f.p1, otherLeader, "other leader p1", func(i *shared.Issue) {
			i.UpdatedAt = "2026-03-01T00:00:00Z"
		})
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"title": "自动归项目", "background": "b", "desiredResult": "d",
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "work-prop-infer"); terr != nil {
			t.Fatalf("approve inferred proposal: %v", terr)
		}
		view := workRequestView(t, f.e, reqID)
		result, _ := view["result"].(map[string]any)
		refID, _ := result["refId"].(string)
		if refID == "" || result["url"] != "/projects/"+p2+"/issues/"+refID ||
			result["label"] != fmt.Sprintf("已新建 issue #%d", p2Issue.Number+1) {
			t.Fatalf("inferred proposal result = %v, want project %s", result, p2)
		}
		created := workFindIssue(t, f.e, p2, refID)
		if created.ProjectID != p2 || created.Number != p2Issue.Number+1 {
			t.Fatalf("inferred proposal issue = %+v, want project %s number %d", created, p2, p2Issue.Number+1)
		}
		if got := workIssueCount(t, f.e, f.p1); got != 2 {
			t.Fatalf("p1 issue count = %d, want unchanged 2 (oldP1 + other leader)", got)
		}
		_ = oldP1
		if audits := workDecisionAudits(t, f.e, "issue.create", refID); len(audits) != 1 ||
			workAuditDetail(t, audits[0])["projectId"] != p2 {
			t.Fatalf("inferred proposal issue.create audit = %+v", audits)
		}
	})

	t.Run("reject creates no issue", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f.p1, "title": "不建", "background": "b", "desiredResult": "d",
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, false, "已有重复", "", ""); terr != nil {
			t.Fatalf("cos reject proposal: %v", terr)
		}
		if got := workIssueCount(t, f.e, f.p1); got != 0 {
			t.Fatalf("rejected proposal created %d issues", got)
		}
		if n := workIssueCreateAuditCount(t, f.e); n != 0 {
			t.Fatalf("rejected proposal issue.create audits = %d, want 0", n)
		}
		view := workRequestView(t, f.e, reqID)
		if view["status"] != shared.RequestStatusRejected || view["reason"] != "已有重复" {
			t.Fatalf("rejected proposal view = %v", view)
		}
		if _, has := view["result"]; has {
			t.Fatalf("rejected proposal unexpectedly has result: %v", view)
		}
	})

	t.Run("invalid proposals fail with no issue created", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		longTitle := strings.Repeat("t", work.TitleMaxLen+1)
		longText := strings.Repeat("b", work.DescriptionMaxLen)
		cases := []struct {
			name     string
			fields   map[string]any
			wantCode string
		}{
			{"missing title", map[string]any{"projectId": f.p1, "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
			{"missing background", map[string]any{"projectId": f.p1, "title": "t", "desiredResult": "d"}, shared.CodeBadArg},
			{"missing desiredResult", map[string]any{"projectId": f.p1, "title": "t", "background": "b"}, shared.CodeBadArg},
			{"blank title", map[string]any{"projectId": f.p1, "title": "  ", "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
			{"blank background", map[string]any{"projectId": f.p1, "title": "t", "background": "  ", "desiredResult": "d"}, shared.CodeBadArg},
			{"blank desiredResult", map[string]any{"projectId": f.p1, "title": "t", "background": "b", "desiredResult": "\n"}, shared.CodeBadArg},
			{"title too long", map[string]any{"projectId": f.p1, "title": longTitle, "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
			{"merged text too long", map[string]any{"projectId": f.p1, "title": "t", "background": longText, "desiredResult": "d"}, shared.CodeBadArg},
			{"project not found", map[string]any{"projectId": "prj_missing", "title": "t", "background": "b", "desiredResult": "d"}, shared.CodeNotFound},
			{"no project and no owned issue to infer", map[string]any{"title": "t", "background": "b", "desiredResult": "d"}, shared.CodeBadArg},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Legacy stored request: send-time validation rejects these
				// proposals separately; approval must still fail safely.
				req := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom, workReqPart(shared.RequestKindProposal, tc.fields))
				reqID := req.ID
				t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
				beforeSeq := t5Latest(t, f.e, f.leaderRoom)
				_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "invalid-prop-"+tc.name)
				if terr == nil || terr.Code != tc.wantCode || strings.TrimSpace(terr.Message) == "" {
					t.Fatalf("approve error = %v, want %s with readable message", terr, tc.wantCode)
				}
				if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
					t.Fatalf("failed proposal stored message: seq %d -> %d", beforeSeq, got)
				}
				if _, found, _ := f.e.store.GetRequestDecision(f.ctx, reqID); found {
					t.Fatalf("failed proposal stored a decision record")
				}
				if got := workIssueCount(t, f.e, f.p1); got != 0 {
					t.Fatalf("failed proposal created %d issues in p1", got)
				}
				if n := workIssueCreateAuditCount(t, f.e); n != 0 {
					t.Fatalf("failed proposal issue.create audits = %d, want 0", n)
				}
			})
		}
	})

	t.Run("two projects get their own proposal issues and numbers", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		p2 := f.seedProject("Project Two").ID
		f.seedIssue(f.p1, f.leader, "p1 existing", nil)
		// p2 has no issue, so its proposal number starts at 1.
		req1 := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f.p1, "title": "p1 proposal", "background": "b1", "desiredResult": "d1",
		})
		req1ID := messageID(t, req1)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, req1ID, true, "", "", "prop-two-p1"); terr != nil {
			t.Fatalf("approve p1 proposal: %v", terr)
		}
		res1 := workRequestView(t, f.e, req1ID)["result"].(map[string]any)
		created1 := workFindIssue(t, f.e, f.p1, res1["refId"].(string))
		if created1.ProjectID != f.p1 || created1.Number != 2 || res1["label"] != "已新建 issue #2" ||
			res1["url"] != "/projects/"+f.p1+"/issues/"+created1.ID {
			t.Fatalf("p1 proposal result/issue = %v / %+v", res1, created1)
		}

		t5CatchUp(t, f.e, f.leader, f.leaderRoom)
		req2 := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": p2, "title": "p2 proposal", "background": "b2", "desiredResult": "d2",
		})
		req2ID := messageID(t, req2)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, req2ID, true, "", "", "prop-two-p2"); terr != nil {
			t.Fatalf("approve p2 proposal: %v", terr)
		}
		res2 := workRequestView(t, f.e, req2ID)["result"].(map[string]any)
		created2 := workFindIssue(t, f.e, p2, res2["refId"].(string))
		if created2.ProjectID != p2 || created2.Number != 1 || res2["label"] != "已新建 issue #1" ||
			res2["url"] != "/projects/"+p2+"/issues/"+created2.ID {
			t.Fatalf("p2 proposal result/issue = %v / %+v", res2, created2)
		}
		if got := workIssueCount(t, f.e, f.p1); got != 2 {
			t.Fatalf("p1 issue count = %d, want 2", got)
		}
		if got := workIssueCount(t, f.e, p2); got != 1 {
			t.Fatalf("p2 issue count = %d, want 1", got)
		}
	})

	t.Run("repeat approval conflicts and creates only one issue", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f.p1, "title": "重复批准", "background": "b", "desiredResult": "d",
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		first, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "prop-repeat-1")
		if terr != nil {
			t.Fatalf("first proposal approve: %v", terr)
		}
		refID := workRequestView(t, f.e, reqID)["result"].(map[string]any)["refId"].(string)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)
		_, again := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "prop-repeat-2")
		if again == nil || again.Code != shared.CodeConflict {
			t.Fatalf("second proposal approve = %v, want CONFLICT", again)
		}
		if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
			t.Fatalf("repeat proposal stored message: %d -> %d", beforeSeq, got)
		}
		if got := workIssueCount(t, f.e, f.p1); got != 1 {
			t.Fatalf("repeat proposal issue count = %d, want 1", got)
		}
		if got := workIssueCreateAuditCount(t, f.e); got != 1 {
			t.Fatalf("repeat proposal issue.create audits = %d, want 1", got)
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, reqID)
		if err != nil || !found || rec.DecisionMessageID != messageID(t, first) {
			t.Fatalf("repeat proposal decision = %+v found=%v err=%v", rec, found, err)
		}
		audits := workDecisionAudits(t, f.e, "issue.create", refID)
		if len(audits) != 1 {
			t.Fatalf("repeat proposal issue.create target audits = %d, want 1", len(audits))
		}
	})

	t.Run("concurrent proposal approvals create only one issue", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		req := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"projectId": f.p1, "title": "并发提案", "background": "b", "desiredResult": "d",
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)

		args, _ := json.Marshal(map[string]any{
			"roomId": f.leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				map[string]any{"type": "decision", "request": reqID, "approve": true},
			}}},
			"clientRequestId": "prop-race-cos",
		})
		type outcome struct {
			who string
			err error
		}
		start := make(chan struct{})
		results := make(chan outcome, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.e.app.CallTool(context.Background(), f.cosID, "room_say", args)
			results <- outcome{who: "cos", err: err}
		}()
		go func() {
			defer wg.Done()
			<-start
			_, err := f.e.app.BossSendMessage(context.Background(), f.leaderRoom, shared.BossMessageInput{
				Kind:            shared.MessageText,
				Content:         shared.Content{shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true})},
				ClientRequestID: "prop-race-boss",
			})
			results <- outcome{who: "boss", err: err}
		}()
		close(start)
		wg.Wait()
		close(results)

		winner, loser := "", ""
		var loserErr error
		for res := range results {
			if res.err == nil {
				if winner != "" {
					t.Fatalf("both proposal approvals succeeded")
				}
				winner = res.who
			} else {
				if loser != "" {
					t.Fatalf("both proposal approvals failed: %v / %v", loserErr, res.err)
				}
				loser = res.who
				loserErr = res.err
			}
		}
		if winner == "" || loser == "" {
			t.Fatalf("proposal race winner=%q loser=%q", winner, loser)
		}
		se, ok := shared.AsError(loserErr)
		if !ok || se.Code != shared.CodeConflict {
			t.Fatalf("proposal race loser %s error = %v, want CONFLICT", loser, loserErr)
		}
		if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq+1 {
			t.Fatalf("proposal race latest seq = %d, want %d", got, beforeSeq+1)
		}
		if got := workIssueCount(t, f.e, f.p1); got != 1 {
			t.Fatalf("proposal race issue count = %d, want 1", got)
		}
		if got := workIssueCreateAuditCount(t, f.e); got != 1 {
			t.Fatalf("proposal race issue.create audits = %d, want 1", got)
		}
		view := workRequestView(t, f.e, reqID)
		if view["status"] != shared.RequestStatusApproved {
			t.Fatalf("proposal race request view = %v", view)
		}
		result, _ := view["result"].(map[string]any)
		refID, _ := result["refId"].(string)
		if refID == "" {
			t.Fatalf("proposal race result missing refId: %v", result)
		}
		audits := workDecisionAudits(t, f.e, "issue.create", refID)
		if len(audits) != 1 {
			t.Fatalf("proposal race issue.create target audits = %d, want 1", len(audits))
		}
		wantActor := f.cosID
		if winner == "boss" {
			wantActor = shared.BossMemberID
		}
		if audits[0].actorID != wantActor {
			t.Fatalf("proposal race winner %s audit actor = %q, want %q", winner, audits[0].actorID, wantActor)
		}
	})
}

func TestWorkDecisionRollbackAfterWrites(t *testing.T) {
	t.Run("handback second request part failure rolls back task write and audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue rollback handback", nil)
		task := f.seedTask(issue.ID, f.niuma, "task rollback handback", nil)
		req := workSendRequestParts(t, f.e, f.niuma, f.office, []map[string]any{
			workReqPart(shared.RequestKindHandback, map[string]any{"taskId": task.ID}),
			workReqPart(shared.RequestKindHandback, map[string]any{"taskId": task.ID}),
		})
		reqID := messageID(t, req)
		t5CatchUp(t, f.e, f.leader, f.office)
		beforeSeq := t5Latest(t, f.e, f.office)
		_, terr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "rollback-hb")
		if terr == nil || terr.Code != shared.CodeConflict {
			t.Fatalf("double handback approval error = %v, want CONFLICT from the second handler", terr)
		}
		if got := workStoredTask(t, f.e, task.ID); !reflect.DeepEqual(got, task) {
			t.Fatalf("handback rollback left task changed: got=%+v want=%+v", got, task)
		}
		if got := t5Latest(t, f.e, f.office); got != beforeSeq {
			t.Fatalf("handback rollback left decision message: seq %d -> %d", beforeSeq, got)
		}
		if _, found, _ := f.e.store.GetRequestDecision(f.ctx, reqID); found {
			t.Fatalf("handback rollback left request decision record")
		}
		if n := workDecisionAuditCount(t, f.e, "task.complete", task.ID); n != 0 {
			t.Fatalf("handback rollback left task.complete audits = %d", n)
		}
		if view := workRequestView(t, f.e, reqID); view["status"] != shared.RequestStatusPending {
			t.Fatalf("handback request projection after rollback = %v, want pending", view)
		}
	})

	t.Run("final rollup second request part failure rolls back issue write and audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		issue := f.seedIssue(f.p1, f.leader, "issue rollback rollup", nil)
		// Overlapping final_rollup parts are rejected at send time; a legacy
		// stored message still exercises the approval-time transaction rollback.
		req := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom,
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}}),
			workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issue.ID}}),
		)
		reqID := req.ID
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)
		_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "rollback-fr")
		if terr == nil || terr.Code != shared.CodeConflict {
			t.Fatalf("double final_rollup approval error = %v, want CONFLICT from the second handler", terr)
		}
		if got := workStoredIssue(t, f.e, issue.ID); !reflect.DeepEqual(got, issue) {
			t.Fatalf("final_rollup rollback left issue changed: got=%+v want=%+v", got, issue)
		}
		if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
			t.Fatalf("final_rollup rollback left decision message: seq %d -> %d", beforeSeq, got)
		}
		if _, found, _ := f.e.store.GetRequestDecision(f.ctx, reqID); found {
			t.Fatalf("final_rollup rollback left request decision record")
		}
		if n := workDecisionAuditCount(t, f.e, "issue.complete", issue.ID); n != 0 {
			t.Fatalf("final_rollup rollback left issue.complete audits = %d", n)
		}
	})

	t.Run("proposal second request part failure rolls back issue creation and audit", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		// A proposal missing desiredResult is rejected at send time; a legacy
		// stored message still exercises the approval-time transaction rollback.
		req := workInsertRequestMessage(t, f.e, f.leader, f.leaderRoom,
			workReqPart(shared.RequestKindProposal, map[string]any{
				"projectId": f.p1, "title": "rollback proposal", "background": "b", "desiredResult": "d",
			}),
			workReqPart(shared.RequestKindProposal, map[string]any{
				"projectId": f.p1, "title": "missing desired result", "background": "b",
			}),
		)
		reqID := req.ID
		t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)
		_, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqID, true, "", "", "rollback-prop")
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("double proposal approval error = %v, want BAD_ARG from the second handler", terr)
		}
		if got := workIssueCount(t, f.e, f.p1); got != 0 {
			t.Fatalf("proposal rollback left %d created issues", got)
		}
		if n := workIssueCreateAuditCount(t, f.e); n != 0 {
			t.Fatalf("proposal rollback left issue.create audits = %d", n)
		}
		if got := t5Latest(t, f.e, f.leaderRoom); got != beforeSeq {
			t.Fatalf("proposal rollback left decision message: seq %d -> %d", beforeSeq, got)
		}
		if _, found, _ := f.e.store.GetRequestDecision(f.ctx, reqID); found {
			t.Fatalf("proposal rollback left request decision record")
		}
	})
}

func TestWorkDecisionRequestContentAndBlockingCopy(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "issue content", nil)
	task := f.seedTask(issue.ID, f.niuma, "task content", nil)
	req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"taskId":        task.ID,
		"issueIds":      []string{issue.ID},
		"projectId":     f.p1,
		"title":         "content title",
		"background":    "content background",
		"desiredResult": "content desired result",
	})
	reqID := messageID(t, req)
	stored, found, err := f.e.store.GetMessage(f.ctx, reqID)
	if err != nil || !found || len(stored.Content) != 1 || stored.Content[0].Request == nil {
		t.Fatalf("stored request content = %+v found=%v err=%v", stored.Content, found, err)
	}
	got := *stored.Content[0].Request
	if got.Kind != shared.RequestKindHandback || got.TaskID != task.ID || len(got.IssueIDs) != 1 || got.IssueIDs[0] != issue.ID ||
		got.ProjectID != f.p1 || got.Title != "content title" || got.Background != "content background" ||
		got.DesiredResult != "content desired result" || got.Body != "handback body" {
		t.Fatalf("stored request content = %+v", got)
	}

	// Leader has not read the request yet: a room_say is rejected with
	// NOT_CAUGHT_UP, and its blocking request projection must retain the new
	// target/payload fields.
	_, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
		"roomId":   f.office,
		"messages": []map[string]any{{"kind": "text", "content": []any{"probe"}}},
	})
	if terr == nil || terr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("leader room_say before reading = %v, want NOT_CAUGHT_UP", terr)
	}
	details := t5ErrorDetailsFor(t, terr)
	blockers, _ := details["messages"].([]any)
	var foundReq map[string]any
	for _, item := range blockers {
		m, _ := item.(map[string]any)
		if m["id"] != reqID {
			continue
		}
		reqs, _ := m["requests"].([]any)
		if len(reqs) == 1 {
			foundReq, _ = reqs[0].(map[string]any)
		}
	}
	if foundReq == nil || foundReq["taskId"] != task.ID || foundReq["projectId"] != f.p1 ||
		foundReq["title"] != "content title" || foundReq["background"] != "content background" ||
		foundReq["desiredResult"] != "content desired result" {
		t.Fatalf("blocking request detail = %v, want new target/payload fields", foundReq)
	}
	issueIDs, _ := foundReq["issueIds"].([]any)
	if len(issueIDs) != 1 || issueIDs[0] != issue.ID {
		t.Fatalf("blocking request issueIds = %v, want [%s]", foundReq["issueIds"], issue.ID)
	}
}

// TestWorkDecisionRegistrationByNew proves app.New itself registers the real
// work callbacks through another existing App constructor (newAppEnv): no test
// re-registration is done here.
func TestWorkDecisionRegistrationByNew(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leader, _, _ := env.createLeader("Leader")
	niuma, _, office := env.spawnWorker(leader, map[string]any{"name": "阿牛"})
	now := nowString()
	project := shared.Project{ID: id.New("prj"), Name: "New registration", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if err := env.store.CreateProject(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}
	issue := shared.Issue{
		ID: id.New("iss"), ProjectID: project.ID, Title: "issue", Goal: "goal",
		OwnerAgentID: leader, Priority: shared.IssuePriorityMedium, Status: shared.IssueOpen,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := env.store.CreateIssue(ctx, issue); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	task := shared.Task{
		ID: id.New("tsk"), IssueID: issue.ID, Title: "task", Status: shared.TaskInProgress,
		OwnerAgentID: niuma, DependsOn: "[]", CreatedAt: now, UpdatedAt: now,
	}
	if err := env.store.CreateTask(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}

	requestData, terr := env.callTool(niuma, "room_say", map[string]any{
		"roomId": office,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			map[string]any{"type": "request", "kind": shared.RequestKindHandback, "body": "done", "taskId": task.ID},
		}}},
	})
	if terr != nil {
		t.Fatalf("send handback: %v", terr)
	}
	reqID := messageID(t, officeSentMessages(t, requestData.(map[string]any))[0])
	if _, terr := env.callTool(leader, "room_read", map[string]any{"roomId": office}); terr != nil {
		t.Fatalf("leader room_read: %v", terr)
	}
	decData, terr := env.callTool(leader, "room_say", map[string]any{
		"roomId": office,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			map[string]any{"type": "decision", "request": reqID, "approve": true},
		}}},
	})
	if terr != nil {
		t.Fatalf("leader approve handback: %v", terr)
	}
	_ = decData
	stored, found, err := env.store.GetTask(ctx, task.ID)
	if err != nil || !found || stored.Status != shared.TaskDone {
		t.Fatalf("task after app.New-registered handback = %+v found=%v err=%v, want done", stored, found, err)
	}
}
