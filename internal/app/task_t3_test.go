package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

type t3TaskFixture struct {
	t       *testing.T
	ctx     context.Context
	env     *appEnv
	p1, p2  string
	leaderA string
	leaderB string
	cos     string
	workerA string
	workerB string
	issueA  string // p1, owned by leader A
	issueB  string // p1, owned by leader B
	issueP2 string // p2, owned by leader A
}

func newT3TaskFixture(t *testing.T) *t3TaskFixture {
	t.Helper()
	env := newAppEnv(t)
	ctx := context.Background()
	leaderA, _, _ := env.createLeader("Leader A")
	leaderB, _, _ := env.createLeader("Leader B")
	cosID, _ := env.seedCoS()
	workerA, _, _ := env.spawnWorker(leaderA, map[string]any{"name": "Worker A"})
	workerB, _, _ := env.spawnWorker(leaderB, map[string]any{"name": "Worker B"})
	for _, id := range []string{workerA, workerB} {
		if err := env.store.UpdateAgentStatus(ctx, id, shared.AgentIdle, "sess-t3", nowString()); err != nil {
			t.Fatalf("make worker %s runnable: %v", id, err)
		}
	}
	p1, toolErr := env.createProjectAsBoss(t, map[string]any{
		"name": "Task T3 One", "description": "first project",
		"repoUrl": "https://example.invalid/t3-one.git", "defaultBranch": "main",
	})
	if toolErr != nil {
		t.Fatalf("create project p1: %v", toolErr)
	}
	p2, toolErr := env.createProjectAsBoss(t, map[string]any{
		"name": "Task T3 Two", "description": "second project",
		"repoUrl": "https://example.invalid/t3-two.git", "defaultBranch": "main",
	})
	if toolErr != nil {
		t.Fatalf("create project p2: %v", toolErr)
	}
	f := &t3TaskFixture{
		t: t, ctx: ctx, env: env,
		p1: p1.(map[string]any)["id"].(string), p2: p2.(map[string]any)["id"].(string),
		leaderA: leaderA, leaderB: leaderB, cos: cosID, workerA: workerA, workerB: workerB,
	}
	f.issueA = f.createIssue(leaderA, f.p1, "issue A")
	f.issueB = f.createIssue(leaderB, f.p1, "issue B")
	f.issueP2 = f.createIssue(leaderA, f.p2, "issue P2")
	return f
}

func (f *t3TaskFixture) createIssue(actor, projectID, title string) string {
	f.t.Helper()
	out, toolErr := f.env.issueCreateLegacy(actor, map[string]any{
		"projectId": projectID, "title": title, "goal": "goal-" + title,
	})
	if toolErr != nil {
		f.t.Fatalf("issue_create(%s): %v", title, toolErr)
	}
	return out.(map[string]any)["id"].(string)
}

func (f *t3TaskFixture) storedTask(id string) shared.Task {
	f.t.Helper()
	task, found, err := f.env.store.GetTask(f.ctx, id)
	if err != nil || !found {
		f.t.Fatalf("get task %s: found=%v err=%v", id, found, err)
	}
	return task
}

func (f *t3TaskFixture) createTask(actor, issueID, title string, extra map[string]any) map[string]any {
	f.t.Helper()
	args := map[string]any{"issueId": issueID, "title": title}
	for k, v := range extra {
		args[k] = v
	}
	out, toolErr := f.env.callToolFull(actor, "task_create", args)
	if toolErr != nil {
		f.t.Fatalf("task_create(%s): %v", title, toolErr)
	}
	return out.(map[string]any)
}

func (f *t3TaskFixture) auditCount(action, target string) int {
	f.t.Helper()
	return len(truthAuditDetails(f.t, f.env, action, target))
}

func (f *t3TaskFixture) taskEvents(before int64, issueID string) []map[string]any {
	f.t.Helper()
	return issueT2Events(f.t, f.env, before, "task.updated", issueID)
}

