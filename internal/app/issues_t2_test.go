package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

const issueT2PlaybookP1 = `# Playbook

## Track
- 研发：负责前后端开发
- QA: 负责测试验收
- 名称：负责什么

## Frame
接任务时如何框定。

## Brief
brief.

## Handback
handback.

## Rollup
rollup.

## Proposal
proposal.
`

const issueT2PlaybookP2 = `# Playbook

## Track
- 运营：负责上线运营

## Frame
frame.

## Brief
brief.

## Handback
handback.

## Rollup
rollup.

## Proposal
proposal.
`

type issueT2Fixture struct {
	env     *appEnv
	ctx     context.Context
	cosID   string
	leaderA string
	leaderB string
	worker  string
	p1      string
	p2      string
	p3      string
}

func newIssueT2Fixture(t *testing.T) *issueT2Fixture {
	t.Helper()
	env := newAppEnv(t)
	cosID, _ := env.seedCoS()
	leaderA, _, _ := env.createLeader("Leader A")
	leaderB, _, _ := env.createLeader("Leader B")
	worker, _, _ := env.spawnWorker(leaderA, map[string]any{"name": "Dev"})
	f := &issueT2Fixture{env: env, ctx: context.Background(), cosID: cosID, leaderA: leaderA, leaderB: leaderB, worker: worker}

	proj1, err1 := env.createProjectAsBoss(t, map[string]any{
		"name": "项目一", "description": "第一个项目",
		"repoUrl": "https://example.invalid/one.git", "defaultBranch": "main",
	})
	if err1 != nil {
		t.Fatalf("create p1: %v", err1)
	}
	f.p1 = proj1.(map[string]any)["id"].(string)
	proj2, err2 := env.createProjectAsBoss(t, map[string]any{"name": "项目二", "description": "第二个项目"})
	if err2 != nil {
		t.Fatalf("create p2: %v", err2)
	}
	f.p2 = proj2.(map[string]any)["id"].(string)
	proj3, err3 := env.createProjectAsBoss(t, map[string]any{"name": "起步稿项目", "description": "空 Playbook"})
	if err3 != nil {
		t.Fatalf("create p3: %v", err3)
	}
	f.p3 = proj3.(map[string]any)["id"].(string)

	for _, tc := range []struct{ id, content string }{{f.p1, issueT2PlaybookP1}, {f.p2, issueT2PlaybookP2}} {
		if _, toolErr := env.callTool(cosID, "playbook_update", map[string]any{"projectId": tc.id, "content": tc.content}); toolErr != nil {
			t.Fatalf("playbook_update %s: %v", tc.id, toolErr)
		}
	}
	return f
}

func (f *issueT2Fixture) create(t *testing.T, args map[string]any) map[string]any {
	t.Helper()
	out, toolErr := f.env.callToolFull(f.cosID, "issue_create", args)
	if toolErr != nil {
		t.Fatalf("issue_create %v: %v", args, toolErr)
	}
	return out.(map[string]any)
}

func (f *issueT2Fixture) update(t *testing.T, issueID string, args map[string]any) map[string]any {
	t.Helper()
	if args["issueId"] == nil {
		args["issueId"] = issueID
	}
	out, toolErr := f.env.callToolFull(f.cosID, "issue_update", args)
	if toolErr != nil {
		t.Fatalf("issue_update %v: %v", args, toolErr)
	}
	return out.(map[string]any)
}

func (f *issueT2Fixture) stored(t *testing.T, issueID string) shared.Issue {
	t.Helper()
	issue, found, err := f.env.store.GetIssue(f.ctx, issueID)
	if err != nil || !found {
		t.Fatalf("get issue %s: found=%v err=%v", issueID, found, err)
	}
	return issue
}

type issueT2Audit struct {
	Actor  string
	Action string
	Detail string
}

