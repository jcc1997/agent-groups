package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func hubIssueWorkNotice(t *testing.T, env *testEnv, agentID, needle string) map[string]any {
	t.Helper()
	notices, err := env.store.ListNotices(context.Background(), agentID, "", 200)
	if err != nil {
		t.Fatalf("list notices %s: %v", agentID, err)
	}
	for _, n := range notices {
		if n.Kind != "work.changed" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(n.Payload, &payload); err != nil {
			t.Fatalf("decode notice: %v", err)
		}
		if msg, _ := payload["message"].(string); strings.Contains(msg, needle) {
			return payload
		}
	}
	return nil
}

func hubIssueNoticeCount(t *testing.T, env *testEnv, agentID string) int {
	t.Helper()
	notices, err := env.store.ListNotices(context.Background(), agentID, "", 200)
	if err != nil {
		t.Fatalf("list notices %s: %v", agentID, err)
	}
	n := 0
	for _, notice := range notices {
		if notice.Kind == "work.changed" {
			n++
		}
	}
	return n
}

func TestIssueT2HTTPCreatePatchChangesAndNotices(t *testing.T) {
	env := newTestEnv(t)
	leaderA, tokenA, _ := env.createLeader("Leader A", "fake", "")
	leaderB, tokenB, _ := env.createLeader("Leader B", "fake", "")

	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	cosData := dataOf(t, body)
	cosID := cosData["agent"].(map[string]any)["id"].(string)
	cosToken := cosData["token"].(string)

	projData, errPayload := env.createProjectAsBoss(map[string]any{
		"name": "HTTP 项目", "description": "原描述", "repoUrl": "https://example.invalid/http.git", "defaultBranch": "main",
	})
	if errPayload != nil {
		t.Fatalf("create project: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	playbook := "# Playbook\n\n## Track\n- 研发：负责开发\n- QA: 负责测试\n- 名称：负责什么\n\n## Frame\nframe\n"
	status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/playbook", env.boss, map[string]any{"content": playbook})
	if status != http.StatusOK {
		t.Fatalf("put playbook = %d %v", status, body)
	}

	// Auth on new endpoints.
	for _, tc := range []struct {
		method, path string
		body         any
		token        string
		want         int
	}{
		{http.MethodPost, "/api/v1/projects/" + projectID + "/issues", map[string]any{"title": "x"}, "", http.StatusUnauthorized},
		{http.MethodPatch, "/api/v1/issues/iss_x", map[string]any{"title": "x"}, "", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/issues/iss_x/changes", nil, "", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/issues/iss_x/changes", nil, tokenA, http.StatusForbidden},
	} {
		if got, resp := env.do(tc.method, tc.path, tc.token, tc.body); got != tc.want {
			t.Fatalf("%s %s auth = %d (%v), want %d", tc.method, tc.path, got, resp, tc.want)
		}
	}

	// Boss create: defaults, validation, audit, notices, SSE.
	beforeEvent := env.app.Bus().LastID()
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{
		"title": "HTTP issue", "goal": "背景", "frame": "Frame", "track": "研发", "priority": "high", "ownerAgentId": leaderA,
	})
	if status != http.StatusOK {
		t.Fatalf("POST issue = %d %v", status, body)
	}
	issue1 := dataOf(t, body)["issue"].(map[string]any)
	issue1ID := issue1["id"].(string)
	if issue1["number"].(float64) != 1 || issue1["status"] != shared.IssueDraft || issue1["priority"] != "high" ||
		issue1["track"] != "研发" || issue1["frame"] != "Frame" || issue1["ownerAgentId"] != leaderA ||
		issue1["taskTotal"].(float64) != 0 || issue1["taskDone"].(float64) != 0 {
		t.Fatalf("created issue = %v", issue1)
	}
	if _, has := issue1["acceptance"]; has {
		t.Fatalf("HTTP create displayed legacy acceptance: %v", issue1)
	}
	var auditActor, auditDetail string
	if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE target = ? AND action = 'issue.create' ORDER BY id DESC LIMIT 1`, issue1ID).Scan(&auditActor, &auditDetail); err != nil {
		t.Fatalf("read issue.create audit: %v", err)
	}
	if auditActor != shared.BossMemberID || !strings.Contains(auditDetail, projectID) || !strings.Contains(auditDetail, `"number":1`) ||
		!strings.Contains(auditDetail, `"priority":"high"`) || !strings.Contains(auditDetail, `"track":"研发"`) ||
		!strings.Contains(auditDetail, `"ownerAgentId":"`+leaderA+`"`) {
		t.Fatalf("issue.create audit actor=%s detail=%s", auditActor, auditDetail)
	}
	if n := hubIssueWorkNotice(t, env, cosID, "Boss 创建了 issue #1『HTTP issue』"); n == nil || n["projectId"] != projectID || n["issueId"] != issue1ID {
		t.Fatalf("CoS create notice = %v", n)
	}
	if n := hubIssueWorkNotice(t, env, leaderA, "CoS 把 issue #1『HTTP issue』交给你负责"); n == nil || n["issueId"] != issue1ID {
		t.Fatalf("leader create notice = %v", n)
	}
	replay, _, cancel := env.app.Bus().Subscribe(beforeEvent, 64)
	cancel()
	foundCreateEvent := false
	for _, ev := range replay {
		if ev.Type != "issue.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) == nil && payload["issueId"] == issue1ID && payload["projectId"] == projectID && payload["action"] == "create" {
			foundCreateEvent = true
		}
	}
	if !foundCreateEvent {
		t.Fatalf("HTTP issue create did not publish issue.updated")
	}

	// Invalid HTTP creates write nothing / return proper statuses.
	if status, body := env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{"title": "bad", "track": "运营"}); status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != shared.CodeBadArg {
		t.Fatalf("invalid track create = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{"title": "bad", "priority": "urgent"}); status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != shared.CodeBadArg {
		t.Fatalf("invalid priority create = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{"title": "done", "status": shared.IssueAccepted}); status != http.StatusConflict || body["error"].(map[string]any)["code"] != shared.CodeConflict {
		t.Fatalf("accepted create = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/projects/proj_missing/issues", env.boss, map[string]any{"title": "x"}); status != http.StatusNotFound {
		t.Fatalf("missing project create = %d %v", status, body)
	}
	// Second issue gets number 2 and defaults.
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{"title": "HTTP second"})
	if status != http.StatusOK {
		t.Fatalf("POST second issue = %d %v", status, body)
	}
	issue2 := dataOf(t, body)["issue"].(map[string]any)
	issue2ID := issue2["id"].(string)
	if issue2["number"].(float64) != 2 || issue2["status"] != shared.IssueDraft || issue2["priority"] != "medium" {
		t.Fatalf("second issue = %v", issue2)
	}

	// PATCH single title first: summary/notice/event/audit exact single-field.
	status, body = env.do(http.MethodPatch, "/api/v1/issues/"+issue1ID, env.boss, map[string]any{"title": "Boss 单改"})
	if status != http.StatusOK {
		t.Fatalf("PATCH title = %d %v", status, body)
	}
	if got := dataOf(t, body)["issue"].(map[string]any)["title"]; got != "Boss 单改" {
		t.Fatalf("PATCH title issue = %v", got)
	}

	// PATCH full: all editable fields including owner, waiting and status.
	leaderACountBefore := hubIssueNoticeCount(t, env, leaderA)
	beforeEvent = env.app.Bus().LastID()
	status, body = env.do(http.MethodPatch, "/api/v1/issues/"+issue1ID, env.boss, map[string]any{
		"title": "Boss 改后", "goal": "新背景", "frame": "Boss Frame", "track": "QA", "priority": "low",
		"waitingOnIssueId": issue2ID, "ownerAgentId": leaderB, "status": shared.IssueInProgress,
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH full = %d %v", status, body)
	}
	patched := dataOf(t, body)["issue"].(map[string]any)
	if patched["title"] != "Boss 改后" || patched["goal"] != "新背景" || patched["frame"] != "Boss Frame" ||
		patched["track"] != "QA" || patched["priority"] != "low" || patched["waitingOnIssueId"] != issue2ID ||
		patched["ownerAgentId"] != leaderB || patched["status"] != shared.IssueInProgress {
		t.Fatalf("PATCH full issue = %v", patched)
	}
	cosNotice := hubIssueWorkNotice(t, env, cosID, "Boss 改了 issue #1『Boss 改后』")
	if cosNotice == nil || !strings.Contains(cosNotice["message"].(string), "优先级") || !strings.Contains(cosNotice["message"].(string), "Frame") {
		t.Fatalf("CoS update notice = %v", cosNotice)
	}
	if n := hubIssueWorkNotice(t, env, leaderB, "你手上的 issue #1『Boss 改后』改了"); n == nil || n["issueId"] != issue1ID {
		t.Fatalf("leader B update notice = %v", n)
	}
	if got := hubIssueNoticeCount(t, env, leaderA); got != leaderACountBefore {
		t.Fatalf("old owner leader A got extra notice on reassignment: %d -> %d", leaderACountBefore, got)
	}
	replay, _, cancel = env.app.Bus().Subscribe(beforeEvent, 64)
	cancel()
	foundPatchEvent := false
	for _, ev := range replay {
		if ev.Type != "issue.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) == nil && payload["issueId"] == issue1ID && payload["projectId"] == projectID && payload["action"] == "update" {
			foundPatchEvent = true
		}
	}
	if !foundPatchEvent {
		t.Fatalf("HTTP PATCH did not publish issue.updated")
	}
	var updateActor, updateDetail string
	if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE target = ? AND action = 'issue.update' ORDER BY id DESC LIMIT 1`, issue1ID).Scan(&updateActor, &updateDetail); err != nil {
		t.Fatalf("read issue.update audit: %v", err)
	}
	if updateActor != shared.BossMemberID || !strings.Contains(updateDetail, "ownerAgentId") || !strings.Contains(updateDetail, "priority") {
		t.Fatalf("issue.update audit actor=%s detail=%s", updateActor, updateDetail)
	}

	// Rejections: accepted direct, archive while open, unknown targets; no writes.
	for _, tc := range []struct {
		name   string
		path   string
		body   map[string]any
		status int
		code   string
	}{
		{"accepted", "/api/v1/issues/" + issue1ID, map[string]any{"status": shared.IssueAccepted}, http.StatusConflict, shared.CodeConflict},
		{"archive open", "/api/v1/issues/" + issue1ID, map[string]any{"archived": true}, http.StatusConflict, shared.CodeConflict},
		{"bad track", "/api/v1/issues/" + issue1ID, map[string]any{"track": "运营"}, http.StatusBadRequest, shared.CodeBadArg},
		{"bad priority", "/api/v1/issues/" + issue1ID, map[string]any{"priority": "urgent"}, http.StatusBadRequest, shared.CodeBadArg},
		{"owner niuma", "/api/v1/issues/" + issue1ID, map[string]any{"ownerAgentId": leaderB + "_no"}, http.StatusNotFound, shared.CodeNotFound},
		{"missing issue", "/api/v1/issues/iss_missing_t2", map[string]any{"title": "x"}, http.StatusNotFound, shared.CodeNotFound},
	} {
		status, body := env.do(http.MethodPatch, tc.path, env.boss, tc.body)
		if status != tc.status || body["error"].(map[string]any)["code"] != tc.code {
			t.Fatalf("PATCH %s = %d %v, want %d %s", tc.name, status, body, tc.status, tc.code)
		}
	}
	if got, _, _ := env.store.GetIssue(context.Background(), issue1ID); got.Status != shared.IssueInProgress || got.ArchivedAt != "" || got.Track != "QA" || got.Priority != "low" {
		t.Fatalf("rejected PATCH changed issue: %+v", got)
	}

	// CoS and Leader MCP updates, task changes, project audit noise, then feed.
	if _, errPayload := env.toolData(cosToken, "issue_update", map[string]any{"issueId": issue1ID, "priority": "high"}); errPayload != nil {
		t.Fatalf("cos issue_update: %v", errPayload)
	}
	if _, errPayload := env.toolData(tokenB, "issue_update", map[string]any{"issueId": issue1ID, "frame": "Leader B Frame"}); errPayload != nil {
		t.Fatalf("leader issue_update frame: %v", errPayload)
	}
	taskData, errPayload := env.toolData(tokenB, "task_create", map[string]any{"issueId": issue1ID, "title": "HTTP任务"})
	if errPayload != nil {
		t.Fatalf("task_create: %v", errPayload)
	}
	taskID := taskData.(map[string]any)["id"].(string)
	if _, errPayload := env.toolData(tokenB, "task_status", map[string]any{"taskId": taskID, "status": shared.TaskDone}); errPayload != nil {
		t.Fatalf("task_status: %v", errPayload)
	}
	if status, body := env.do(http.MethodPatch, "/api/v1/projects/"+projectID, env.boss, map[string]any{"description": "项目描述更新"}); status != http.StatusOK {
		t.Fatalf("project patch = %d %v", status, body)
	}

	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issue1ID+"/changes?limit=100", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET changes = %d %v", status, body)
	}
	rawChanges := dataOf(t, body)["changes"].([]any)
	if len(rawChanges) == 0 {
		t.Fatalf("empty changes feed")
	}
	foundSummaries := map[string]bool{}
	foundBoss, foundCos, foundLeader := false, false, false
	prevID := int64(1 << 62)
	for _, raw := range rawChanges {
		m := raw.(map[string]any)
		id := int64(m["id"].(float64))
		if id >= prevID {
			t.Fatalf("changes not newest first: %d after %d", id, prevID)
		}
		prevID = id
		for _, want := range []string{
			"Boss 把 #1 的标题改成『Boss 单改』",
			"Boss 更新了 #1 的标题、目标、Frame、Track、优先级、等待的 issue、负责人、状态",
			"CoS 把 #1 的优先级改成高",
			"Leader B 更新了 Frame",
			"创建了 #1 的任务『HTTP任务』",
			"状态改成完成",
		} {
			if strings.Contains(m["summary"].(string), want) {
				foundSummaries[want] = true
			}
		}
		if m["action"] == "project.update" {
			t.Fatalf("project audit leaked into issue changes: %v", m)
		}
		if m["isBoss"] == true {
			foundBoss = true
			if m["actorId"] != shared.BossMemberID || m["actorName"] != "Boss" || m["actorRole"] != shared.RoleBoss {
				t.Fatalf("Boss change actor = %v", m)
			}
		}
		if m["actorId"] == cosID {
			foundCos = true
			if m["actorRole"] != shared.RoleCoS || m["actorName"] == "" {
				t.Fatalf("CoS change actor = %v", m)
			}
		}
		if m["actorId"] == leaderB && m["action"] == "issue.update" {
			foundLeader = true
			if m["actorName"] != "Leader B" || m["actorRole"] != shared.RoleLeader {
				t.Fatalf("Leader change actor = %v", m)
			}
		}
		if m["action"] == "issue.update" && m["detail"] == nil {
			t.Fatalf("issue.update change missing detail: %v", m)
		}
	}
	for _, want := range []string{
		"Boss 把 #1 的标题改成『Boss 单改』",
		"Boss 更新了 #1 的标题、目标、Frame、Track、优先级、等待的 issue、负责人、状态",
		"CoS 把 #1 的优先级改成高",
		"Leader B 更新了 Frame",
		"创建了 #1 的任务『HTTP任务』",
		"状态改成完成",
	} {
		if !foundSummaries[want] {
			t.Fatalf("changes missing summary %q: %v", want, rawChanges)
		}
	}
	if !foundBoss || !foundCos || !foundLeader {
		t.Fatalf("changes actor flags boss=%v cos=%v leader=%v", foundBoss, foundCos, foundLeader)
	}
	// Limit is honored; invalid limit is BAD_ARG.
	status, limitedBody := env.do(http.MethodGet, "/api/v1/issues/"+issue1ID+"/changes?limit=2", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("limited changes = %d %v", status, limitedBody)
	}
	limited := dataOf(t, limitedBody)["changes"].([]any)
	if len(limited) != 2 || limited[0].(map[string]any)["id"] != rawChanges[0].(map[string]any)["id"] || limited[1].(map[string]any)["id"] != rawChanges[1].(map[string]any)["id"] {
		t.Fatalf("limited changes = %v", limited)
	}
	if status, body := env.do(http.MethodGet, "/api/v1/issues/"+issue1ID+"/changes?limit=abc", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid limit = %d %v", status, body)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/issues/iss_missing_t2/changes", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("missing issue changes status = %d", status)
	}

	// Detail bundle through Boss HTTP: issue/tasks/project/playbook/tracks.
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issue1ID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue detail = %d %v", status, body)
	}
	detail := dataOf(t, body)
	detailIssue := detail["issue"].(map[string]any)
	if detailIssue["number"].(float64) != 1 || detailIssue["taskTotal"].(float64) != 1 || detailIssue["taskDone"].(float64) != 1 ||
		detailIssue["priority"] != "high" || detailIssue["track"] != "QA" {
		t.Fatalf("GET issue detail issue = %v", detailIssue)
	}
	detailProject := detail["project"].(map[string]any)
	if detailProject["id"] != projectID || detailProject["name"] != "HTTP 项目" || detail["playbook"] != playbook {
		t.Fatalf("GET issue detail project/playbook = %v / %v", detailProject, detail["playbook"])
	}
	tracks := detail["tracks"].([]any)
	if len(tracks) != 2 || tracks[0] != "研发" || tracks[1] != "QA" {
		t.Fatalf("GET issue detail tracks = %v", tracks)
	}
	if tasks := detail["tasks"].([]any); len(tasks) != 1 || tasks[0].(map[string]any)["id"] != taskID || tasks[0].(map[string]any)["status"] != shared.TaskDone {
		t.Fatalf("GET issue detail tasks = %v", detail["tasks"])
	}

	// Existing cancel/reopen endpoints map onto shared behavior; archive only
	// after cancel and list hides archived unless requested.
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+issue2ID+"/cancel", env.boss, map[string]any{"reason": "HTTP 取消"})
	if status != http.StatusOK || dataOf(t, body)["issue"].(map[string]any)["status"] != shared.IssueCancelled {
		t.Fatalf("cancel = %d %v", status, body)
	}
	status, body = env.do(http.MethodPatch, "/api/v1/issues/"+issue2ID, env.boss, map[string]any{"archived": true})
	if status != http.StatusOK || dataOf(t, body)["issue"].(map[string]any)["archivedAt"] == nil {
		t.Fatalf("archive cancelled = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues?projectId="+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list issues = %d %v", status, body)
	}
	issues := dataOf(t, body)["issues"].([]any)
	// Boss list keeps all issues (including archived) for the page view.
	if len(issues) != 2 {
		t.Fatalf("Boss list issues len=%d, want 2: %v", len(issues), issues)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("project detail = %d %v", status, body)
	}
	if got := len(dataOf(t, body)["issues"].([]any)); got != 2 {
		t.Fatalf("project detail issues len=%d, want 2", got)
	}
	status, body = env.do(http.MethodPatch, "/api/v1/issues/"+issue2ID, env.boss, map[string]any{"archived": false})
	if status != http.StatusOK || dataOf(t, body)["issue"].(map[string]any)["archivedAt"] != nil {
		t.Fatalf("unarchive = %d %v", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+issue2ID+"/reopen", env.boss, nil)
	if status != http.StatusOK || dataOf(t, body)["issue"].(map[string]any)["status"] != shared.IssueReady {
		t.Fatalf("reopen cancelled = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issue2ID+"/changes?limit=20", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("issue2 changes = %d %v", status, body)
	}
	summaries := []string{}
	for _, raw := range dataOf(t, body)["changes"].([]any) {
		summaries = append(summaries, raw.(map[string]any)["summary"].(string))
	}
	joined := strings.Join(summaries, "|")
	for _, want := range []string{"Boss 取消了 issue #2", "Boss 归档了 issue #2", "Boss 取消归档了 issue #2", "Boss 重新打开了 issue #2"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("issue2 changes missing %q: %v", want, summaries)
		}
	}

	// Accepted issue (closed_at=t1) cancelled over HTTP gets a fresh
	// closed_at, and reopening clears it.
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{
		"title": "accepted-cancel-http", "ownerAgentId": leaderA,
	})
	if status != http.StatusOK {
		t.Fatalf("create accepted-cancel issue = %d %v", status, body)
	}
	accID := dataOf(t, body)["issue"].(map[string]any)["id"].(string)
	oldClosed := "2020-01-01T00:00:00Z"
	if err := env.store.SetIssueStatus(context.Background(), accID, shared.IssueAccepted, oldClosed, oldClosed); err != nil {
		t.Fatalf("seed accepted issue: %v", err)
	}
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+accID+"/cancel", env.boss, map[string]any{"reason": "HTTP cancel accepted"})
	if status != http.StatusOK {
		t.Fatalf("cancel accepted = %d %v", status, body)
	}
	cancelled := dataOf(t, body)["issue"].(map[string]any)
	closedAt, _ := cancelled["closedAt"].(string)
	if cancelled["status"] != shared.IssueCancelled || closedAt == "" || closedAt == oldClosed {
		t.Fatalf("cancel accepted issue = %v, want cancelled with refreshed closedAt (old %q)", cancelled, oldClosed)
	}
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+accID+"/reopen", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("reopen accepted-cancel issue = %d %v", status, body)
	}
	reopenedIssue := dataOf(t, body)["issue"].(map[string]any)
	if reopenedIssue["status"] != shared.IssueReady {
		t.Fatalf("reopen accepted-cancel issue status = %v", reopenedIssue["status"])
	}
	if got, has := reopenedIssue["closedAt"]; has && got != nil && got != "" {
		t.Fatalf("reopen accepted-cancel issue closedAt = %v, want cleared", got)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+accID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET reopened issue = %d %v", status, body)
	}
	gotIssue := dataOf(t, body)["issue"].(map[string]any)
	if gotIssue["status"] != shared.IssueReady || (gotIssue["closedAt"] != nil && gotIssue["closedAt"] != "") {
		t.Fatalf("reopen accepted-cancel stored = %v", gotIssue)
	}
}