func TestTaskT3ModelNumberingReadAndValidation(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env

	// Per-project task numbering starts at 1 even across issues of the same
	// project; different projects each start at 1.
	first := f.createTask(f.leaderA, f.issueA, "first task", map[string]any{
		"completionCriteria": "tests green", "brief": "## Brief\n\nDo it.", "branch": "feat/t3-first",
	})
	firstID := first["id"].(string)
	if first["number"].(float64) != 1 || first["issueId"] != f.issueA ||
		first["completionCriteria"] != "tests green" || first["brief"] != "## Brief\n\nDo it." ||
		first["branch"] != "feat/t3-first" || first["status"] != shared.TaskBacklog ||
		first["ownerAgentId"] != f.leaderA || first["dependsOn"] != "[]" {
		t.Fatalf("first task create = %v", first)
	}
	second := f.createTask(f.leaderB, f.issueB, "second task", map[string]any{
		"dependsOn": []string{firstID}, "description": "legacy desc",
	})
	secondID := second["id"].(string)
	if second["number"].(float64) != 2 || second["description"] != "legacy desc" {
		t.Fatalf("second task create = %v", second)
	}
	deps, _ := second["dependsOnIds"].([]any)
	if len(deps) != 1 || deps[0] != firstID {
		t.Fatalf("second task dependsOnIds = %v", second["dependsOnIds"])
	}
	p2First := f.createTask(f.leaderA, f.issueP2, "p2 task", nil)
	if p2First["number"].(float64) != 1 {
		t.Fatalf("p2 task number = %v, want 1", p2First["number"])
	}
	third := f.createTask(f.leaderA, f.issueA, "third task", nil)
	if third["number"].(float64) != 3 {
		t.Fatalf("third task number = %v, want 3", third["number"])
	}

	// task_read is readable by any role, keeps task fields at the top level,
	// and attaches project, Playbook metadata (starter fallback counted, full
	// text only with includePlaybook=true) and owning issue.
	readAny, toolErr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": secondID})
	if toolErr != nil {
		t.Fatalf("task_read by worker: %v", toolErr)
	}
	read := readAny.(map[string]any)
	if read["id"] != secondID || read["number"].(float64) != 2 || read["completionCriteria"] != "" ||
		read["brief"] != "" || read["description"] != "legacy desc" || read["dependsOn"] != `["`+firstID+`"]` {
		t.Fatalf("task_read task fields = %v", read)
	}
	if _, has := read["stale"]; !has {
		t.Fatalf("task_read missing derived stale flag: %v", read)
	}
	readDeps, _ := read["dependsOnIds"].([]any)
	if len(readDeps) != 1 || readDeps[0] != firstID {
		t.Fatalf("task_read dependsOnIds = %v", read["dependsOnIds"])
	}
	project := read["project"].(map[string]any)
	if project["id"] != f.p1 || project["name"] != "Task T3 One" || project["description"] != "first project" ||
		project["repoUrl"] != "https://example.invalid/t3-one.git" || project["defaultBranch"] != "main" {
		t.Fatalf("task_read project = %v", project)
	}
	if read["playbook"] != "" {
		t.Fatalf("task_read default should not inline playbook: %q", read["playbook"])
	}
	pbInfo, _ := read["playbookInfo"].(map[string]any)
	if pbInfo["projectId"] != f.p1 || pbInfo["available"] != true || pbInfo["included"] != false ||
		int(pbInfo["bytes"].(float64)) != len(work.ApplyStarterPlaybookContent("")) {
		t.Fatalf("task_read default playbookInfo = %v", pbInfo)
	}
	readPB, toolErr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": secondID, "includePlaybook": true})
	if toolErr != nil {
		t.Fatalf("task_read includePlaybook: %v", toolErr)
	}
	readPBMap := readPB.(map[string]any)
	if readPBMap["playbook"] != work.ApplyStarterPlaybookContent("") {
		t.Fatalf("task_read includePlaybook starter fallback = %q", readPBMap["playbook"])
	}
	if info := readPBMap["playbookInfo"].(map[string]any); info["included"] != true {
		t.Fatalf("task_read includePlaybook playbookInfo = %v", info)
	}
	issueSummary := read["issue"].(map[string]any)
	if issueSummary["id"] != f.issueB || issueSummary["title"] != "issue B" ||
		issueSummary["ownerAgentId"] != f.leaderB || issueSummary["ownerStatus"] != "active" ||
		issueSummary["taskTotal"].(float64) != 1 || issueSummary["taskDone"].(float64) != 0 {
		t.Fatalf("task_read issue summary = %v", issueSummary)
	}

	// A configured Playbook is reported by metadata by default and returned in
	// full (not the starter fallback) when includePlaybook=true.
	customPlaybook := "# Team Playbook\n\n**Goal:** custom"
	if _, toolErr := env.callTool(f.cos, "playbook_update", map[string]any{
		"projectId": f.p1, "content": customPlaybook,
	}); toolErr != nil {
		t.Fatalf("playbook_update: %v", toolErr)
	}
	readCustom, toolErr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": secondID})
	if toolErr != nil {
		t.Fatalf("task_read custom playbook: %v", toolErr)
	}
	if readCustom.(map[string]any)["playbook"] != "" {
		t.Fatalf("task_read custom playbook should not inline by default: %q", readCustom.(map[string]any)["playbook"])
	}
	if info := readCustom.(map[string]any)["playbookInfo"].(map[string]any); int(info["bytes"].(float64)) != len(customPlaybook) || info["included"] != false {
		t.Fatalf("task_read custom playbookInfo = %v", info)
	}
	readCustomPB, toolErr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": secondID, "includePlaybook": true})
	if toolErr != nil {
		t.Fatalf("task_read custom playbook includePlaybook: %v", toolErr)
	}
	if got := readCustomPB.(map[string]any)["playbook"]; got != customPlaybook {
		t.Fatalf("task_read custom playbook = %q", got)
	}

	// task_list contains the new fields / dependence projection.
	listed, toolErr := env.callToolFull(f.workerA, "task_list", map[string]any{"issueId": f.issueB})
	if toolErr != nil {
		t.Fatalf("task_list: %v", toolErr)
	}
	tasks := listed.(map[string]any)["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("task_list len = %d, want 1", len(tasks))
	}
	listedTask := tasks[0].(map[string]any)
	if listedTask["id"] != secondID || listedTask["number"].(float64) != 2 || listedTask["description"] != "legacy desc" {
		t.Fatalf("task_list task = %v", listedTask)
	}
	if lstDeps, _ := listedTask["dependsOnIds"].([]any); len(lstDeps) != 1 || lstDeps[0] != firstID {
		t.Fatalf("task_list dependsOnIds = %v", listedTask["dependsOnIds"])
	}

	// issue_read tasks projection carries the new task fields too.
	issueRead, toolErr := env.callToolFull(f.workerA, "issue_read", map[string]any{"issueId": f.issueA})
	if toolErr != nil {
		t.Fatalf("issue_read: %v", toolErr)
	}
	issueTasks := issueRead.(map[string]any)["tasks"].([]any)
	if len(issueTasks) != 2 {
		t.Fatalf("issue_read tasks len = %d, want 2", len(issueTasks))
	}
	var issueFirst map[string]any
	for _, raw := range issueTasks {
		m := raw.(map[string]any)
		if m["id"] == firstID {
			issueFirst = m
		}
	}
	if issueFirst == nil || issueFirst["number"].(float64) != 1 || issueFirst["completionCriteria"] != "tests green" ||
		issueFirst["brief"] != "## Brief\n\nDo it." {
		t.Fatalf("issue_read task projection = %v", issueFirst)
	}

	// dependsOn validation: missing, duplicate, cross-project, and self.
	beforeTasks := len(mustListTasks(t, env, f.issueA))
	beforeEvent := env.app.Bus().LastID()
	beforeAuditRows := countAllAudits(t, env)
	badDepCases := []struct {
		name string
		args map[string]any
	}{
		{"missing", map[string]any{"issueId": f.issueA, "title": "dep missing", "dependsOn": []string{"task_missing"}}},
		{"duplicate", map[string]any{"issueId": f.issueA, "title": "dep dup", "dependsOn": []string{firstID, firstID}}},
		{"cross-project", map[string]any{"issueId": f.issueA, "title": "dep cross", "dependsOn": []string{p2First["id"].(string)}}},
	}
	for _, tc := range badDepCases {
		if _, toolErr := env.callTool(f.leaderA, "task_create", tc.args); toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("task_create dependsOn %s: want BAD_ARG, got %v", tc.name, toolErr)
		}
	}
	if got := len(mustListTasks(t, env, f.issueA)); got != beforeTasks {
		t.Fatalf("invalid dependsOn created tasks: %d -> %d", beforeTasks, got)
	}
	if got := countAllAudits(t, env); got != beforeAuditRows {
		t.Fatalf("invalid dependsOn wrote audits: %d -> %d", beforeAuditRows, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("invalid dependsOn published events: %v", evs)
	}
	beforeEvent = env.app.Bus().LastID()
	beforeAuditRows = countAllAudits(t, env)
	if _, toolErr := env.callTool(f.leaderA, "task_update", map[string]any{
		"taskId": firstID, "dependsOn": []string{firstID},
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("task_update self dependency: want BAD_ARG, got %v", toolErr)
	}
	if got := len(mustListTasks(t, env, f.issueA)); got != beforeTasks {
		t.Fatalf("self dependency changed tasks: %d", got)
	}
	if got := countAllAudits(t, env); got != beforeAuditRows {
		t.Fatalf("self dependency wrote audits: %d -> %d", beforeAuditRows, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("self dependency published events: %v", evs)
	}

	// Brief/completionCriteria length limits on create and update.
	longText := strings.Repeat("x", work.DescriptionMaxLen+1)
	beforeEvent = env.app.Bus().LastID()
	beforeAuditRows = countAllAudits(t, env)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"brief-create", map[string]any{"issueId": f.issueA, "title": "too-long-brief", "brief": longText}},
		{"criteria-create", map[string]any{"issueId": f.issueA, "title": "too-long-criteria", "completionCriteria": longText}},
	} {
		if _, toolErr := env.callTool(f.leaderA, "task_create", tc.args); toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("task_create %s: want BAD_ARG, got %v", tc.name, toolErr)
		}
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"brief-update", map[string]any{"taskId": firstID, "brief": longText}},
		{"criteria-update", map[string]any{"taskId": firstID, "completionCriteria": longText}},
	} {
		if _, toolErr := env.callTool(f.leaderA, "task_update", tc.args); toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("task_update %s: want BAD_ARG, got %v", tc.name, toolErr)
		}
	}
	if got := len(mustListTasks(t, env, f.issueA)); got != beforeTasks {
		t.Fatalf("length validation changed tasks: %d -> %d", beforeTasks, got)
	}
	if got := countAllAudits(t, env); got != beforeAuditRows {
		t.Fatalf("length validation wrote audits: %d -> %d", beforeAuditRows, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("length validation published events: %v", evs)
	}
	if got := f.storedTask(firstID); got.Brief != "## Brief\n\nDo it." || got.CompletionCriteria != "tests green" {
		t.Fatalf("length validation changed task: %+v", got)
	}

	// Malformed stored depends_on is tolerated on reads (no dependsOnIds).
	if _, err := env.db.Exec(`UPDATE tasks SET depends_on = 'not-json' WHERE id = ?`, secondID); err != nil {
		t.Fatalf("corrupt task depends_on: %v", err)
	}
	corruptRead, toolErr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": secondID})
	if toolErr != nil {
		t.Fatalf("task_read malformed dependsOn: %v", toolErr)
	}
	corruptMap := corruptRead.(map[string]any)
	if corruptMap["dependsOn"] != "not-json" || corruptMap["dependsOnIds"] != nil {
		t.Fatalf("task_read malformed dependsOn = %v", corruptMap)
	}
	corruptList, toolErr := env.callToolFull(f.workerA, "task_list", map[string]any{"issueId": f.issueB})
	if toolErr != nil {
		t.Fatalf("task_list malformed dependsOn: %v", toolErr)
	}
	if m := corruptList.(map[string]any)["tasks"].([]any)[0].(map[string]any); m["dependsOnIds"] != nil {
		t.Fatalf("task_list malformed dependsOn = %v", m)
	}
}