func issueT2Audits(t *testing.T, env *appEnv, target string) []issueT2Audit {
	t.Helper()
	rows, err := env.db.Query(`SELECT actor_id, action, detail FROM audit_log WHERE target = ? ORDER BY id ASC`, target)
	if err != nil {
		t.Fatalf("query audits: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []issueT2Audit
	for rows.Next() {
		var a issueT2Audit
		if err := rows.Scan(&a.Actor, &a.Action, &a.Detail); err != nil {
			t.Fatalf("scan audit: %v", err)
		}
		out = append(out, a)
	}
	return out
}

func issueT2Events(t *testing.T, env *appEnv, after int64, typ, issueID string) []map[string]any {
	t.Helper()
	replay, _, cancel := env.app.Bus().Subscribe(after, 256)
	cancel()
	var out []map[string]any
	for _, ev := range replay {
		if ev.Type != typ {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) != nil {
			continue
		}
		if issueID == "" || payload["issueId"] == issueID {
			out = append(out, payload)
		}
	}
	return out
}

func issueT2NoticePayloads(t *testing.T, env *appEnv, agentID string) []map[string]any {
	t.Helper()
	notices, err := env.store.ListNotices(context.Background(), agentID, "", 200)
	if err != nil {
		t.Fatalf("list notices %s: %v", agentID, err)
	}
	var out []map[string]any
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

func issueT2FindNotice(payloads []map[string]any, needle string) map[string]any {
	for _, p := range payloads {
		if msg, _ := p["message"].(string); strings.Contains(msg, needle) {
			return p
		}
	}
	return nil
}

// TestIssueT2FieldsTracksWaitingArchiveAndList covers model fields/defaults,
// per-project numbering at app level, priority/track/waitingOn validation,
// archiving rules and issue_list filters.
func TestIssueT2FieldsTracksWaitingArchiveAndList(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env

	// Create by CoS: defaults and explicit fields; number starts at 1.
	first := f.create(t, map[string]any{
		"projectId": f.p1, "title": "首单", "goal": "背景和目标", "frame": "Frame 文本",
		"track": "研发", "priority": "high", "ownerAgentId": f.leaderA,
	})
	if first["number"].(float64) != 1 || first["status"] != shared.IssueDraft || first["priority"] != "high" ||
		first["track"] != "研发" || first["frame"] != "Frame 文本" || first["ownerAgentId"] != f.leaderA {
		t.Fatalf("created first issue = %v", first)
	}
	if _, has := first["acceptance"]; has {
		t.Fatalf("new issue output must not display legacy acceptance: %v", first)
	}
	if _, has := first["constraints"]; has {
		t.Fatalf("new issue output must not display legacy constraints: %v", first)
	}
	firstID := first["id"].(string)

	second := f.create(t, map[string]any{"projectId": f.p1, "title": "第二单"})
	if second["number"].(float64) != 2 || second["status"] != shared.IssueDraft || second["priority"] != "medium" ||
		second["track"] != "" || second["ownerAgentId"] != "" || second["frame"] != "" {
		t.Fatalf("default issue = %v", second)
	}
	secondID := second["id"].(string)

	// A second project numbers independently, and tracks do not leak across
	// project Playbooks.
	p2issue := f.create(t, map[string]any{"projectId": f.p2, "title": "二号项目首单", "track": "运营"})
	if p2issue["number"].(float64) != 1 || p2issue["track"] != "运营" {
		t.Fatalf("p2 issue = %v", p2issue)
	}
	p2issueID := p2issue["id"].(string)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"p1 cannot use p2 track", map[string]any{"projectId": f.p1, "title": "bad-track", "track": "运营"}},
		{"placeholder track", map[string]any{"projectId": f.p1, "title": "placeholder-track", "track": "名称"}},
		{"starter has no tracks", map[string]any{"projectId": f.p3, "title": "starter-track", "track": "研发"}},
		{"invalid priority", map[string]any{"projectId": f.p1, "title": "bad-prio", "priority": "urgent"}},
	} {
		if _, toolErr := env.callTool(f.cosID, "issue_create", tc.args); toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", tc.name, toolErr)
		}
	}
	// ASCII-colon Track parsed from P1 Playbook.
	qa := f.create(t, map[string]any{"projectId": f.p1, "title": "QA 单", "track": "QA"})
	if qa["track"] != "QA" || qa["number"].(float64) != 3 {
		t.Fatalf("QA track issue = %v", qa)
	}
	qaID := qa["id"].(string)

	// Owner must be an active leader.
	archivedLeader, _, _ := env.createLeader("归档 Leader")
	if err := env.store.UpdateAgentStatus(f.ctx, archivedLeader, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader: %v", err)
	}
	for _, tc := range []struct {
		name  string
		owner string
		code  string
	}{
		{"niuma owner", f.worker, shared.CodeBadArg},
		{"archived leader owner", archivedLeader, shared.CodeBadArg},
		{"missing owner", "leader_missing_t2", shared.CodeNotFound},
	} {
		_, toolErr := env.callTool(f.cosID, "issue_create", map[string]any{
			"projectId": f.p1, "title": "owner-check", "ownerAgentId": tc.owner,
		})
		if toolErr == nil || toolErr.Code != tc.code {
			t.Fatalf("%s: want %s, got %v", tc.name, tc.code, toolErr)
		}
	}

	// waitingOnIssueId: same-project existing; self/cross/missing rejected.
	waiting := f.create(t, map[string]any{"projectId": f.p1, "title": "等待单", "waitingOnIssueId": firstID})
	if waiting["waitingOnIssueId"] != firstID || waiting["number"].(float64) != 4 {
		t.Fatalf("waiting issue = %v", waiting)
	}
	waitingID := waiting["id"].(string)
	for _, tc := range []struct {
		name string
		id   string
		args map[string]any
		code string
	}{
		{"self", waitingID, map[string]any{"issueId": waitingID, "waitingOnIssueId": waitingID}, shared.CodeBadArg},
		{"cross project", waitingID, map[string]any{"issueId": waitingID, "waitingOnIssueId": p2issueID}, shared.CodeBadArg},
		{"missing", waitingID, map[string]any{"issueId": waitingID, "waitingOnIssueId": "iss_missing_wait"}, shared.CodeBadArg},
	} {
		_, toolErr := env.callTool(f.cosID, "issue_update", tc.args)
		if toolErr == nil || toolErr.Code != tc.code {
			t.Fatalf("waiting %s: want %s, got %v", tc.name, tc.code, toolErr)
		}
	}
	if _, toolErr := env.callTool(f.cosID, "issue_create", map[string]any{
		"projectId": f.p1, "title": "cross-wait-create", "waitingOnIssueId": p2issueID,
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("create cross-project waiting: want BAD_ARG, got %v", toolErr)
	}
	// Clearing works.
	cleared := f.update(t, waitingID, map[string]any{"waitingOnIssueId": ""})
	if cleared["waitingOnIssueId"] != nil && cleared["waitingOnIssueId"] != "" {
		t.Fatalf("cleared waitingOnIssueId = %v", cleared["waitingOnIssueId"])
	}

	// Cancelled waited-on issue does not affect the waiting field.
	cancelledFirst := f.update(t, firstID, map[string]any{"status": shared.IssueCancelled})
	if cancelledFirst["status"] != shared.IssueCancelled {
		t.Fatalf("cancel first = %v", cancelledFirst)
	}
	refCancelled := f.update(t, waitingID, map[string]any{"waitingOnIssueId": firstID})
	if refCancelled["waitingOnIssueId"] != firstID {
		t.Fatalf("waiting on cancelled issue = %v", refCancelled["waitingOnIssueId"])
	}
	if got := f.stored(t, waitingID).WaitingOnIssueID; got != firstID {
		t.Fatalf("stored waitingOnIssueId = %q, want %q", got, firstID)
	}

	// Archive: only completed/cancelled issues may be archived.
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{
		"issueId": qaID, "archived": true,
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("archive draft: want CONFLICT, got %v", toolErr)
	}
	if got := f.stored(t, qaID); got.ArchivedAt != "" {
		t.Fatalf("rejected archive set archivedAt: %+v", got)
	}
	archived := f.update(t, secondID, map[string]any{"status": shared.IssueCancelled})
	archived = f.update(t, secondID, map[string]any{"archived": true})
	if archived["archivedAt"] == nil || archived["archivedAt"] == "" || archived["status"] != shared.IssueCancelled {
		t.Fatalf("archive cancelled issue = %v", archived)
	}
	if got := f.stored(t, secondID); got.ArchivedAt == "" {
		t.Fatalf("stored archivedAt empty: %+v", got)
	}
	// A completed (accepted) issue may also be archived.
	if err := env.store.SetIssueStatus(f.ctx, qaID, shared.IssueAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("set accepted: %v", err)
	}
	archivedAccepted := f.update(t, qaID, map[string]any{"archived": true})
	if archivedAccepted["status"] != shared.IssueAccepted || archivedAccepted["archivedAt"] == "" {
		t.Fatalf("archive accepted issue = %v", archivedAccepted)
	}
	unarchived := f.update(t, qaID, map[string]any{"archived": false})
	if _, has := unarchived["archivedAt"]; has {
		t.Fatalf("unarchive still has archivedAt: %v", unarchived)
	}
	if f.update(t, qaID, map[string]any{"archived": true})["archivedAt"] == "" {
		t.Fatalf("archive accepted issue again failed")
	}

	// issue_list: flat shape, project filter, status/priority/track/owner
	// filters, default excludes archived, includeArchived=true includes them.
	listOut, toolErr := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1})
	if toolErr != nil {
		t.Fatalf("issue_list by niuma: %v", toolErr)
	}
	list := listOut.(map[string]any)["issues"].([]any)
	if len(list) != 2 { // first(cancelled) + waiting(draft); second/qa are archived
		t.Fatalf("default p1 list len=%d, want 2: %v", len(list), list)
	}
	for _, item := range list {
		m := item.(map[string]any)
		if m["archivedAt"] != nil && m["archivedAt"] != "" {
			t.Fatalf("default list included archived issue: %v", m)
		}
		if _, has := m["acceptance"]; has {
			t.Fatalf("issue_list output displayed acceptance: %v", m)
		}
	}
	allOut, _ := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "includeArchived": true})
	if got := len(allOut.(map[string]any)["issues"].([]any)); got != 4 {
		t.Fatalf("includeArchived list len=%d, want 4", got)
	}
	statusOut, _ := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "status": shared.IssueDraft})
	if got := len(statusOut.(map[string]any)["issues"].([]any)); got != 1 {
		t.Fatalf("draft filter len=%d, want 1", got)
	}
	prioOut, _ := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "priority": "high", "includeArchived": true})
	if got := len(prioOut.(map[string]any)["issues"].([]any)); got != 1 {
		t.Fatalf("priority filter len=%d, want 1", got)
	}
	trackOut, _ := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "track": "QA", "includeArchived": true})
	if got := len(trackOut.(map[string]any)["issues"].([]any)); got != 1 {
		t.Fatalf("track filter len=%d, want 1", got)
	}
	ownerOut, _ := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "ownerAgentId": f.leaderA, "includeArchived": true})
	if got := len(ownerOut.(map[string]any)["issues"].([]any)); got != 1 {
		t.Fatalf("owner filter len=%d, want 1", got)
	}
	cancelledArchivedOut, _ := env.callToolFull(f.worker, "issue_list", map[string]any{
		"projectId": f.p1, "status": shared.IssueCancelled, "includeArchived": true,
	})
	if got := len(cancelledArchivedOut.(map[string]any)["issues"].([]any)); got != 2 {
		t.Fatalf("cancelled+archived filter len=%d, want 2", got)
	}
	// Project filter across all projects returns p2's issue too.
	allProjects, _ := env.callToolFull(f.worker, "issue_list", map[string]any{})
	if got := len(allProjects.(map[string]any)["issues"].([]any)); got != 3 { // p1 2 non-archived + p2 1
		t.Fatalf("global issue_list len=%d, want 3: %v", got, allProjects)
	}
	if _, toolErr := env.callTool(f.worker, "issue_list", map[string]any{"projectId": "proj_missing"}); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("missing project filter: want NOT_FOUND, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.worker, "issue_list", map[string]any{"status": "accepting"}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("invalid status filter: want BAD_ARG, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.worker, "issue_list", map[string]any{"priority": "urgent"}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("invalid priority filter: want BAD_ARG, got %v", toolErr)
	}
	_ = p2issueID
}

// TestIssueT2PermissionsAuditAndSSE covers the create/update permission
// matrix, audit details (no full Frame), SSE issue.updated and no side
// effects on rejected calls.
func TestIssueT2PermissionsAuditAndSSE(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env

	// Only CoS may issue_create via MCP.
	issueCount := func() int {
		projects, _ := env.store.ListProjects(f.ctx)
		total := 0
		for _, p := range projects {
			list, _ := env.store.ListIssues(f.ctx, p.ID)
			total += len(list)
		}
		return total
	}
	baseCount := issueCount()
	for _, actor := range []string{f.leaderA, f.worker} {
		if _, toolErr := env.callTool(actor, "issue_create", map[string]any{"projectId": f.p1, "title": "forbidden"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
			t.Fatalf("issue_create as %s: want TOOL_FORBIDDEN, got %v", actor, toolErr)
		}
	}
	if issueCount() != baseCount {
		t.Fatalf("forbidden issue_create wrote issues")
	}

	first := f.create(t, map[string]any{"projectId": f.p1, "title": "起点", "ownerAgentId": f.leaderA})
	firstID := first["id"].(string)
	other := f.create(t, map[string]any{"projectId": f.p1, "title": "等待目标"})
	otherID := other["id"].(string)

	// CoS can update all fields; write issue.update audit+SSE. Frame is
	// summarized in audit (length/preview), never full.
	longFrame := strings.Repeat("F", 220)
	beforeEvent := env.app.Bus().LastID()
	updated := f.update(t, firstID, map[string]any{
		"title": "新标题", "goal": "新目标", "frame": longFrame, "track": "QA",
		"priority": "low", "waitingOnIssueId": otherID, "ownerAgentId": f.leaderB,
		"status": shared.IssueInProgress,
	})
	if updated["title"] != "新标题" || updated["goal"] != "新目标" || updated["frame"] != longFrame ||
		updated["track"] != "QA" || updated["priority"] != "low" || updated["waitingOnIssueId"] != otherID ||
		updated["ownerAgentId"] != f.leaderB || updated["status"] != shared.IssueInProgress {
		t.Fatalf("cos full update = %v", updated)
	}
	audits := issueT2Audits(t, env, firstID)
	var lastUpdate *issueT2Audit
	for i := range audits {
		if audits[i].Action == "issue.update" {
			lastUpdate = &audits[i]
		}
	}
	if lastUpdate == nil || lastUpdate.Actor != f.cosID {
		t.Fatalf("missing cos issue.update audit: %+v", audits)
	}
	if strings.Contains(lastUpdate.Detail, longFrame) || len(lastUpdate.Detail) > 1500 {
		t.Fatalf("issue.update audit leaked full frame: %s", lastUpdate.Detail)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(lastUpdate.Detail), &detail); err != nil {
		t.Fatalf("decode update audit: %v", err)
	}
	changedJSON, _ := json.Marshal(detail["changed"])
	for _, field := range []string{"title", "goal", "frame", "track", "priority", "waitingOnIssueId", "ownerAgentId", "status"} {
		if !strings.Contains(string(changedJSON), field) {
			t.Fatalf("audit changed missing %s: %s", field, changedJSON)
		}
	}
	changes, _ := detail["changes"].(map[string]any)
	frameChange, _ := changes["frame"].(map[string]any)
	toFrame, _ := frameChange["to"].(map[string]any)
	if toFrame["length"] != float64(220) || strings.Contains(toFrame["preview"].(string), longFrame) {
		t.Fatalf("frame audit metadata = %v", frameChange)
	}
	events := issueT2Events(t, env, beforeEvent, "issue.updated", firstID)
	if len(events) == 0 {
		t.Fatalf("cos update published no issue.updated")
	}
	lastEvent := events[len(events)-1]
	if lastEvent["projectId"] != f.p1 || lastEvent["action"] != "update" || !env.app.BossEventVisible("issue.updated", []byte(`{"projectId":"x"}`)) {
		t.Fatalf("issue.updated payload = %v", lastEvent)
	}

	// Leader owner may update only frame (own issue).
	beforeEvent = env.app.Bus().LastID()
	frameUpdated, toolErr := env.callToolFull(f.leaderB, "issue_update", map[string]any{"issueId": firstID, "frame": "Leader Frame"})
	if toolErr != nil || frameUpdated.(map[string]any)["frame"] != "Leader Frame" {
		t.Fatalf("leader own frame update: %v err=%v", frameUpdated, toolErr)
	}
	if evs := issueT2Events(t, env, beforeEvent, "issue.updated", firstID); len(evs) == 0 {
		t.Fatalf("leader frame update published no issue.updated")
	}
	audits = issueT2Audits(t, env, firstID)
	foundLeaderAudit := false
	for _, a := range audits {
		if a.Actor == f.leaderB && a.Action == "issue.update" {
			foundLeaderAudit = true
		}
	}
	if !foundLeaderAudit {
		t.Fatalf("leader frame update missing audit: %+v", audits)
	}
	// Leader with any other field is rejected as a whole (no write/audit/SSE).
	beforeEvent = env.app.Bus().LastID()
	auditBefore := len(issueT2Audits(t, env, firstID))
	for _, actor := range []string{f.leaderB} {
		for _, extra := range []map[string]any{
			{"issueId": firstID, "title": "越权标题", "frame": "越权 Frame"},
			{"issueId": firstID, "status": shared.IssueCancelled, "frame": "越权 Frame"},
			{"issueId": firstID, "priority": "high", "frame": "越权 Frame"},
			{"issueId": firstID, "ownerAgentId": f.leaderA, "frame": "越权 Frame"},
			{"issueId": firstID, "archived": true, "frame": "越权 Frame"},
			{"issueId": firstID, "ownerAgentId": ""},
		} {
			if _, err := env.callTool(actor, "issue_update", extra); err == nil || err.Code != shared.CodeForbidden {
				t.Fatalf("leader extra-field update %v: want FORBIDDEN, got %v", extra, err)
			}
		}
	}
	if got := f.stored(t, firstID); got.Title != "新标题" || got.Frame != "Leader Frame" || got.OwnerAgentID != f.leaderB || got.Priority != "low" || got.Status != shared.IssueInProgress {
		t.Fatalf("rejected leader updates changed issue: %+v", got)
	}
	if len(issueT2Audits(t, env, firstID)) != auditBefore {
		t.Fatalf("rejected leader updates wrote audits")
	}
	if evs := issueT2Events(t, env, beforeEvent, "issue.updated", firstID); len(evs) != 0 {
		t.Fatalf("rejected leader updates published events: %v", evs)
	}
	// Non-owner leader and niuma are forbidden even for frame.
	if _, err := env.callTool(f.leaderA, "issue_update", map[string]any{"issueId": firstID, "frame": "他人 Frame"}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("non-owner leader frame: want FORBIDDEN, got %v", err)
	}
	if _, err := env.callTool(f.worker, "issue_update", map[string]any{"issueId": firstID, "frame": "niuma"}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("niuma update: want FORBIDDEN, got %v", err)
	}

	// Direct accepted/legacy states are rejected with CONFLICT and no writes.
	beforeEvent = env.app.Bus().LastID()
	auditBefore = len(issueT2Audits(t, env, firstID))
	for _, status := range []string{shared.IssueAccepted, shared.IssueClosed} {
		if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{"issueId": firstID, "status": status}); toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("cos status %s: want CONFLICT, got %v", status, toolErr)
		}
	}
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{"issueId": firstID, "status": shared.IssueAccepting}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("legacy accepting update: want BAD_ARG, got %v", toolErr)
	}
	if got := f.stored(t, firstID); got.Status != shared.IssueInProgress {
		t.Fatalf("rejected status update changed state: %+v", got)
	}
	if len(issueT2Audits(t, env, firstID)) != auditBefore || len(issueT2Events(t, env, beforeEvent, "issue.updated", firstID)) != 0 {
		t.Fatalf("rejected status update wrote audit/event")
	}
	// Boss PATCH also cannot set accepted.
	accepted := shared.IssueAccepted
	if _, err := env.app.BossUpdateIssue(f.ctx, firstID, IssuePatchInput{Status: &accepted}); err == nil {
		t.Fatalf("Boss PATCH accepted succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("Boss PATCH accepted err = %v", err)
	}

	// CoS owner validation: invalid target rejected without write.
	invalidOwner := f.worker
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{"issueId": firstID, "ownerAgentId": invalidOwner}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("invalid cos owner target: want BAD_ARG, got %v", toolErr)
	}
	if got := f.stored(t, firstID); got.OwnerAgentID != f.leaderB {
		t.Fatalf("invalid owner target changed owner: %+v", got)
	}
}