func mustListTasks(t *testing.T, env *appEnv, issueID string) []shared.Task {
	t.Helper()
	list, err := env.store.ListTasks(context.Background(), issueID)
	if err != nil {
		t.Fatalf("ListTasks(%s): %v", issueID, err)
	}
	return list
}

func countAllAudits(t *testing.T, env *appEnv) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatalf("count audits: %v", err)
	}
	return n
}

func TestTaskT3PermissionMatrix(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env

	// Leader owns issueA, creates a task; leader B cannot create/update/
	// assign/status/note it (no writes, audits or events).
	taskA := f.createTask(f.leaderA, f.issueA, "leader A task", map[string]any{"branch": "feat/a"})
	taskAID := taskA["id"].(string)
	beforeTasks := len(mustListTasks(t, env, f.issueA))
	beforeAudits := countAllAudits(t, env)
	beforeEvent := env.app.Bus().LastID()
	if _, toolErr := env.callTool(f.leaderB, "task_create", map[string]any{"issueId": f.issueA, "title": "foreign"}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader task_create: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderB, "task_update", map[string]any{"taskId": taskAID, "title": "hijack"}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader task_update: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderB, "task_assign", map[string]any{"taskId": taskAID, "ownerAgentId": f.workerB}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader task_assign: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderB, "task_status", map[string]any{"taskId": taskAID, "status": shared.TaskInProgress}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader task_status: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderB, "task_note", map[string]any{"taskId": taskAID, "text": "hijack note"}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader task_note: want FORBIDDEN, got %v", toolErr)
	}
	if got := len(mustListTasks(t, env, f.issueA)); got != beforeTasks {
		t.Fatalf("foreign leader created task: %d -> %d", beforeTasks, got)
	}
	if got := countAllAudits(t, env); got != beforeAudits {
		t.Fatalf("foreign leader wrote audits: %d -> %d", beforeAudits, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("foreign leader published events: %v", evs)
	}
	if got := f.storedTask(taskAID); got.Title != "leader A task" || got.Status != shared.TaskBacklog || got.OwnerAgentID != f.leaderA {
		t.Fatalf("foreign leader changed task: %+v", got)
	}

	// Niuma cannot create or assign tasks.
	if _, toolErr := env.callTool(f.workerA, "task_create", map[string]any{"issueId": f.issueA, "title": "niuma task"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma task_create: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.workerA, "task_assign", map[string]any{"taskId": taskAID, "ownerAgentId": f.workerA}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma task_assign: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// Leader A owns the issue: any field on its tasks is allowed.
	if _, toolErr := env.callTool(f.leaderA, "task_update", map[string]any{
		"taskId": taskAID, "title": "leader A updated", "brief": "b", "completionCriteria": "c", "status": shared.TaskInProgress,
	}); toolErr != nil {
		t.Fatalf("owner leader task_update fields: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderA, "task_assign", map[string]any{"taskId": taskAID, "ownerAgentId": f.workerA}); toolErr != nil {
		t.Fatalf("owner leader task_assign own niuma: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderA, "task_note", map[string]any{"taskId": taskAID, "text": "owner note"}); toolErr != nil {
		t.Fatalf("owner leader task_note: %v", toolErr)
	}

	// CoS may create/update/assign/status/note on another leader's in-flight
	// issue, and is not blocked by the old in-flight guard.
	beforeInFlight := f.storedTask(taskAID)
	if beforeInFlight.Status != shared.TaskInProgress {
		t.Fatalf("setup task status = %q, want in_progress", beforeInFlight.Status)
	}
	cosCreated, toolErr := env.callTool(f.cos, "task_create", map[string]any{"issueId": f.issueA, "title": "cos on in-flight issue"})
	if toolErr != nil {
		t.Fatalf("cos task_create on leader in-flight issue: %v", toolErr)
	}
	cosTaskID := cosCreated.(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(f.cos, "task_update", map[string]any{"taskId": cosTaskID, "brief": "cos brief", "title": "cos updated"}); toolErr != nil {
		t.Fatalf("cos task_update on leader in-flight issue: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.cos, "task_assign", map[string]any{"taskId": cosTaskID, "ownerAgentId": f.workerB}); toolErr != nil {
		t.Fatalf("cos task_assign to any runnable niuma: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.cos, "task_status", map[string]any{"taskId": cosTaskID, "status": shared.TaskDone, "reason": "cos done"}); toolErr != nil {
		t.Fatalf("cos task_status on leader in-flight issue: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.cos, "task_note", map[string]any{"taskId": cosTaskID, "text": "cos note"}); toolErr != nil {
		t.Fatalf("cos task_note on leader in-flight issue: %v", toolErr)
	}

	// Niuma owner may update only status/branch/mrUrl on its own task; every
	// forbidden field (including explicit empty/null) rejects the entire call
	// and leaves all stored values untouched.
	owned := f.createTask(f.leaderA, f.issueA, "owned work", map[string]any{
		"completionCriteria": "own criteria", "brief": "own brief", "description": "own description",
		"dependsOn": []string{taskAID}, "branch": "feat/initial",
	})
	ownedID := owned["id"].(string)
	if _, toolErr := env.callTool(f.leaderA, "task_assign", map[string]any{"taskId": ownedID, "ownerAgentId": f.workerA}); toolErr != nil {
		t.Fatalf("assign owned work: %v", toolErr)
	}
	beforeEvent = env.app.Bus().LastID()
	beforeAuditRows := f.auditCount("task.update", ownedID)
	beforeOwned := f.storedTask(ownedID)
	forbiddenFields := []struct {
		name     string
		variants []any
	}{
		{"title", []any{"new title", "", nil}},
		{"completionCriteria", []any{"new criteria", "", nil}},
		{"brief", []any{"new brief", "", nil}},
		{"dependsOn", []any{[]string{}, []string{taskAID}, nil}},
		{"description", []any{"new description", "", nil}},
		{"ownerAgentId", []any{f.workerB, f.workerA, "", nil}},
	}
	for _, field := range forbiddenFields {
		for _, value := range field.variants {
			args := map[string]any{"taskId": ownedID, field.name: value}
			if _, toolErr := env.callTool(f.workerA, "task_update", args); toolErr == nil || toolErr.Code != shared.CodeForbidden {
				t.Fatalf("niuma task_update forbidden %s=%#v: want FORBIDDEN, got %v", field.name, value, toolErr)
			}
		}
	}
	if got := f.storedTask(ownedID); got.Title != beforeOwned.Title ||
		got.CompletionCriteria != beforeOwned.CompletionCriteria || got.Brief != beforeOwned.Brief ||
		got.Description != beforeOwned.Description || got.OwnerAgentID != beforeOwned.OwnerAgentID ||
		got.Status != beforeOwned.Status || got.Branch != beforeOwned.Branch || got.MRURL != beforeOwned.MRURL ||
		got.DependsOn != beforeOwned.DependsOn || len(got.DependsOnIDs) != len(beforeOwned.DependsOnIDs) ||
		got.UpdatedAt != beforeOwned.UpdatedAt {
		t.Fatalf("forbidden niuma updates changed task: %+v -> %+v", beforeOwned, got)
	}
	if got := f.auditCount("task.update", ownedID); got != beforeAuditRows {
		t.Fatalf("forbidden niuma updates wrote task.update audits: %d -> %d", beforeAuditRows, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("forbidden niuma updates published events: %v", evs)
	}
	if _, toolErr := env.callTool(f.workerA, "task_update", map[string]any{
		"taskId": ownedID, "status": shared.TaskInProgress, "branch": "feat/niuma", "mrUrl": "https://example.invalid/mr/a",
	}); toolErr != nil {
		t.Fatalf("niuma own progress update: %v", toolErr)
	}
	gotOwned := f.storedTask(ownedID)
	if gotOwned.Status != shared.TaskInProgress || gotOwned.Branch != "feat/niuma" || gotOwned.MRURL != "https://example.invalid/mr/a" {
		t.Fatalf("niuma own progress update stored = %+v", gotOwned)
	}

	// Niuma cannot update/status/note another task; own status/note works.
	foreignTask := f.createTask(f.leaderA, f.issueA, "leader-owned task", nil)
	foreignTaskID := foreignTask["id"].(string)
	beforeEvent = env.app.Bus().LastID()
	beforeAuditRows = countAllAudits(t, env)
	if _, toolErr := env.callTool(f.workerA, "task_update", map[string]any{"taskId": foreignTaskID, "status": shared.TaskDone}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("niuma foreign task_update: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.workerA, "task_status", map[string]any{"taskId": foreignTaskID, "status": shared.TaskDone}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("niuma foreign task_status: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.workerA, "task_note", map[string]any{"taskId": foreignTaskID, "text": "foreign note"}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("niuma foreign task_note: want FORBIDDEN, got %v", toolErr)
	}
	if got := countAllAudits(t, env); got != beforeAuditRows {
		t.Fatalf("niuma foreign actions wrote audits: %d -> %d", beforeAuditRows, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("niuma foreign actions published events: %v", evs)
	}
	// Own status/note works; terminal statuses are guarded (AG-12, see
	// TestNiumaCannotSetTerminalTaskStatus).
	if _, toolErr := env.callTool(f.workerA, "task_status", map[string]any{
		"taskId": ownedID, "status": shared.TaskBlocked, "reason": "blocked by owner",
	}); toolErr != nil {
		t.Fatalf("niuma own task_status: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.workerA, "task_note", map[string]any{"taskId": ownedID, "text": "own note"}); toolErr != nil {
		t.Fatalf("niuma own task_note: %v", toolErr)
	}
	if got := f.storedTask(ownedID); got.Status != shared.TaskBlocked {
		t.Fatalf("niuma own task_status stored = %+v", got)
	}
}

func TestTaskT3WritesReauthorizeInsideTransaction(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env
	task := f.createTask(f.leaderA, f.issueA, "tx guard task", nil)
	taskID := task["id"].(string)

	oldHook := taskTxBeforeRecheckHook
	t.Cleanup(func() { taskTxBeforeRecheckHook = oldHook })
	// Simulate a concurrent issue_owner transfer that becomes visible after
	// any caller-side state read but before this write transaction's fresh
	// authorization. The permission check must see the new owner inside the
	// same transaction and reject the stale owner without writes.
	hookCalls := 0
	taskTxBeforeRecheckHook = func(ctx context.Context, q ports.Queries) {
		hookCalls++
		if err := q.SetIssueOwner(ctx, f.issueA, f.leaderB, nowString()); err != nil {
			t.Fatalf("hook transfer issue owner: %v", err)
		}
	}
	noteCount := func() int {
		var n int
		if err := env.db.QueryRow(`SELECT COUNT(*) FROM task_notes WHERE task_id = ?`, taskID).Scan(&n); err != nil {
			t.Fatalf("count task notes: %v", err)
		}
		return n
	}
	cases := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"task_update", "task_update", map[string]any{"taskId": taskID, "title": "stale owner edit"}},
		{"task_assign", "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": f.workerA}},
		{"task_status", "task_status", map[string]any{"taskId": taskID, "status": shared.TaskDone}},
		{"task_note", "task_note", map[string]any{"taskId": taskID, "text": "stale owner note"}},
	}
	for _, tc := range cases {
		beforeTask := f.storedTask(taskID)
		beforeIssue, found, err := env.store.GetIssue(context.Background(), f.issueA)
		if err != nil || !found || beforeIssue.OwnerAgentID != f.leaderA {
			t.Fatalf("%s setup issue = %+v found=%v err=%v", tc.name, beforeIssue, found, err)
		}
		beforeAudits := countAllAudits(t, env)
		beforeNotes := noteCount()
		beforeEvent := env.app.Bus().LastID()
		_, toolErr := env.callTool(f.leaderA, tc.tool, tc.args)
		if toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("%s by stale owner after in-tx transfer: want FORBIDDEN, got %v", tc.name, toolErr)
		}
		afterTask := f.storedTask(taskID)
		if !reflect.DeepEqual(afterTask, beforeTask) {
			t.Fatalf("%s stale owner changed task: %+v -> %+v", tc.name, beforeTask, afterTask)
		}
		afterIssue, found, err := env.store.GetIssue(context.Background(), f.issueA)
		if err != nil || !found || afterIssue.OwnerAgentID != f.leaderA {
			t.Fatalf("%s rolled-back transfer issue = %+v found=%v err=%v", tc.name, afterIssue, found, err)
		}
		if got := countAllAudits(t, env); got != beforeAudits {
			t.Fatalf("%s stale owner wrote audits: %d -> %d", tc.name, beforeAudits, got)
		}
		if got := noteCount(); got != beforeNotes {
			t.Fatalf("%s stale owner wrote notes: %d -> %d", tc.name, beforeNotes, got)
		}
		if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
			t.Fatalf("%s stale owner published events: %v", tc.name, evs)
		}
	}
	if hookCalls != len(cases) {
		t.Fatalf("in-tx recheck hook calls = %d, want %d", hookCalls, len(cases))
	}

	// The hook (including its in-tx owner transfer) is rolled back; the real
	// owner can still update normally once no concurrent transfer occurs.
	taskTxBeforeRecheckHook = oldHook
	updated, toolErr := env.callTool(f.leaderA, "task_update", map[string]any{"taskId": taskID, "title": "owner edit after rollback"})
	if toolErr != nil || updated.(map[string]any)["title"] != "owner edit after rollback" {
		t.Fatalf("owner update after rollback: %v err=%v", updated, toolErr)
	}
}

func TestTaskT3AuditsEventsAndBlockedLegacy(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env

	dep := f.createTask(f.leaderA, f.issueA, "dependency", nil)
	depID := dep["id"].(string)

	// task_create audit: number, owner, status, dependsOn, brief summary (never
	// the full long Brief) + task.updated event.
	longBrief := "brief-start-" + strings.Repeat("b", 200) + "-brief-end"
	beforeEvent := env.app.Bus().LastID()
	created, toolErr := env.callToolFull(f.leaderA, "task_create", map[string]any{
		"issueId": f.issueA, "title": "audited task", "completionCriteria": "must pass",
		"brief": longBrief, "dependsOn": []string{depID}, "ownerAgentId": f.workerA,
		"branch": "feat/audit",
	})
	if toolErr != nil {
		t.Fatalf("task_create audited: %v", toolErr)
	}
	createdMap := created.(map[string]any)
	taskID := createdMap["id"].(string)
	if createdMap["number"].(float64) != 2 || createdMap["status"] != shared.TaskInProgress || createdMap["ownerAgentId"] != f.workerA {
		t.Fatalf("audited task_create result = %v", createdMap)
	}
	createAudits := truthAuditDetails(t, env, "task.create", taskID)
	if len(createAudits) != 1 {
		t.Fatalf("task.create audits = %d, want 1", len(createAudits))
	}
	ca := createAudits[0]
	if ca["_actor"] != f.leaderA || ca["number"] != float64(2) || ca["ownerAgentId"] != f.workerA ||
		ca["status"] != shared.TaskInProgress || ca["autoInProgress"] != true ||
		ca["briefLength"] != float64(len([]rune(longBrief))) {
		t.Fatalf("task.create audit = %#v", ca)
	}
	caDeps, _ := ca["dependsOn"].([]any)
	if len(caDeps) != 1 || caDeps[0] != depID {
		t.Fatalf("task.create audit dependsOn = %#v", ca["dependsOn"])
	}
	if s := mustJSON(t, ca); strings.Contains(s, longBrief) {
		t.Fatalf("task.create audit leaked full brief: %s", s)
	}
	evs := f.taskEvents(beforeEvent, f.issueA)
	if len(evs) != 1 {
		t.Fatalf("task_create events = %v, want 1", evs)
	}
	if evs[0]["projectId"] != f.p1 || evs[0]["issueId"] != f.issueA || evs[0]["taskId"] != taskID || evs[0]["action"] != "create" {
		t.Fatalf("task_create event = %v", evs[0])
	}
	if !env.app.BossEventVisible("task.updated", []byte(`{"taskId":"x"}`)) {
		t.Fatalf("BossEventVisible rejected task.updated")
	}

	// task_update audit: changed fields + summaries, never full Brief + event.
	newBrief := "new-brief-start-" + strings.Repeat("z", 240) + "-new-brief-end"
	beforeEvent = env.app.Bus().LastID()
	if _, toolErr := env.callToolFull(f.leaderA, "task_update", map[string]any{
		"taskId": taskID, "title": "updated title", "brief": newBrief,
		"completionCriteria": "updated criteria", "description": "updated desc",
		"dependsOn": []string{}, "branch": "feat/audit-2", "mrUrl": "https://example.invalid/mr/2",
	}); toolErr != nil {
		t.Fatalf("task_update audited: %v", toolErr)
	}
	updateAudits := truthAuditDetails(t, env, "task.update", taskID)
	if len(updateAudits) != 1 {
		t.Fatalf("task.update audits = %d, want 1: %#v", len(updateAudits), updateAudits)
	}
	ua := updateAudits[0]
	if ua["_actor"] != f.leaderA || ua["briefLength"] != float64(len([]rune(newBrief))) {
		t.Fatalf("task.update audit = %#v", ua)
	}
	changed, _ := ua["changed"].([]any)
	for _, want := range []string{"title", "brief", "completionCriteria", "description", "dependsOn", "branch", "mrUrl"} {
		found := false
		for _, got := range changed {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("task.update changed missing %s: %v", want, changed)
		}
	}
	changes, _ := ua["changes"].(map[string]any)
	briefChange, _ := changes["brief"].(map[string]any)
	toBrief, _ := briefChange["to"].(map[string]any)
	if toBrief["length"] != float64(len([]rune(newBrief))) {
		t.Fatalf("task.update brief change summary = %#v", briefChange)
	}
	if s := mustJSON(t, ua); strings.Contains(s, newBrief) || strings.Contains(s, longBrief) {
		t.Fatalf("task.update audit leaked full brief: %s", s)
	}
	if got := f.auditCount("task.assign", taskID); got != 0 {
		t.Fatalf("task_update non-owner fields wrote task.assign audits: %d", got)
	}
	evs = f.taskEvents(beforeEvent, f.issueA)
	if len(evs) != 1 || evs[0]["taskId"] != taskID || evs[0]["action"] != "update" || evs[0]["projectId"] != f.p1 {
		t.Fatalf("task_update events = %v", evs)
	}
	stored := f.storedTask(taskID)
	if stored.Title != "updated title" || stored.Brief != newBrief || stored.CompletionCriteria != "updated criteria" ||
		stored.Description != "updated desc" || stored.Branch != "feat/audit-2" || stored.MRURL != "https://example.invalid/mr/2" ||
		len(stored.DependsOnIDs) != 0 {
		t.Fatalf("task_update stored = %+v", stored)
	}

	// Owner change via task_update keeps task.assign audit (source task_update,
	// auto in_progress) and publishes task.updated.
	noOwner := f.createTask(f.leaderA, f.issueA, "owner change task", nil)
	noOwnerID := noOwner["id"].(string)
	beforeEvent = env.app.Bus().LastID()
	if _, toolErr := env.callTool(f.leaderA, "task_update", map[string]any{
		"taskId": noOwnerID, "ownerAgentId": f.workerA,
	}); toolErr != nil {
		t.Fatalf("task_update owner change: %v", toolErr)
	}
	assignAudits := truthAuditDetails(t, env, "task.assign", noOwnerID)
	if len(assignAudits) != 1 || assignAudits[0]["source"] != "task_update" || assignAudits[0]["ownerAgentId"] != f.workerA ||
		assignAudits[0]["autoInProgress"] != true || assignAudits[0]["toStatus"] != shared.TaskInProgress {
		t.Fatalf("task_update owner change audit = %#v", assignAudits)
	}
	if got := f.auditCount("task.update", noOwnerID); got != 0 {
		t.Fatalf("owner-only task_update wrote task.update audit: %d", got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 1 || evs[0]["action"] != "update" {
		t.Fatalf("task_update owner change events = %v", evs)
	}

	// task_assign audit + event.
	assignTask := f.createTask(f.leaderA, f.issueA, "assign task", nil)
	assignTaskID := assignTask["id"].(string)
	beforeEvent = env.app.Bus().LastID()
	if _, toolErr := env.callTool(f.leaderA, "task_assign", map[string]any{
		"taskId": assignTaskID, "ownerAgentId": f.workerA,
	}); toolErr != nil {
		t.Fatalf("task_assign: %v", toolErr)
	}
	assignAudits = truthAuditDetails(t, env, "task.assign", assignTaskID)
	if len(assignAudits) != 1 || assignAudits[0]["_actor"] != f.leaderA || assignAudits[0]["ownerAgentId"] != f.workerA ||
		assignAudits[0]["fromStatus"] != shared.TaskBacklog || assignAudits[0]["toStatus"] != shared.TaskInProgress ||
		assignAudits[0]["autoInProgress"] != true {
		t.Fatalf("task_assign audit = %#v", assignAudits)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 1 || evs[0]["action"] != "assign" || evs[0]["taskId"] != assignTaskID {
		t.Fatalf("task_assign events = %v", evs)
	}

	// task_status blocked requires reason (no side effects); with reason it
	// is accepted as the legacy status and writes audit + note + event.
	statusTask := f.createTask(f.leaderA, f.issueA, "status task", nil)
	statusTaskID := statusTask["id"].(string)
	beforeAuditRows := countAllAudits(t, env)
	beforeEvent = env.app.Bus().LastID()
	if _, toolErr := env.callTool(f.leaderA, "task_status", map[string]any{
		"taskId": statusTaskID, "status": shared.TaskBlocked,
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("task_status blocked without reason: want BAD_ARG, got %v", toolErr)
	}
	if got := countAllAudits(t, env); got != beforeAuditRows {
		t.Fatalf("blocked without reason wrote audits: %d -> %d", beforeAuditRows, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("blocked without reason published events: %v", evs)
	}
	beforeEvent = env.app.Bus().LastID()
	out, toolErr := env.callTool(f.leaderA, "task_status", map[string]any{
		"taskId": statusTaskID, "status": shared.TaskBlocked, "reason": "waiting on API docs",
	})
	if toolErr != nil {
		t.Fatalf("task_status legacy blocked: %v", toolErr)
	}
	if out.(map[string]any)["task"].(map[string]any)["status"] != shared.TaskBlocked || out.(map[string]any)["noteId"] == nil {
		t.Fatalf("task_status blocked result = %v", out)
	}
	statusAudits := truthAuditDetails(t, env, "task.status", statusTaskID)
	if len(statusAudits) != 1 || statusAudits[0]["status"] != shared.TaskBlocked || statusAudits[0]["fromStatus"] != shared.TaskBacklog ||
		statusAudits[0]["reason"] != "waiting on API docs" {
		t.Fatalf("task_status audit = %#v", statusAudits)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 1 || evs[0]["action"] != "status" || evs[0]["taskId"] != statusTaskID {
		t.Fatalf("task_status events = %v", evs)
	}

	// task_note audit + event.
	noteTask := f.createTask(f.leaderA, f.issueA, "note task", nil)
	noteTaskID := noteTask["id"].(string)
	beforeEvent = env.app.Bus().LastID()
	noteOut, toolErr := env.callTool(f.leaderA, "task_note", map[string]any{"taskId": noteTaskID, "text": "note body"})
	if toolErr != nil {
		t.Fatalf("task_note: %v", toolErr)
	}
	noteID := noteOut.(map[string]any)["id"].(string)
	noteAudits := truthAuditDetails(t, env, "task.note", noteTaskID)
	if len(noteAudits) != 1 || noteAudits[0]["_actor"] != f.leaderA || noteAudits[0]["noteId"] != noteID {
		t.Fatalf("task_note audit = %#v", noteAudits)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 1 || evs[0]["action"] != "note" || evs[0]["taskId"] != noteTaskID {
		t.Fatalf("task_note events = %v", evs)
	}

	// Issue task counts reflect status changes (done/backlog/cancelled).
	countIssue := f.createTask(f.leaderA, f.issueA, "count task", nil)
	countID := countIssue["id"].(string)
	if _, toolErr := env.callTool(f.leaderA, "task_status", map[string]any{"taskId": countID, "status": shared.TaskDone}); toolErr != nil {
		t.Fatalf("count task done: %v", toolErr)
	}
	issueRead, toolErr := env.callToolFull(f.leaderA, "issue_read", map[string]any{"issueId": f.issueA})
	if toolErr != nil {
		t.Fatalf("issue_read after statuses: %v", toolErr)
	}
	issueMap := issueRead.(map[string]any)["issue"].(map[string]any)
	// issueA tasks: dep, audited, noOwner, assign, status, note, count (7);
	// cancelled none; done: count, assign?? audited is in_progress, noOwner in_progress.
	// Just assert counts match stored statuses deterministically.
	listedTasks := mustListTasks(t, env, f.issueA)
	wantTotal, wantDone := 0, 0
	for _, task := range listedTasks {
		if task.Status == shared.TaskCancelled {
			continue
		}
		wantTotal++
		if task.Status == shared.TaskDone {
			wantDone++
		}
	}
	if int(issueMap["taskTotal"].(float64)) != wantTotal || int(issueMap["taskDone"].(float64)) != wantDone {
		t.Fatalf("issue task counts = total %v done %v, want %d/%d", issueMap["taskTotal"], issueMap["taskDone"], wantTotal, wantDone)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

func TestTaskT3T2StrictArgResiduals(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env
	ctx := context.Background()

	for _, tool := range []string{"project_list", "task_list"} {
		for _, raw := range []string{"not-json", "[]", `{"unknown":true}`} {
			_, err := env.app.CallTool(ctx, f.leaderA, tool, json.RawMessage(raw))
			if err == nil {
				t.Fatalf("%s(%s) succeeded, want BAD_ARG", tool, raw)
			}
			se, ok := shared.AsError(err)
			if !ok || se.Code != shared.CodeBadArg {
				t.Fatalf("%s(%s) error = %v, want BAD_ARG", tool, raw, err)
			}
		}
	}
	if _, err := env.app.CallTool(ctx, f.leaderA, "project_list", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("project_list({}) failed: %v", err)
	}

	// issue_create / issue_list decode strictly before auth so malformed args
	// from any role are BAD_ARG rather than role errors.
	for _, raw := range []string{"not-json", "[]", `{"owner_agent_id":"x"}`} {
		_, err := env.app.CallTool(ctx, f.workerA, "issue_create", json.RawMessage(raw))
		se, ok := shared.AsError(err)
		if err == nil || !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("niuma issue_create(%s) error = %v, want BAD_ARG", raw, err)
		}
		_, err = env.app.CallTool(ctx, f.workerA, "issue_list", json.RawMessage(raw))
		se, ok = shared.AsError(err)
		if err == nil || !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("issue_list(%s) error = %v, want BAD_ARG", raw, err)
		}
	}
	// Valid niuma issue_create still gets the role denial; issue_list is readable.
	if _, err := env.app.CallTool(ctx, f.workerA, "issue_create", json.RawMessage(`{"projectId":"`+f.p1+`","title":"x"}`)); err == nil {
		t.Fatalf("niuma issue_create valid args succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma issue_create valid args error = %v, want TOOL_FORBIDDEN", err)
	}
	if _, err := env.app.CallTool(ctx, f.workerA, "issue_list", json.RawMessage(`{"projectId":"`+f.p1+`"}`)); err != nil {
		t.Fatalf("issue_list valid args as niuma: %v", err)
	}
}