// TestIssueT2ReadBundleAndCounts covers issue_read's issue/tasks/project/
// playbook/tracks bundle, starter fallback, taskTotal/taskDone and legacy
// status display mapping in new read paths.
func TestIssueT2ReadBundleAndCounts(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	issue := f.create(t, map[string]any{
		"projectId": f.p1, "title": "读模型", "goal": "目标", "frame": "Frame",
		"track": "研发", "priority": "high", "ownerAgentId": f.leaderA,
	})
	issueID := issue["id"].(string)

	mkTask := func(title, status string) string {
		out, toolErr := env.callToolFull(f.leaderA, "task_create", map[string]any{"issueId": issueID, "title": title})
		if toolErr != nil {
			t.Fatalf("task_create %s: %v", title, toolErr)
		}
		taskID := out.(map[string]any)["id"].(string)
		if status != shared.TaskBacklog {
			if _, toolErr := env.callTool(f.leaderA, "task_status", map[string]any{"taskId": taskID, "status": status}); toolErr != nil {
				t.Fatalf("task_status %s: %v", title, toolErr)
			}
		}
		return taskID
	}
	doneID := mkTask("已完成任务", shared.TaskDone)
	mkTask("已取消任务", shared.TaskCancelled)
	inProgressID := mkTask("进行中任务", shared.TaskInProgress)
	_ = doneID

	// Any role can read (niuma worker).
	readAny, toolErr := env.callToolFull(f.worker, "issue_read", map[string]any{"issueId": issueID})
	if toolErr != nil {
		t.Fatalf("issue_read as niuma: %v", toolErr)
	}
	read := readAny.(map[string]any)
	for _, key := range []string{"issue", "tasks", "project", "playbook", "tracks"} {
		if _, ok := read[key]; !ok {
			t.Fatalf("issue_read missing %s: %v", key, read)
		}
	}
	issueMap := read["issue"].(map[string]any)
	if issueMap["number"].(float64) != 1 || issueMap["status"] != shared.IssueDraft || issueMap["priority"] != "high" ||
		issueMap["track"] != "研发" || issueMap["frame"] != "Frame" || issueMap["goal"] != "目标" ||
		issueMap["taskTotal"].(float64) != 2 || issueMap["taskDone"].(float64) != 1 {
		t.Fatalf("issue_read issue = %v", issueMap)
	}
	if issueMap["ownerName"] != "Leader A" || issueMap["ownerStatus"] != "active" || issueMap["inFlight"] != true {
		t.Fatalf("issue_read owner projection = %v", issueMap)
	}
	if _, has := issueMap["acceptance"]; has {
		t.Fatalf("issue_read displayed legacy acceptance: %v", issueMap)
	}
	tasks := read["tasks"].([]any)
	if len(tasks) != 3 {
		t.Fatalf("issue_read tasks len=%d, want 3", len(tasks))
	}
	foundInProgress := false
	for _, raw := range tasks {
		m := raw.(map[string]any)
		if m["id"] == inProgressID && m["status"] == shared.TaskInProgress {
			foundInProgress = true
		}
	}
	if !foundInProgress {
		t.Fatalf("issue_read tasks = %v", tasks)
	}
	project := read["project"].(map[string]any)
	if project["id"] != f.p1 || project["name"] != "项目一" || project["description"] != "第一个项目" ||
		project["repoUrl"] != "https://example.invalid/one.git" || project["defaultBranch"] != "main" ||
		project["status"] != shared.ProjectActive {
		t.Fatalf("issue_read project = %v", project)
	}
	if _, has := project["nodeId"]; has {
		t.Fatalf("repo project should not have nodeId: %v", project)
	}
	if _, has := project["directory"]; has {
		t.Fatalf("repo project should not have directory: %v", project)
	}
	if read["playbook"] != issueT2PlaybookP1 {
		t.Fatalf("issue_read playbook = %q", read["playbook"])
	}
	tracks := read["tracks"].([]any)
	if len(tracks) != 2 || tracks[0] != "研发" || tracks[1] != "QA" {
		t.Fatalf("issue_read tracks = %v", tracks)
	}

	// Starter fallback: project without stored Playbook gets starter content
	// and no Track entries (placeholder ignored).
	starterIssue := f.create(t, map[string]any{"projectId": f.p3, "title": "起步稿 issue"})
	starterRead, toolErr := env.callToolFull(f.leaderA, "issue_read", map[string]any{"issueId": starterIssue["id"]})
	if toolErr != nil {
		t.Fatalf("issue_read starter: %v", toolErr)
	}
	starterMap := starterRead.(map[string]any)
	if starterMap["playbook"] != work.StarterPlaybook() {
		t.Fatalf("starter playbook mismatch: %q", starterMap["playbook"])
	}
	if tracks, ok := starterMap["tracks"].([]any); !ok || len(tracks) != 0 {
		t.Fatalf("starter tracks = %v, want []", starterMap["tracks"])
	}

	// project_read exposes new issue fields and task counts; legacy stored
	// statuses display as four states only at read boundaries.
	projRead, toolErr := env.callToolFull(f.worker, "project_read", map[string]any{"projectId": f.p1})
	if toolErr != nil {
		t.Fatalf("project_read: %v", toolErr)
	}
	projIssues := projRead.(map[string]any)["issues"].([]any)
	if len(projIssues) != 1 {
		t.Fatalf("project_read issues = %v", projIssues)
	}
	projIssue := projIssues[0].(map[string]any)
	if projIssue["number"].(float64) != 1 || projIssue["priority"] != "high" || projIssue["track"] != "研发" ||
		projIssue["taskTotal"].(float64) != 2 || projIssue["taskDone"].(float64) != 1 {
		t.Fatalf("project_read issue = %v", projIssue)
	}

	if err := env.store.SetIssueStatus(f.ctx, issueID, shared.IssueAccepting, nowString(), nowString()); err != nil {
		t.Fatalf("set accepting: %v", err)
	}
	legacyOpen, _ := env.callToolFull(f.worker, "issue_read", map[string]any{"issueId": issueID})
	if got := legacyOpen.(map[string]any)["issue"].(map[string]any)["status"]; got != shared.IssueInProgress {
		t.Fatalf("accepting display status = %v, want in_progress", got)
	}
	legacyList, _ := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "status": shared.IssueInProgress})
	if got := len(legacyList.(map[string]any)["issues"].([]any)); got != 1 {
		t.Fatalf("in_progress filter should include legacy accepting: len=%d", got)
	}
	if err := env.store.SetIssueStatus(f.ctx, issueID, shared.IssueClosed, nowString(), nowString()); err != nil {
		t.Fatalf("set closed: %v", err)
	}
	legacyClosed, _ := env.callToolFull(f.worker, "issue_read", map[string]any{"issueId": issueID})
	if got := legacyClosed.(map[string]any)["issue"].(map[string]any)["status"]; got != shared.IssueAccepted {
		t.Fatalf("closed display status = %v, want accepted", got)
	}
}

// TestIssueT2BossNotificationsAndChanges covers Boss write notifications to
// CoS + the responsible leader, CoS tool writes not notifying, failure
// silence, and GET /issues/{id}/changes summaries/actors/detail/limit.
func TestIssueT2BossNotificationsAndChanges(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env

	// Boss create notifies CoS and the assigned owner leader.
	created, err := env.app.BossCreateIssue(f.ctx, f.p1, IssueCreateInput{
		Title: "Boss 新建", Goal: "g", Frame: "Boss frame", Track: "研发", Priority: "high", OwnerAgentID: f.leaderA,
	})
	if err != nil {
		t.Fatalf("BossCreateIssue: %v", err)
	}
	if created.Status != shared.IssueDraft || created.OwnerAgentID != f.leaderA || created.Number != 1 {
		t.Fatalf("Boss created issue = %+v", created)
	}
	cosNotices := issueT2NoticePayloads(t, env, f.cosID)
	cosCreate := issueT2FindNotice(cosNotices, "Boss 创建了 issue #1『Boss 新建』")
	if cosCreate == nil || cosCreate["projectId"] != f.p1 || cosCreate["projectName"] != "项目一" || cosCreate["issueId"] != created.ID {
		t.Fatalf("CoS create notice = %v (all %v)", cosCreate, cosNotices)
	}
	if fields, _ := cosCreate["fields"].([]any); len(fields) == 0 {
		t.Fatalf("CoS create notice fields = %v", cosCreate["fields"])
	}
	leaderNotices := issueT2NoticePayloads(t, env, f.leaderA)
	leaderCreate := issueT2FindNotice(leaderNotices, "CoS 把 issue #1『Boss 新建』交给你负责")
	if leaderCreate == nil || leaderCreate["projectId"] != f.p1 {
		t.Fatalf("leader create notice = %v (all %v)", leaderCreate, leaderNotices)
	}
	if other := issueT2FindNotice(issueT2NoticePayloads(t, env, f.leaderB), "Boss 新建"); other != nil {
		t.Fatalf("unrelated leader got issue create notice: %v", other)
	}

	// CoS tool write does not add work.changed notices.
	cosBefore := len(issueT2NoticePayloads(t, env, f.cosID))
	leaderBefore := len(issueT2NoticePayloads(t, env, f.leaderA))
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{
		"issueId": created.ID, "title": "CoS 改标题",
	}); toolErr != nil {
		t.Fatalf("cos update: %v", toolErr)
	}
	if len(issueT2NoticePayloads(t, env, f.cosID)) != cosBefore || len(issueT2NoticePayloads(t, env, f.leaderA)) != leaderBefore {
		t.Fatalf("CoS tool write sent work.changed notice")
	}

	// Boss PATCH priority+Frame+title notifies CoS with fields and the
	// responsible leader with the short phrase; tool/other paths unchanged.
	newTitle := "Boss 改后"
	priorityLow := "low"
	newFrame := "Boss 改 Frame"
	updated, err := env.app.BossUpdateIssue(f.ctx, created.ID, IssuePatchInput{
		Title: &newTitle, Priority: &priorityLow, Frame: &newFrame,
	})
	if err != nil {
		t.Fatalf("BossUpdateIssue: %v", err)
	}
	if updated.Title != newTitle || updated.Priority != "low" || updated.Frame != newFrame {
		t.Fatalf("Boss updated = %+v", updated)
	}
	cosUpdate := issueT2FindNotice(issueT2NoticePayloads(t, env, f.cosID), fmt.Sprintf("Boss 改了 issue #%d『%s』", created.Number, newTitle))
	if cosUpdate == nil {
		t.Fatalf("CoS update notice missing")
	}
	if msg := cosUpdate["message"].(string); !strings.Contains(msg, "优先级") || !strings.Contains(msg, "Frame") || !strings.Contains(msg, "标题") {
		t.Fatalf("CoS update notice message = %q", msg)
	}
	leaderUpdate := issueT2FindNotice(issueT2NoticePayloads(t, env, f.leaderA), fmt.Sprintf("你手上的 issue #%d『%s』改了", created.Number, newTitle))
	if leaderUpdate == nil {
		t.Fatalf("leader update notice missing")
	}
	// Failed Boss write: no notice, audit, or SSE.
	cosBefore = len(issueT2NoticePayloads(t, env, f.cosID))
	leaderBefore = len(issueT2NoticePayloads(t, env, f.leaderA))
	auditBefore := len(issueT2Audits(t, env, created.ID))
	eventBefore := env.app.Bus().LastID()
	badStatus := shared.IssueAccepted
	if _, err := env.app.BossUpdateIssue(f.ctx, created.ID, IssuePatchInput{Status: &badStatus}); err == nil {
		t.Fatalf("Boss accepted update succeeded")
	}
	if len(issueT2NoticePayloads(t, env, f.cosID)) != cosBefore || len(issueT2NoticePayloads(t, env, f.leaderA)) != leaderBefore {
		t.Fatalf("failed Boss write sent notices")
	}
	if len(issueT2Audits(t, env, created.ID)) != auditBefore || len(issueT2Events(t, env, eventBefore, "issue.updated", created.ID)) != 0 {
		t.Fatalf("failed Boss write wrote audit or SSE")
	}
	// Boss owner change notifies new owner (not old), with CoS notice too.
	newOwner := f.leaderB
	if _, err := env.app.BossUpdateIssue(f.ctx, created.ID, IssuePatchInput{OwnerAgentID: &newOwner}); err != nil {
		t.Fatalf("Boss owner change: %v", err)
	}
	if issueT2FindNotice(issueT2NoticePayloads(t, env, f.leaderB), fmt.Sprintf("你手上的 issue #%d", created.Number)) == nil {
		t.Fatalf("new owner leader got no Boss notice")
	}
	if got := len(issueT2NoticePayloads(t, env, f.leaderA)); got != leaderBefore {
		t.Fatalf("old owner got extra notice on reassignment: %d -> %d", leaderBefore, got)
	}

	// Changes feed on a fresh issue with known sequence.
	changesIssue := f.create(t, map[string]any{"projectId": f.p1, "title": "变更流", "ownerAgentId": f.leaderA})
	changesID := changesIssue["id"].(string)
	number := int(changesIssue["number"].(float64))
	// Project audit must not appear in issue changes.
	if _, err := env.updateProjectAsBoss(t, map[string]any{"projectId": f.p1, "description": "项目描述变更"}); err != nil {
		t.Fatalf("project update for audit noise: %v", err)
	}
	f.update(t, changesID, map[string]any{"priority": "high"})
	if _, toolErr := env.callToolFull(f.leaderA, "issue_update", map[string]any{"issueId": changesID, "frame": "leader frame"}); toolErr != nil {
		t.Fatalf("leader frame update: %v", toolErr)
	}
	taskOut, toolErr := env.callTool(f.leaderA, "task_create", map[string]any{"issueId": changesID, "title": "任务一"})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID := taskOut.(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(f.leaderA, "task_status", map[string]any{"taskId": taskID, "status": shared.TaskDone}); toolErr != nil {
		t.Fatalf("task_status done: %v", toolErr)
	}
	if _, err := env.app.BossUpdateIssue(f.ctx, changesID, IssuePatchInput{Title: &newTitle}); err != nil {
		t.Fatalf("Boss title update: %v", err)
	}
	medium := "medium"
	if _, err := env.app.BossUpdateIssue(f.ctx, changesID, IssuePatchInput{Priority: &medium}); err != nil {
		t.Fatalf("Boss priority update: %v", err)
	}

	changes, err := env.app.BossIssueChanges(f.ctx, changesID, 0)
	if err != nil {
		t.Fatalf("BossIssueChanges: %v", err)
	}
	hasSummary := func(want string) bool {
		for _, c := range changes {
			if strings.Contains(c.Summary, want) {
				return true
			}
		}
		return false
	}
	for _, want := range []string{
		fmt.Sprintf("CoS 把 #%d 的优先级改成高", number),
		"Leader A 更新了 Frame",
		fmt.Sprintf("创建了 #%d 的任务『任务一』", number),
		fmt.Sprintf("状态改成完成"),
		fmt.Sprintf("Boss 把 #%d 的标题改成『%s』", number, newTitle),
		fmt.Sprintf("Boss 把 #%d 的优先级改成中", number),
	} {
		if !hasSummary(want) {
			t.Fatalf("changes missing summary %q: %+v", want, changes)
		}
	}
	foundBoss, foundCos, foundLeader, foundDetail := false, false, false, false
	for i, c := range changes {
		if i > 0 && changes[i-1].ID <= c.ID {
			t.Fatalf("changes not newest-first at %d: %+v", i, changes)
		}
		if c.Action == "project.update" {
			t.Fatalf("project audit leaked into issue changes: %+v", c)
		}
		if c.IsBoss {
			foundBoss = true
			if c.ActorID != shared.BossMemberID || c.ActorName != "Boss" || c.ActorRole != shared.RoleBoss {
				t.Fatalf("Boss change actor = %+v", c)
			}
		}
		if c.ActorID == f.cosID {
			foundCos = true
			if c.ActorRole != shared.RoleCoS || c.Summary == "" {
				t.Fatalf("CoS change actor = %+v", c)
			}
		}
		if c.ActorID == f.leaderA {
			foundLeader = true
			if c.ActorName != "Leader A" || c.ActorRole != shared.RoleLeader {
				t.Fatalf("leader change actor = %+v", c)
			}
		}
		if c.Action == "issue.update" && len(c.Detail) > 0 {
			foundDetail = true
		}
	}
	if !foundBoss || !foundCos || !foundLeader || !foundDetail {
		t.Fatalf("change actors/detail flags boss=%v cos=%v leader=%v detail=%v changes=%+v", foundBoss, foundCos, foundLeader, foundDetail, changes)
	}
	limited, err := env.app.BossIssueChanges(f.ctx, changesID, 2)
	if err != nil || len(limited) != 2 || limited[0].ID != changes[0].ID || limited[1].ID != changes[1].ID {
		t.Fatalf("limited changes = %+v err=%v", limited, err)
	}

	// Cancel + archive/unarchive + reopen appear with Chinese summaries.
	if _, err := env.app.BossCancelIssue(f.ctx, changesID, "不需要了"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	truth := true
	if _, err := env.app.BossUpdateIssue(f.ctx, changesID, IssuePatchInput{Archived: &truth}); err != nil {
		t.Fatalf("archive cancelled: %v", err)
	}
	falseValue := false
	if _, err := env.app.BossUpdateIssue(f.ctx, changesID, IssuePatchInput{Archived: &falseValue}); err != nil {
		t.Fatalf("unarchive: %v", err)
	}
	if _, err := env.app.BossReopenIssue(f.ctx, changesID); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	changes, err = env.app.BossIssueChanges(f.ctx, changesID, 0)
	if err != nil {
		t.Fatalf("changes after lifecycle: %v", err)
	}
	for _, want := range []string{
		fmt.Sprintf("Boss 取消了 issue #%d", number),
		fmt.Sprintf("Boss 归档了 issue #%d", number),
		fmt.Sprintf("Boss 取消归档了 issue #%d", number),
		fmt.Sprintf("Boss 重新打开了 issue #%d", number),
	} {
		if !hasSummary(want) {
			t.Fatalf("changes missing lifecycle summary %q: %+v", want, changes)
		}
	}
}

// TestIssueT2StrictArgsNoSideEffects covers strict work-tool argument keys:
// issue_update rejects unknown/alias keys (snake_case, case variants,
// acceptance/constraints, arbitrary) with BAD_ARG naming them, and Leader
// known extra fields (even empty/null) with FORBIDDEN as a whole call. No
// path may write state, audit rows, SSE or work.changed notices. Same-family
// work tools also reject unknown keys instead of silently dropping them.
func TestIssueT2StrictArgsNoSideEffects(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	created := f.create(t, map[string]any{"projectId": f.p1, "title": "strict-args", "ownerAgentId": f.leaderA})
	issueID := created["id"].(string)
	before := f.stored(t, issueID)
	auditTotal := func() int {
		t.Helper()
		var n int
		if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
			t.Fatalf("count audit_log: %v", err)
		}
		return n
	}
	projectIssueCount := func() int {
		t.Helper()
		list, err := env.store.ListIssues(f.ctx, f.p1)
		if err != nil {
			t.Fatalf("list issues: %v", err)
		}
		return len(list)
	}
	auditBefore := auditTotal()
	eventBefore := env.app.Bus().LastID()
	cosNoticesBefore := len(issueT2NoticePayloads(t, env, f.cosID))
	leaderNoticesBefore := len(issueT2NoticePayloads(t, env, f.leaderA))
	issuesBefore := projectIssueCount()

	for _, tc := range []struct {
		name  string
		actor string
		args  map[string]any
		code  string
		msg   string
	}{
		{"leader snake owner", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "owner_agent_id": f.leaderB}, shared.CodeBadArg, "owner_agent_id"},
		{"leader upper owner", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "OWNERAGENTID": f.leaderB}, shared.CodeBadArg, "OWNERAGENTID"},
		{"leader mixed owner", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "OwnerAgentId": f.leaderB}, shared.CodeBadArg, "OwnerAgentId"},
		{"leader acceptance", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "acceptance": "legacy"}, shared.CodeBadArg, "acceptance"},
		{"leader constraints", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "constraints": "legacy"}, shared.CodeBadArg, "constraints"},
		{"leader bogus", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "bogusKey": true}, shared.CodeBadArg, "bogusKey"},
		{"leader known title", f.leaderA, map[string]any{"issueId": issueID, "title": "hijack"}, shared.CodeForbidden, ""},
		{"leader frame + ownerAgentId", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "ownerAgentId": f.leaderB}, shared.CodeForbidden, ""},
		{"leader frame + ownerAgentId null", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "ownerAgentId": nil}, shared.CodeForbidden, ""},
		{"leader frame + title null", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "title": nil}, shared.CodeForbidden, ""},
		{"leader frame + status null", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "status": nil}, shared.CodeForbidden, ""},
		{"leader frame + archived false", f.leaderA, map[string]any{"issueId": issueID, "frame": "X", "archived": false}, shared.CodeForbidden, ""},
		{"cos snake owner", f.cosID, map[string]any{"issueId": issueID, "owner_agent_id": f.leaderB}, shared.CodeBadArg, "owner_agent_id"},
		{"cos upper owner", f.cosID, map[string]any{"issueId": issueID, "OWNERAGENTID": f.leaderB}, shared.CodeBadArg, "OWNERAGENTID"},
		{"cos acceptance", f.cosID, map[string]any{"issueId": issueID, "acceptance": "legacy"}, shared.CodeBadArg, "acceptance"},
		{"cos constraints", f.cosID, map[string]any{"issueId": issueID, "constraints": "legacy"}, shared.CodeBadArg, "constraints"},
		{"cos unknown", f.cosID, map[string]any{"issueId": issueID, "bogus": 1}, shared.CodeBadArg, "bogus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, toolErr := env.callTool(tc.actor, "issue_update", tc.args)
			if toolErr == nil || toolErr.Code != tc.code {
				t.Fatalf("issue_update %s = %v, want %s", tc.name, toolErr, tc.code)
			}
			if tc.msg != "" && !strings.Contains(toolErr.Message, tc.msg) {
				t.Fatalf("issue_update %s message = %q, want containing %q", tc.name, toolErr.Message, tc.msg)
			}
		})
	}

	// Same-family work tools reject unknown/alias argument keys before any
	// lookup/write instead of silently dropping them.
	for _, tc := range []struct {
		name  string
		tool  string
		actor string
		args  map[string]any
		key   string
	}{
		{"issue_create alias", "issue_create", f.cosID, map[string]any{"projectId": f.p1, "title": "bad-create", "owner_agent_id": f.leaderB}, "owner_agent_id"},
		{"issue_list unknown", "issue_list", f.worker, map[string]any{"projectId": f.p1, "bogus": true}, "bogus"},
		{"issue_read unknown", "issue_read", f.worker, map[string]any{"issueId": issueID, "extra": true}, "extra"},
		{"project_read unknown", "project_read", f.leaderA, map[string]any{"projectId": f.p1, "bogus": true}, "bogus"},
		{"task_create alias", "task_create", f.leaderA, map[string]any{"issueId": issueID, "title": "bad-task", "owner_agent_id": f.worker}, "owner_agent_id"},
	} {
		_, toolErr := env.callTool(tc.actor, tc.tool, tc.args)
		if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "unknown argument(s)") || !strings.Contains(toolErr.Message, tc.key) {
			t.Fatalf("%s: want BAD_ARG naming %q, got %v", tc.name, tc.key, toolErr)
		}
	}

	if after := f.stored(t, issueID); !reflect.DeepEqual(before, after) {
		t.Fatalf("rejected strict calls changed issue:\nbefore=%+v\nafter=%+v", before, after)
	}
	if got := auditTotal(); got != auditBefore {
		t.Fatalf("rejected strict calls wrote audit rows: %d -> %d", auditBefore, got)
	}
	// Rejected strict-arg calls must not publish SSE for the objects they
	// touch. The global Bus().LastID() counter is not a safe probe: the
	// fixture's spawned worker completes its runtime ready handshake
	// asynchronously (agent.status with reason=ready), so under load an
	// unrelated background event can land while the rejected calls run
	// (observed: bus 9 -> 10 carrying agent.status ready for "Dev").
	// Assert on the issue/project/task event families instead — those are the
	// only SSE events an accepted issue_update/issue_create/task_create could
	// have produced.
	for _, typ := range []string{"issue.updated", "project.updated", "task.updated"} {
		if evs := issueT2Events(t, env, eventBefore, typ, ""); len(evs) != 0 {
			t.Fatalf("rejected strict calls published %s: %v", typ, evs)
		}
	}
	if got := len(issueT2NoticePayloads(t, env, f.cosID)); got != cosNoticesBefore {
		t.Fatalf("rejected strict calls sent CoS notices: %d -> %d", cosNoticesBefore, got)
	}
	if got := len(issueT2NoticePayloads(t, env, f.leaderA)); got != leaderNoticesBefore {
		t.Fatalf("rejected strict calls sent Leader notices: %d -> %d", leaderNoticesBefore, got)
	}
	if got := projectIssueCount(); got != issuesBefore {
		t.Fatalf("rejected strict issue_create changed issue count: %d -> %d", issuesBefore, got)
	}
}

// TestIssueT2CancelClosedAtAndReopen covers point 3: cancelling an
// accepted/closed issue (Boss cancel, Boss PATCH, CoS issue_update) refreshes
// closed_at to the new cancellation time; reopening clears closed_at.
func TestIssueT2CancelClosedAtAndReopen(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	oldClosed := "2020-01-01T00:00:00Z"
	seedTerminal := func(title, status string) string {
		t.Helper()
		created := f.create(t, map[string]any{"projectId": f.p1, "title": title, "ownerAgentId": f.leaderA})
		id := created["id"].(string)
		if err := env.store.SetIssueStatus(f.ctx, id, status, oldClosed, oldClosed); err != nil {
			t.Fatalf("seed %s %s: %v", title, status, err)
		}
		got := f.stored(t, id)
		if got.Status != status || got.ClosedAt != oldClosed {
			t.Fatalf("seed %s = %+v, want status=%s closedAt=%s", title, got, status, oldClosed)
		}
		return id
	}
	assertFreshCancel := func(label string, got shared.Issue) {
		t.Helper()
		if got.Status != shared.IssueCancelled {
			t.Fatalf("%s status = %q, want cancelled", label, got.Status)
		}
		if got.ClosedAt == "" || got.ClosedAt == oldClosed {
			t.Fatalf("%s closedAt = %q, want refreshed (old=%q)", label, got.ClosedAt, oldClosed)
		}
		stored := f.stored(t, got.ID)
		if stored.Status != shared.IssueCancelled || stored.ClosedAt != got.ClosedAt {
			t.Fatalf("%s stored = %+v, want cancelled closedAt=%q", label, stored, got.ClosedAt)
		}
	}

	// 1) Boss cancel: accepted -> cancelled refreshes closed_at.
	acceptedBossCancel := seedTerminal("accepted-boss-cancel", shared.IssueAccepted)
	res, err := env.app.BossCancelIssue(f.ctx, acceptedBossCancel, "cancel accepted")
	if err != nil {
		t.Fatalf("BossCancelIssue accepted: %v", err)
	}
	assertFreshCancel("BossCancelIssue accepted", res)

	// 2) Boss PATCH status cancelled: closed -> cancelled refreshes closed_at.
	closedPatchCancel := seedTerminal("closed-patch-cancel", shared.IssueClosed)
	cancelStatus := shared.IssueCancelled
	res, err = env.app.BossUpdateIssue(f.ctx, closedPatchCancel, IssuePatchInput{Status: &cancelStatus})
	if err != nil {
		t.Fatalf("BossUpdateIssue closed->cancelled: %v", err)
	}
	assertFreshCancel("BossUpdateIssue closed->cancelled", res)

	// 3) CoS issue_update status=cancelled: accepted -> cancelled refreshes closed_at.
	acceptedCosCancel := seedTerminal("accepted-cos-cancel", shared.IssueAccepted)
	cosOut, toolErr := env.callToolFull(f.cosID, "issue_update", map[string]any{
		"issueId": acceptedCosCancel, "status": shared.IssueCancelled,
	})
	if toolErr != nil {
		t.Fatalf("cos issue_update accepted->cancelled: %v", toolErr)
	}
	cosMap := cosOut.(map[string]any)
	if cosMap["status"] != shared.IssueCancelled {
		t.Fatalf("cos cancel result status = %v", cosMap["status"])
	}
	assertFreshCancel("CoS issue_update accepted->cancelled", f.stored(t, acceptedCosCancel))
	// CoS issue_update reopen cancelled -> in_progress also clears closed_at.
	if _, toolErr := env.callToolFull(f.cosID, "issue_update", map[string]any{
		"issueId": acceptedCosCancel, "status": shared.IssueInProgress,
	}); toolErr != nil {
		t.Fatalf("cos issue_update cancelled->in_progress: %v", toolErr)
	}
	if stored := f.stored(t, acceptedCosCancel); stored.Status != shared.IssueInProgress || stored.ClosedAt != "" {
		t.Fatalf("cos issue_update reopen stored = %+v, want in_progress + empty closedAt", stored)
	}

	// 4) Reopen cancelled -> ready clears closed_at (#71: Boss reopen goes to ready).
	reopened, err := env.app.BossReopenIssue(f.ctx, acceptedBossCancel)
	if err != nil {
		t.Fatalf("BossReopenIssue cancelled: %v", err)
	}
	if reopened.Status != shared.IssueReady || reopened.ClosedAt != "" {
		t.Fatalf("reopen cancelled = %+v, want ready + empty closedAt", reopened)
	}
	if stored := f.stored(t, acceptedBossCancel); stored.Status != shared.IssueReady || stored.ClosedAt != "" {
		t.Fatalf("reopen cancelled stored = %+v, want ready + empty closedAt", stored)
	}

	// 5) Reopen accepted -> ready clears closed_at.
	acceptedReopen := seedTerminal("accepted-reopen-clear", shared.IssueAccepted)
	reopenedAccepted, err := env.app.BossReopenIssue(f.ctx, acceptedReopen)
	if err != nil {
		t.Fatalf("BossReopenIssue accepted: %v", err)
	}
	if reopenedAccepted.Status != shared.IssueReady || reopenedAccepted.ClosedAt != "" {
		t.Fatalf("reopen accepted = %+v, want ready + empty closedAt", reopenedAccepted)
	}
	if stored := f.stored(t, acceptedReopen); stored.Status != shared.IssueReady || stored.ClosedAt != "" {
		t.Fatalf("reopen accepted stored = %+v, want ready + empty closedAt", stored)
	}

	// 6) An already-cancelled issue's closed_at stays pinned when a later
	// non-status update (title) happens.
	cancelled := seedTerminal("cancelled-title", shared.IssueCancelled)
	edited := f.update(t, cancelled, map[string]any{"title": "cancelled-title-updated"})
	if edited["status"] != shared.IssueCancelled {
		t.Fatalf("cancelled title update status = %v", edited["status"])
	}
	if stored := f.stored(t, cancelled); stored.Status != shared.IssueCancelled || stored.ClosedAt != oldClosed {
		t.Fatalf("already cancelled title update changed closedAt: %+v", stored)
	}
}
