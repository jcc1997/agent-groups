package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// ownerFixture drives the real MCP tool entry (env.callTool) against a real
// temporary SQLite database for the ownership lifecycle + in-flight guard.
type ownerFixture struct {
	t         *testing.T
	ctx       context.Context
	env       *appEnv
	projectID string
	leaderA   string
	leaderB   string
	leaderC   string
	sec       string
	nameA     string
	nameB     string
	nameC     string
	nameSec   string
}

func newOwnerFixture(t *testing.T) *ownerFixture {
	t.Helper()
	env := newAppEnv(t)
	ctx := context.Background()
	a, _, _ := env.createLeader("Leader A")
	b, _, _ := env.createLeader("Leader B")
	c, _, _ := env.createLeader("Leader C")
	sec, _ := env.seedCoS()
	projData, toolErr := env.createProjectAsBoss(t, map[string]any{"name": "owner-lifecycle", "description": "owner lifecycle tests"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	f := &ownerFixture{
		t: t, ctx: ctx, env: env,
		projectID: projData.(map[string]any)["id"].(string),
		leaderA:   a, leaderB: b, leaderC: c, sec: sec,
		nameA: env.agent(a).Name, nameB: env.agent(b).Name, nameC: env.agent(c).Name, nameSec: env.agent(sec).Name,
	}
	return f
}

func (f *ownerFixture) createOwned(actor, title string) string {
	f.t.Helper()
	data, toolErr := f.env.issueCreateLegacy(actor, map[string]any{
		"projectId": f.projectID, "title": title, "goal": "goal-" + title, "acceptance": "accept-" + title,
	})
	if toolErr != nil {
		f.t.Fatalf("issue_create(%s): %v", title, toolErr)
	}
	m := data.(map[string]any)
	if m["ownerAgentId"] != actor {
		f.t.Fatalf("issue_create(%s) owner = %v, want %s", title, m["ownerAgentId"], actor)
	}
	if m["ownerStatus"] != "active" {
		f.t.Fatalf("issue_create(%s) ownerStatus = %v, want active", title, m["ownerStatus"])
	}
	if m["ownerName"] != f.env.agent(actor).Name {
		f.t.Fatalf("issue_create(%s) ownerName = %v, want %s", title, m["ownerName"], f.env.agent(actor).Name)
	}
	return m["id"].(string)
}

func (f *ownerFixture) createByCoS(title, owner string) string {
	f.t.Helper()
	args := map[string]any{"projectId": f.projectID, "title": title, "goal": "goal-" + title}
	if owner != "" {
		args["ownerAgentId"] = owner
	}
	data, toolErr := f.env.issueCreateLegacy(f.sec, args)
	if toolErr != nil {
		f.t.Fatalf("cos issue_create(%s): %v", title, toolErr)
	}
	m := data.(map[string]any)
	if m["ownerAgentId"] != owner {
		f.t.Fatalf("cos issue_create(%s) owner = %v, want %q", title, m["ownerAgentId"], owner)
	}
	wantStatus := "none"
	if owner != "" {
		wantStatus = "active"
	}
	if m["ownerStatus"] != wantStatus {
		f.t.Fatalf("cos issue_create(%s) ownerStatus = %v, want %s", title, m["ownerStatus"], wantStatus)
	}
	return m["id"].(string)
}

func (f *ownerFixture) createTask(actor, reqID, title string) string {
	f.t.Helper()
	data, toolErr := f.env.callTool(actor, "task_create", map[string]any{
		"issueId": reqID, "title": title, "branch": "feat/owner-lifecycle",
	})
	if toolErr != nil {
		f.t.Fatalf("task_create(%s): %v", title, toolErr)
	}
	return data.(map[string]any)["id"].(string)
}

func (f *ownerFixture) setTaskStatus(actor, taskID, status string) {
	f.t.Helper()
	if _, toolErr := f.env.callTool(actor, "task_update", map[string]any{
		"taskId": taskID, "status": status,
	}); toolErr != nil {
		f.t.Fatalf("task_update(%s, %s): %v", taskID, status, toolErr)
	}
}

func (f *ownerFixture) inProgressTask(actor, reqID, title string) string {
	f.t.Helper()
	taskID := f.createTask(actor, reqID, title)
	f.setTaskStatus(actor, taskID, shared.TaskInProgress)
	return taskID
}

func (f *ownerFixture) readReq(actor, reqID string) map[string]any {
	f.t.Helper()
	data, toolErr := f.env.callToolFull(actor, "issue_read", map[string]any{"issueId": reqID})
	if toolErr != nil {
		f.t.Fatalf("issue_read(%s): %v", reqID, toolErr)
	}
	return data.(map[string]any)["issue"].(map[string]any)
}

func (f *ownerFixture) stored(reqID string) shared.Issue {
	f.t.Helper()
	req, found, err := f.env.store.GetIssue(f.ctx, reqID)
	if err != nil || !found {
		f.t.Fatalf("stored issue %s: found=%v err=%v", reqID, found, err)
	}
	return req
}

func (f *ownerFixture) touchOld(reqID string) string {
	f.t.Helper()
	old := "2000-01-01T00:00:00Z"
	if _, err := f.env.db.Exec(`UPDATE issues SET updated_at = ? WHERE id = ?`, old, reqID); err != nil {
		f.t.Fatalf("reset updated_at: %v", err)
	}
	return old
}

// owner calls the issue_owner MCP tool. Empty ownerAgentID is omitted
// from the arguments (claim defaults to the leader; release takes none).
func (f *ownerFixture) owner(actorID, reqID, action, owner, reason string) (map[string]any, *shared.Error) {
	f.t.Helper()
	args := map[string]any{"issueId": reqID, "action": action}
	if owner != "" {
		args["ownerAgentId"] = owner
	}
	if reason != "" {
		args["reason"] = reason
	}
	data, toolErr := f.env.callTool(actorID, "issue_owner", args)
	if toolErr != nil {
		return nil, toolErr
	}
	return data.(map[string]any), nil
}

type ownerAuditRow struct {
	Actor       string
	Action      string
	DelegatedBy string
	CreatedAt   string
	Detail      map[string]any
}

// audits returns the ownership audit rows for one issue in insertion
// order. Unrelated audit actions (e.g. issue.create / task.*) are
// excluded because they target other rows or are not ownership changes.
func (f *ownerFixture) audits(reqID string) []ownerAuditRow {
	f.t.Helper()
	rows, err := f.env.db.Query(
		`SELECT actor_id, action, COALESCE(delegated_by, ''), detail, created_at
		   FROM audit_log
		  WHERE target = ?
		    AND action IN ('issue.claim', 'issue.transfer', 'issue.release', 'issue.owner.override')
		  ORDER BY id ASC`, reqID)
	if err != nil {
		f.t.Fatalf("query ownership audits: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ownerAuditRow{}
	for rows.Next() {
		var (
			row    ownerAuditRow
			detail string
		)
		if err := rows.Scan(&row.Actor, &row.Action, &row.DelegatedBy, &detail, &row.CreatedAt); err != nil {
			f.t.Fatalf("scan ownership audit: %v", err)
		}
		if err := json.Unmarshal([]byte(detail), &row.Detail); err != nil {
			f.t.Fatalf("decode audit detail %q: %v", detail, err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("iterate ownership audits: %v", err)
	}
	return out
}

func ownerFieldString(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("field %q missing in %v", key, m)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("field %q = %#v, want string", key, v)
	}
	return s
}

func ownerFieldBool(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("field %q missing in %v", key, m)
	}
	b, ok := v.(bool)
	if !ok {
		t.Fatalf("field %q = %#v, want bool", key, v)
	}
	return b
}

func ownerFieldInt(t *testing.T, m map[string]any, key string) int {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("field %q missing in %v", key, m)
	}
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("field %q = %#v, want number", key, v)
	}
	return int(f)
}

func ownerFieldStrings(t *testing.T, m map[string]any, key string) []string {
	t.Helper()
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("field %q = %#v, want array", key, v)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("field %q item = %#v, want string", key, item)
		}
		out = append(out, s)
	}
	return out
}

func assertOwnerProjection(t *testing.T, req map[string]any, status, name string, running, inFlight bool, count int, ids []string) {
	t.Helper()
	if got := ownerFieldString(t, req, "ownerStatus"); got != status {
		t.Fatalf("ownerStatus = %q, want %q (req=%v)", got, status, req)
	}
	gotName, hasName := req["ownerName"]
	if name == "" {
		if hasName && gotName != "" {
			t.Fatalf("ownerName = %#v, want absent/empty", gotName)
		}
	} else if gotName != name {
		t.Fatalf("ownerName = %#v, want %q", gotName, name)
	}
	if got := ownerFieldBool(t, req, "ownerRunning"); got != running {
		t.Fatalf("ownerRunning = %v, want %v", got, running)
	}
	if got := ownerFieldBool(t, req, "inFlight"); got != inFlight {
		t.Fatalf("inFlight = %v, want %v", got, inFlight)
	}
	if got := ownerFieldInt(t, req, "inFlightTaskCount"); got != count {
		t.Fatalf("inFlightTaskCount = %d, want %d", got, count)
	}
	if got := ownerFieldStrings(t, req, "inFlightTaskIds"); !reflect.DeepEqual(got, ids) {
		t.Fatalf("inFlightTaskIds = %v, want %v", got, ids)
	}
}

func requireOwnerErr(t *testing.T, err *shared.Error, code, msgContains, hintContains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want error %s, got nil", code)
	}
	if err.Code != code {
		t.Fatalf("error code = %q, want %q (%v)", err.Code, code, err)
	}
	if msgContains != "" && !strings.Contains(err.Message, msgContains) {
		t.Fatalf("error message = %q, want containing %q", err.Message, msgContains)
	}
	if hintContains != "" && !strings.Contains(err.Hint, hintContains) {
		t.Fatalf("error hint = %q, want containing %q", err.Hint, hintContains)
	}
}

func requireOwnerProtectedError(t *testing.T, err *shared.Error, reqID, ownerID, ownerName, action string, taskIDs []string, ownerRunning bool) {
	t.Helper()
	requireOwnerErr(t, err, shared.CodeForbidden, "in-flight", "Boss")
	if err == nil {
		return
	}
	label := ownerName + " (" + ownerID + ")"
	if !strings.Contains(err.Message, label) {
		t.Fatalf("protected message lacks owner %q: %q", label, err.Message)
	}
	if len(taskIDs) > 0 {
		if !strings.Contains(err.Message, fmt.Sprintf("%d in-progress task(s)", len(taskIDs))) {
			t.Fatalf("protected message lacks task count: %q", err.Message)
		}
		for _, id := range taskIDs {
			if !strings.Contains(err.Message, id) {
				t.Fatalf("protected message lacks task id %q: %q", id, err.Message)
			}
		}
	}
	if strings.Contains(err.Message, "owner agent is currently running") {
		t.Fatalf("protected message wrongly uses ownerRunning as an in-flight reason: %q", err.Message)
	}
	overridePath := "/api/v1/issues/" + reqID + "/owner"
	if !strings.Contains(err.Hint, "Boss") || !strings.Contains(err.Hint, overridePath) || !strings.Contains(err.Hint, "scope") {
		t.Fatalf("protected hint lacks Boss override path/scope: %q", err.Hint)
	}
	details, ok := err.Details.(map[string]any)
	if !ok {
		t.Fatalf("protected details = %#v, want map", err.Details)
	}
	if details["protected"] != true || details["ownerAgentId"] != ownerID || details["ownerName"] != ownerName ||
		details["ownerStatus"] != "active" || details["inFlight"] != true || details["ownerRunning"] != ownerRunning ||
		details["action"] != action {
		t.Fatalf("protected details = %#v (want owner=%s action=%s)", details, ownerID, action)
	}
	if got := details["inFlightTaskCount"]; got != len(taskIDs) {
		t.Fatalf("details inFlightTaskCount = %#v, want %d", got, len(taskIDs))
	}
	if got, _ := details["inFlightTaskIds"].([]string); len(taskIDs) == 0 {
		if len(got) != 0 {
			t.Fatalf("details inFlightTaskIds = %v, want empty", got)
		}
	} else if !reflect.DeepEqual(got, taskIDs) {
		t.Fatalf("details inFlightTaskIds = %v, want %v", got, taskIDs)
	}
	override, _ := details["bossOverride"].(map[string]any)
	if override["method"] != "POST" || override["path"] != overridePath {
		t.Fatalf("details bossOverride = %#v", details["bossOverride"])
	}
}

func ownerDetailStrings(t *testing.T, v any) []string {
	t.Helper()
	if v == nil {
		return nil
	}
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("detail value = %#v, want array", v)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s, _ := item.(string)
		out = append(out, s)
	}
	return out
}

// TestIssueOwnerProjection covers the read projection on issue
// detail/list surfaces (MCP issue_read/project_read and Boss read APIs)
// for every owner state and both in-flight sources.
func TestIssueOwnerProjection(t *testing.T) {
	f := newOwnerFixture(t)

	reqIdle := f.createOwned(f.leaderA, "active-idle")
	assertOwnerProjection(t, f.readReq(f.leaderA, reqIdle), "active", f.nameA, false, false, 0, nil)

	// issue_update result carries the same projection.
	updated, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": reqIdle, "title": "active-idle-renamed",
	})
	if toolErr != nil {
		t.Fatalf("issue_update: %v", toolErr)
	}
	assertOwnerProjection(t, updated.(map[string]any), "active", f.nameA, false, false, 0, nil)

	// In-progress task makes the issue in flight.
	reqWork := f.createOwned(f.leaderA, "active-inprogress")
	workTask := f.inProgressTask(f.leaderA, reqWork, "work in progress")
	assertOwnerProjection(t, f.readReq(f.leaderA, reqWork), "active", f.nameA, false, true, 1, []string{workTask})

	// ownerRunning is informational only: an owner who is running but has no
	// in_progress task is NOT in flight.
	reqRunning := f.createOwned(f.leaderA, "owner-running")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderA, shared.AgentRunning, "sess-owner-a", nowString()); err != nil {
		t.Fatalf("set leader A running: %v", err)
	}
	assertOwnerProjection(t, f.readReq(f.leaderA, reqRunning), "active", f.nameA, true, false, 0, nil)
	// Running plus an in_progress task is in flight because of the task, and
	// ownerRunning is still reported for information.
	assertOwnerProjection(t, f.readReq(f.leaderA, reqWork), "active", f.nameA, true, true, 1, []string{workTask})

	// Boss list/detail and project_read/project detail carry the projection.
	list, err := f.env.app.BossIssues(f.ctx, f.projectID)
	if err != nil {
		t.Fatalf("BossIssues: %v", err)
	}
	byID := map[string]shared.Issue{}
	for _, req := range list {
		byID[req.ID] = req
	}
	if got := byID[reqRunning]; got.OwnerStatus != "active" || got.OwnerName != f.nameA || !got.OwnerRunning || got.InFlight || got.InFlightTaskCount != 0 {
		t.Fatalf("BossIssues projection for running owner = %+v", got)
	}
	if got := byID[reqWork]; got.OwnerStatus != "active" || !got.InFlight || got.InFlightTaskCount != 1 || !reflect.DeepEqual(got.InFlightTaskIDs, []string{workTask}) {
		t.Fatalf("BossIssues projection for in-progress task = %+v", got)
	}
	projectDetail, err := f.env.app.BossProjectDetail(f.ctx, f.projectID)
	if err != nil {
		t.Fatalf("BossProjectDetail: %v", err)
	}
	var detailReq shared.Issue
	for _, req := range projectDetail.Issues {
		if req.ID == reqWork {
			detailReq = req
		}
	}
	if detailReq.OwnerStatus != "active" || !detailReq.InFlight || detailReq.InFlightTaskCount != 1 {
		t.Fatalf("BossProjectDetail projection = %+v", detailReq)
	}
	reqDetail, err := f.env.app.BossIssueDetail(f.ctx, reqWork)
	if err != nil {
		t.Fatalf("BossIssueDetail: %v", err)
	}
	if reqDetail.Issue.OwnerStatus != "active" || !reqDetail.Issue.InFlight || reqDetail.Issue.InFlightTaskCount != 1 {
		t.Fatalf("BossIssueDetail projection = %+v", reqDetail.Issue)
	}
	projRead, toolErr := f.env.callToolFull(f.leaderA, "project_read", map[string]any{"projectId": f.projectID})
	if toolErr != nil {
		t.Fatalf("project_read: %v", toolErr)
	}
	foundProjReq := false
	for _, raw := range projRead.(map[string]any)["issues"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == reqRunning {
			foundProjReq = true
			assertOwnerProjection(t, m, "active", f.nameA, true, false, 0, nil)
		}
	}
	if !foundProjReq {
		t.Fatalf("project_read missing issue %s", reqRunning)
	}
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderA, shared.AgentIdle, "sess-owner-a", nowString()); err != nil {
		t.Fatalf("reset leader A idle: %v", err)
	}

	// Archived owner keeps its name and old in-progress work stays visible.
	reqArchived := f.createOwned(f.leaderC, "archived-owner")
	archivedTask := f.inProgressTask(f.leaderC, reqArchived, "archived owner work")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderC, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader C: %v", err)
	}
	assertOwnerProjection(t, f.readReq(f.leaderA, reqArchived), "archived", f.nameC, false, true, 1, []string{archivedTask})

	// Left owner: the owner agent record no longer exists (stale data).
	reqLeft := f.createOwned(f.leaderB, "left-owner")
	if _, err := f.env.db.Exec(`UPDATE issues SET owner_agent_id = 'proud-james' WHERE id = ?`, reqLeft); err != nil {
		t.Fatalf("simulate missing owner: %v", err)
	}
	leftRead := f.readReq(f.leaderA, reqLeft)
	assertOwnerProjection(t, leftRead, "left", "", false, false, 0, nil)
	if leftRead["ownerAgentId"] != "proud-james" {
		t.Fatalf("left owner ownerAgentId = %v, want proud-james", leftRead["ownerAgentId"])
	}
	// Old in-progress work under a left owner marks inFlight but stays stale.
	leftTask := f.inProgressTask(f.leaderA, reqLeft, "orphan work")
	assertOwnerProjection(t, f.readReq(f.leaderA, reqLeft), "left", "", false, true, 1, []string{leftTask})

	// Unowned (cos-created, no ownerAgentId).
	reqUnowned := f.createByCoS("unowned", "")
	unownedRead := f.readReq(f.leaderA, reqUnowned)
	assertOwnerProjection(t, unownedRead, "none", "", false, false, 0, nil)
	if unownedRead["ownerAgentId"] != "" {
		t.Fatalf("unowned ownerAgentId = %v, want empty", unownedRead["ownerAgentId"])
	}
}

// TestIssueNonLeaderOwnerTreatedAsLeftAndClaimable covers the `left`
// definition for an existing agent that is no longer a leader (for example an
// old cos/niuma owner left behind after role changes).
func TestIssueNonLeaderOwnerTreatedAsLeftAndClaimable(t *testing.T) {
	f := newOwnerFixture(t)
	req := f.createOwned(f.leaderB, "non-leader-owner")
	if _, err := f.env.db.Exec(`UPDATE issues SET owner_agent_id = ? WHERE id = ?`, f.sec, req); err != nil {
		t.Fatalf("set non-leader owner: %v", err)
	}
	assertOwnerProjection(t, f.readReq(f.leaderA, req), "left", f.nameSec, false, false, 0, nil)

	old := f.touchOld(req)
	res, toolErr := f.owner(f.leaderA, req, "claim", "", "claim from non-leader owner")
	if toolErr != nil {
		t.Fatalf("leader claim from non-leader owner: %v", toolErr)
	}
	if res["changed"] != true || res["previousOwnerAgentId"] != f.sec {
		t.Fatalf("claim from non-leader owner result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameA, false, false, 0, nil)
	if after := f.stored(req); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("claim from non-leader owner stored = %+v", after)
	}
	audits := f.audits(req)
	if len(audits) != 1 || audits[0].Action != "issue.claim" || audits[0].Actor != f.leaderA ||
		audits[0].Detail["from"] != f.sec || audits[0].Detail["to"] != f.leaderA ||
		audits[0].Detail["fromOwnerStatus"] != "left" {
		t.Fatalf("claim from non-leader owner audit = %+v", audits)
	}
}

// TestIssueClaimLifecycle covers claim permissions for unowned, left,
// archived and active-other owners, audit rows, updated_at, preservation, and
// the in-flight guard.
func TestIssueClaimLifecycle(t *testing.T) {
	f := newOwnerFixture(t)

	// --- unowned issue with in-progress work: claimable by a leader ---
	reqUnowned := f.createByCoS("claim-unowned", "")
	preTask := f.inProgressTask(f.leaderA, reqUnowned, "unowned work")
	before := f.stored(reqUnowned)
	old := f.touchOld(reqUnowned)
	res, toolErr := f.owner(f.leaderA, reqUnowned, "claim", "", "taking over unowned work")
	if toolErr != nil {
		t.Fatalf("leader claim unowned: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != "" {
		t.Fatalf("claim result = %v", res)
	}
	claimed := res["issue"].(map[string]any)
	if claimed["ownerAgentId"] != f.leaderA {
		t.Fatalf("claimed ownerAgentId = %v, want %s", claimed["ownerAgentId"], f.leaderA)
	}
	assertOwnerProjection(t, claimed, "active", f.nameA, false, true, 1, []string{preTask})
	after := f.stored(reqUnowned)
	if after.OwnerAgentID != f.leaderA || after.Status != before.Status || after.Title != before.Title ||
		after.Goal != before.Goal || after.Acceptance != before.Acceptance {
		t.Fatalf("claim changed more than owner: before=%+v after=%+v", before, after)
	}
	if after.UpdatedAt == old {
		t.Fatalf("claim did not bump updated_at (still %s)", old)
	}
	task, found, err := f.env.store.GetTask(f.ctx, preTask)
	if err != nil || !found || task.Status != shared.TaskInProgress || task.Branch != "feat/owner-lifecycle" {
		t.Fatalf("claim did not preserve in-progress task: %+v found=%v err=%v", task, found, err)
	}
	audits := f.audits(reqUnowned)
	if len(audits) != 1 {
		t.Fatalf("claim audits = %d, want 1: %+v", len(audits), audits)
	}
	a := audits[0]
	if a.Actor != f.leaderA || a.Action != "issue.claim" || a.DelegatedBy != "" || a.CreatedAt == "" {
		t.Fatalf("claim audit row = %+v", a)
	}
	if a.Detail["from"] != "" || a.Detail["to"] != f.leaderA || a.Detail["fromOwnerStatus"] != "none" ||
		a.Detail["reason"] != "taking over unowned work" || a.Detail["override"] != false ||
		a.Detail["inFlight"] != true || a.Detail["inFlightTaskCount"] != float64(1) ||
		!reflect.DeepEqual(ownerDetailStrings(t, a.Detail["inFlightTaskIds"]), []string{preTask}) {
		t.Fatalf("claim audit detail = %#v", a.Detail)
	}

	// --- protected: another leader cannot claim/transfer/release ---
	for _, tc := range []struct {
		name   string
		action string
		target string
	}{
		{"claim", "claim", ""},
		{"transfer", "transfer", f.leaderB},
		{"release", "release", ""},
	} {
		old = f.touchOld(reqUnowned)
		_, toolErr := f.owner(f.leaderB, reqUnowned, tc.action, tc.target, "should be denied")
		requireOwnerProtectedError(t, toolErr, reqUnowned, f.leaderA, f.nameA, tc.action, []string{preTask}, false)
		if got := f.stored(reqUnowned); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
			t.Fatalf("%s on protected issue changed state: %+v", tc.name, got)
		}
		if got := len(f.audits(reqUnowned)); got != 1 {
			t.Fatalf("%s on protected issue wrote audit rows: %d", tc.name, got)
		}
	}
	// Even the cos is a non-Boss actor for an active in-flight owner.
	old = f.touchOld(reqUnowned)
	_, toolErr = f.owner(f.sec, reqUnowned, "claim", f.leaderC, "cos should be denied")
	requireOwnerProtectedError(t, toolErr, reqUnowned, f.leaderA, f.nameA, "claim", []string{preTask}, false)
	if got := f.stored(reqUnowned); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("cos claim on protected issue changed state: %+v", got)
	}

	// --- left owner (missing agent): claimable without Boss ---
	reqLeft := f.createOwned(f.leaderB, "claim-left")
	if _, err := f.env.db.Exec(`UPDATE issues SET owner_agent_id = 'proud-james' WHERE id = ?`, reqLeft); err != nil {
		t.Fatalf("simulate left owner: %v", err)
	}
	leftTask := f.inProgressTask(f.leaderA, reqLeft, "left-owner work")
	old = f.touchOld(reqLeft)
	res, toolErr = f.owner(f.leaderA, reqLeft, "claim", "", "stale owner left")
	if toolErr != nil {
		t.Fatalf("leader claim left-owner issue: %v", toolErr)
	}
	if res["changed"] != true || res["previousOwnerAgentId"] != "proud-james" {
		t.Fatalf("left claim result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameA, false, true, 1, []string{leftTask})
	if after := f.stored(reqLeft); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("left claim stored = %+v", after)
	}
	if audits := f.audits(reqLeft); len(audits) != 1 || audits[0].Action != "issue.claim" ||
		audits[0].Detail["from"] != "proud-james" || audits[0].Detail["to"] != f.leaderA ||
		audits[0].Detail["fromOwnerStatus"] != "left" || audits[0].Detail["inFlight"] != true {
		t.Fatalf("left claim audit = %+v", f.audits(reqLeft))
	}

	// --- archived owner with old in-progress work: claimable without Boss ---
	reqArch := f.createOwned(f.leaderC, "claim-archived")
	archTask := f.inProgressTask(f.leaderC, reqArch, "archived-owner work")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderC, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader C: %v", err)
	}
	old = f.touchOld(reqArch)
	res, toolErr = f.owner(f.leaderB, reqArch, "claim", "", "stale owner archived")
	if toolErr != nil {
		t.Fatalf("leader claim archived-owner issue: %v", toolErr)
	}
	if res["changed"] != true || res["previousOwnerAgentId"] != f.leaderC {
		t.Fatalf("archived claim result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameB, false, true, 1, []string{archTask})
	if after := f.stored(reqArch); after.OwnerAgentID != f.leaderB || after.UpdatedAt == old {
		t.Fatalf("archived claim stored = %+v", after)
	}
	audits = f.audits(reqArch)
	if len(audits) != 1 || audits[0].Action != "issue.claim" || audits[0].Actor != f.leaderB ||
		audits[0].Detail["from"] != f.leaderC || audits[0].Detail["fromOwnerStatus"] != "archived" {
		t.Fatalf("archived claim audit = %+v", audits)
	}

	// --- cos can claim unowned/stale for an active leader ---
	reqSec := f.createByCoS("sec-claim", "")
	old = f.touchOld(reqSec)
	res, toolErr = f.owner(f.sec, reqSec, "claim", f.leaderA, "assign to leader A")
	if toolErr != nil {
		t.Fatalf("cos claim unowned: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != "" {
		t.Fatalf("cos claim result = %v", res)
	}
	secClaimed := res["issue"].(map[string]any)
	if secClaimed["ownerAgentId"] != f.leaderA {
		t.Fatalf("cos claim owner = %v, want %s", secClaimed["ownerAgentId"], f.leaderA)
	}
	assertOwnerProjection(t, secClaimed, "active", f.nameA, false, false, 0, nil)
	audits = f.audits(reqSec)
	if len(audits) != 1 || audits[0].Actor != f.sec || audits[0].Action != "issue.claim" ||
		audits[0].DelegatedBy != shared.BossMemberID || audits[0].Detail["actorRole"] != shared.RoleCoS ||
		audits[0].Detail["to"] != f.leaderA || audits[0].Detail["fromOwnerStatus"] != "none" {
		t.Fatalf("cos claim audit = %+v", audits)
	}
	if after := f.stored(reqSec); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("cos claim stored = %+v", after)
	}

	// --- a leader may only claim for themselves ---
	reqOther := f.createByCoS("leader-claim-other", "")
	old = f.touchOld(reqOther)
	_, toolErr = f.owner(f.leaderA, reqOther, "claim", f.leaderB, "assign B")
	requireOwnerErr(t, toolErr, shared.CodeForbidden, "leaders can only claim an issue for themselves", "/api/v1/issues/"+reqOther+"/owner")
	if got := f.stored(reqOther); got.OwnerAgentID != "" || got.UpdatedAt != old {
		t.Fatalf("leader claim-for-other changed state: %+v", got)
	}
	if got := len(f.audits(reqOther)); got != 0 {
		t.Fatalf("leader claim-for-other wrote audits: %d", got)
	}

	// --- another active, NOT in-flight owner: any leader may claim (for
	// themselves), transfer (to an active leader) or release; all audited. ---
	// leaderC was archived earlier in this test: use a fresh active leader as
	// the transfer target for the non-in-flight ownership cases below.
	leaderD, _, _ := f.env.createLeader("Leader D")
	for _, tc := range []struct {
		name   string
		action string
		target string
		want   string
	}{
		{"claim", "claim", "", f.leaderA},
		{"transfer", "transfer", leaderD, leaderD},
		{"release", "release", "", ""},
	} {
		reqActive := f.createOwned(f.leaderB, "active-idle-"+tc.name)
		old = f.touchOld(reqActive)
		cRes, cErr := f.owner(f.leaderA, reqActive, tc.action, tc.target, "change active non-in-flight issue")
		if cErr != nil {
			t.Fatalf("leader %s on active non-in-flight issue: %v", tc.name, cErr)
		}
		if cRes["changed"] != true || cRes["action"] != tc.action || cRes["previousOwnerAgentId"] != f.leaderB {
			t.Fatalf("leader %s on active non-in-flight result = %v", tc.name, cRes)
		}
		if got := cRes["issue"].(map[string]any)["ownerAgentId"]; got != tc.want {
			t.Fatalf("leader %s on active non-in-flight owner = %v, want %q", tc.name, got, tc.want)
		}
		if after := f.stored(reqActive); after.OwnerAgentID != tc.want || after.UpdatedAt == old {
			t.Fatalf("leader %s on active non-in-flight stored = %+v", tc.name, after)
		}
		audits := f.audits(reqActive)
		if len(audits) != 1 || audits[0].Actor != f.leaderA || audits[0].Action != "issue."+tc.action ||
			audits[0].Detail["from"] != f.leaderB || audits[0].Detail["to"] != tc.want ||
			audits[0].Detail["fromOwnerStatus"] != "active" || audits[0].Detail["inFlight"] != false {
			t.Fatalf("leader %s on active non-in-flight audit = %+v", tc.name, audits)
		}
	}

	// A leader transferring an active-other non-in-flight issue to
	// themselves is allowed (target self).
	reqSelfTransfer := f.createOwned(f.leaderB, "active-idle-self-transfer")
	old = f.touchOld(reqSelfTransfer)
	res, toolErr = f.owner(f.leaderA, reqSelfTransfer, "transfer", f.leaderA, "take it myself")
	if toolErr != nil {
		t.Fatalf("leader transfer active non-in-flight to self: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" ||
		res["issue"].(map[string]any)["ownerAgentId"] != f.leaderA {
		t.Fatalf("leader transfer active non-in-flight to self result = %v", res)
	}
	if after := f.stored(reqSelfTransfer); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("leader transfer active non-in-flight to self stored = %+v", after)
	}

	// --- unowned / stale (left) non-in-flight owners: leaders may now also
	// transfer or release, not only claim. ---
	reqUnownedMove := f.createByCoS("unowned-leader-move", "")
	old = f.touchOld(reqUnownedMove)
	res, toolErr = f.owner(f.leaderA, reqUnownedMove, "transfer", leaderD, "hand unowned work to D")
	if toolErr != nil {
		t.Fatalf("leader transfer unowned non-in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" ||
		res["issue"].(map[string]any)["ownerAgentId"] != leaderD ||
		res["previousOwnerAgentId"] != "" {
		t.Fatalf("leader transfer unowned non-in-flight result = %v", res)
	}
	audits = f.audits(reqUnownedMove)
	if len(audits) != 1 || audits[0].Actor != f.leaderA || audits[0].Action != "issue.transfer" ||
		audits[0].Detail["from"] != "" || audits[0].Detail["to"] != leaderD ||
		audits[0].Detail["fromOwnerStatus"] != "none" {
		t.Fatalf("leader transfer unowned non-in-flight audit = %+v", audits)
	}

	reqLeftMove := f.createOwned(f.leaderB, "left-leader-release")
	if _, err := f.env.db.Exec(`UPDATE issues SET owner_agent_id = 'proud-james' WHERE id = ?`, reqLeftMove); err != nil {
		t.Fatalf("simulate left owner: %v", err)
	}
	old = f.touchOld(reqLeftMove)
	res, toolErr = f.owner(f.leaderA, reqLeftMove, "release", "", "clean stale owner")
	if toolErr != nil {
		t.Fatalf("leader release left non-in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" ||
		res["issue"].(map[string]any)["ownerAgentId"] != "" ||
		res["previousOwnerAgentId"] != "proud-james" {
		t.Fatalf("leader release left non-in-flight result = %v", res)
	}
	if after := f.stored(reqLeftMove); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("leader release left non-in-flight stored = %+v", after)
	}

	// --- the cos may reassign an active non-in-flight issue ---
	reqReassign := f.createOwned(f.leaderB, "active-idle-reassign")
	old = f.touchOld(reqReassign)
	res, toolErr = f.owner(f.sec, reqReassign, "claim", f.leaderA, "boss asked to rebalance")
	if toolErr != nil {
		t.Fatalf("cos claim active non-in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != f.leaderB {
		t.Fatalf("cos reassign result = %v", res)
	}
	reassigned := res["issue"].(map[string]any)
	if reassigned["ownerAgentId"] != f.leaderA {
		t.Fatalf("cos reassign owner = %v, want %s", reassigned["ownerAgentId"], f.leaderA)
	}
	assertOwnerProjection(t, reassigned, "active", f.nameA, false, false, 0, nil)
	audits = f.audits(reqReassign)
	if len(audits) != 1 || audits[0].Actor != f.sec || audits[0].Action != "issue.claim" ||
		audits[0].Detail["from"] != f.leaderB || audits[0].Detail["to"] != f.leaderA ||
		audits[0].Detail["fromOwnerStatus"] != "active" || audits[0].Detail["inFlight"] != false {
		t.Fatalf("cos reassign audit = %+v", audits)
	}
	if after := f.stored(reqReassign); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("cos reassign stored = %+v", after)
	}

	// --- idempotent no-ops do not bump updated_at or write audits ---
	reqNoop := f.createOwned(f.leaderA, "noop")
	old = f.touchOld(reqNoop)
	res, toolErr = f.owner(f.leaderA, reqNoop, "claim", "", "already mine")
	if toolErr != nil {
		t.Fatalf("owner claim no-op: %v", toolErr)
	}
	if res["changed"] != false || res["previousOwnerAgentId"] != f.leaderA || res["action"] != "claim" {
		t.Fatalf("owner claim no-op result = %v", res)
	}
	if got := f.stored(reqNoop); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("owner claim no-op changed state: %+v", got)
	}
	if got := len(f.audits(reqNoop)); got != 0 {
		t.Fatalf("owner claim no-op wrote audits: %d", got)
	}
	reqEmpty := f.createByCoS("already-unowned", "")
	old = f.touchOld(reqEmpty)
	res, toolErr = f.owner(f.sec, reqEmpty, "release", "", "nothing to release")
	if toolErr != nil {
		t.Fatalf("release unowned no-op: %v", toolErr)
	}
	if res["changed"] != false || res["previousOwnerAgentId"] != "" || res["action"] != "release" {
		t.Fatalf("release unowned no-op result = %v", res)
	}
	if got := f.stored(reqEmpty); got.OwnerAgentID != "" || got.UpdatedAt != old {
		t.Fatalf("release unowned no-op changed state: %+v", got)
	}
	if got := len(f.audits(reqEmpty)); got != 0 {
		t.Fatalf("release unowned no-op wrote audits: %d", got)
	}

	// --- owner releases own in-flight issue; work is preserved and the
	// now-unowned issue is claimable even with in-flight tasks ---
	reqRelease := f.createOwned(f.leaderA, "owner-release")
	ownTask := f.inProgressTask(f.leaderA, reqRelease, "own in-flight work")
	old = f.touchOld(reqRelease)
	res, toolErr = f.owner(f.leaderA, reqRelease, "release", "", "handing back to pool")
	if toolErr != nil {
		t.Fatalf("owner release own in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("owner release result = %v", res)
	}
	released := res["issue"].(map[string]any)
	if released["ownerAgentId"] != "" {
		t.Fatalf("released ownerAgentId = %v, want empty", released["ownerAgentId"])
	}
	assertOwnerProjection(t, released, "none", "", false, true, 1, []string{ownTask})
	if after := f.stored(reqRelease); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("release stored = %+v", after)
	}
	if task, found, err := f.env.store.GetTask(f.ctx, ownTask); err != nil || !found || task.Status != shared.TaskInProgress {
		t.Fatalf("release did not preserve in-progress task: %+v found=%v err=%v", task, found, err)
	}
	audits = f.audits(reqRelease)
	if len(audits) != 1 || audits[0].Actor != f.leaderA || audits[0].Action != "issue.release" ||
		audits[0].Detail["from"] != f.leaderA || audits[0].Detail["to"] != "" ||
		audits[0].Detail["fromOwnerStatus"] != "active" || audits[0].Detail["inFlight"] != true ||
		audits[0].Detail["reason"] != "handing back to pool" {
		t.Fatalf("release audit = %+v", audits)
	}
	res, toolErr = f.owner(f.leaderB, reqRelease, "claim", "", "pick up released work")
	if toolErr != nil {
		t.Fatalf("claim released issue: %v", toolErr)
	}
	if res["previousOwnerAgentId"] != "" || res["issue"].(map[string]any)["ownerAgentId"] != f.leaderB {
		t.Fatalf("claim after release result = %v", res)
	}
	audits = f.audits(reqRelease)
	if len(audits) != 2 || audits[1].Action != "issue.claim" || audits[1].Detail["from"] != "" ||
		audits[1].Detail["fromOwnerStatus"] != "none" || audits[1].Detail["to"] != f.leaderB {
		t.Fatalf("claim-after-release audits = %+v", audits)
	}
}

// TestIssueTransferAndReleaseLifecycle covers transfer/release target
// validation, cos powers on non-in-flight issues, and self
// handover while in flight.
func TestIssueTransferAndReleaseLifecycle(t *testing.T) {
	f := newOwnerFixture(t)

	req := f.createOwned(f.leaderA, "transfer-inflight")
	task := f.inProgressTask(f.leaderA, req, "active work")
	old := f.touchOld(req)
	res, toolErr := f.owner(f.leaderA, req, "transfer", f.leaderC, "hand over to C")
	if toolErr != nil {
		t.Fatalf("owner transfer own in-flight issue: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("transfer result = %v", res)
	}
	transferred := res["issue"].(map[string]any)
	if transferred["ownerAgentId"] != f.leaderC {
		t.Fatalf("transferred owner = %v, want %s", transferred["ownerAgentId"], f.leaderC)
	}
	assertOwnerProjection(t, transferred, "active", f.nameC, false, true, 1, []string{task})
	if after := f.stored(req); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old {
		t.Fatalf("transfer stored = %+v", after)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, task); err != nil || !found || taskAfter.Status != shared.TaskInProgress {
		t.Fatalf("transfer did not preserve task: %+v found=%v err=%v", taskAfter, found, err)
	}
	audits := f.audits(req)
	if len(audits) != 1 || audits[0].Actor != f.leaderA || audits[0].Action != "issue.transfer" ||
		audits[0].Detail["from"] != f.leaderA || audits[0].Detail["to"] != f.leaderC ||
		audits[0].Detail["fromOwnerStatus"] != "active" || audits[0].Detail["inFlight"] != true ||
		audits[0].Detail["reason"] != "hand over to C" {
		t.Fatalf("transfer audit = %+v", audits)
	}

	// The previous owner is now a non-owner and the new owner is in flight:
	// the guard protects the new owner from the old one.
	old = f.touchOld(req)
	_, toolErr = f.owner(f.leaderA, req, "release", "", "take it back")
	requireOwnerProtectedError(t, toolErr, req, f.leaderC, f.nameC, "release", []string{task}, false)
	if got := f.stored(req); got.OwnerAgentID != f.leaderC || got.UpdatedAt != old {
		t.Fatalf("old owner release changed state: %+v", got)
	}
	_, toolErr = f.owner(f.sec, req, "release", "", "cos release in-flight")
	requireOwnerProtectedError(t, toolErr, req, f.leaderC, f.nameC, "release", []string{task}, false)

	// --- target validation ---
	reqTarget := f.createOwned(f.leaderA, "transfer-target-validation")
	old = f.touchOld(reqTarget)
	_, toolErr = f.owner(f.leaderA, reqTarget, "transfer", "ghost-leader", "nobody")
	requireOwnerErr(t, toolErr, shared.CodeNotFound, "owner agent not found", "")
	_, toolErr = f.owner(f.leaderA, reqTarget, "transfer", f.sec, "not a leader")
	requireOwnerErr(t, toolErr, shared.CodeBadArg, "active (non-archived) leader", "")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderB, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader B: %v", err)
	}
	_, toolErr = f.owner(f.leaderA, reqTarget, "transfer", f.leaderB, "archived target")
	requireOwnerErr(t, toolErr, shared.CodeBadArg, "active (non-archived) leader", "")
	if got := f.stored(reqTarget); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("invalid transfer target changed state: %+v", got)
	}
	if got := len(f.audits(reqTarget)); got != 0 {
		t.Fatalf("invalid transfer target wrote audits: %d", got)
	}

	// Transfer to the current owner is an idempotent no-op.
	old = f.touchOld(reqTarget)
	res, toolErr = f.owner(f.leaderA, reqTarget, "transfer", f.leaderA, "self")
	if toolErr != nil {
		t.Fatalf("transfer to self: %v", toolErr)
	}
	if res["changed"] != false || res["previousOwnerAgentId"] != f.leaderA || res["action"] != "transfer" {
		t.Fatalf("transfer-to-self result = %v", res)
	}
	if got := f.stored(reqTarget); got.UpdatedAt != old {
		t.Fatalf("transfer-to-self bumped updated_at: %+v", got)
	}
	if got := len(f.audits(reqTarget)); got != 0 {
		t.Fatalf("transfer-to-self wrote audits: %d", got)
	}

	// A non-owner leader may now take over an active, non-in-flight issue
	// even by transferring it to themselves (target self).
	reqLeaderTakeover := f.createOwned(f.leaderA, "leader-takeover")
	old = f.touchOld(reqLeaderTakeover)
	res, toolErr = f.owner(f.leaderC, reqLeaderTakeover, "transfer", f.leaderC, "take idle issue")
	if toolErr != nil {
		t.Fatalf("non-owner leader transfer of active non-in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" ||
		res["issue"].(map[string]any)["ownerAgentId"] != f.leaderC ||
		res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("non-owner leader transfer result = %v", res)
	}
	if after := f.stored(reqLeaderTakeover); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old {
		t.Fatalf("non-owner leader transfer stored = %+v", after)
	}

	// CoS may transfer an active non-in-flight issue to another
	// active leader, and may release it.
	old = f.touchOld(reqTarget)
	res, toolErr = f.owner(f.sec, reqTarget, "transfer", f.leaderC, "rebalance workload")
	if toolErr != nil {
		t.Fatalf("cos transfer active non-in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" || res["previousOwnerAgentId"] != f.leaderA ||
		res["issue"].(map[string]any)["ownerAgentId"] != f.leaderC {
		t.Fatalf("cos transfer result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameC, false, false, 0, nil)
	audits = f.audits(reqTarget)
	if len(audits) != 1 || audits[0].Actor != f.sec || audits[0].Action != "issue.transfer" ||
		audits[0].DelegatedBy != shared.BossMemberID || audits[0].Detail["from"] != f.leaderA ||
		audits[0].Detail["to"] != f.leaderC || audits[0].Detail["inFlight"] != false {
		t.Fatalf("cos transfer audit = %+v", audits)
	}
	if after := f.stored(reqTarget); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old {
		t.Fatalf("cos transfer stored = %+v", after)
	}
	old = f.touchOld(reqTarget)
	res, toolErr = f.owner(f.sec, reqTarget, "release", "", "return to pool")
	if toolErr != nil {
		t.Fatalf("cos release active non-in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != f.leaderC ||
		res["issue"].(map[string]any)["ownerAgentId"] != "" {
		t.Fatalf("cos release result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, false, 0, nil)
	audits = f.audits(reqTarget)
	if len(audits) != 2 || audits[1].Actor != f.sec || audits[1].Action != "issue.release" ||
		audits[1].Detail["from"] != f.leaderC || audits[1].Detail["to"] != "" ||
		audits[1].Detail["fromOwnerStatus"] != "active" {
		t.Fatalf("cos release audit = %+v", audits)
	}
	if after := f.stored(reqTarget); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("cos release stored = %+v", after)
	}

	// Owner C may release their own in-flight issue (req); tasks remain.
	old = f.touchOld(req)
	res, toolErr = f.owner(f.leaderC, req, "release", "", "owner done")
	if toolErr != nil {
		t.Fatalf("owner release own in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != f.leaderC {
		t.Fatalf("owner release in-flight result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, true, 1, []string{task})
	if after := f.stored(req); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("owner release in-flight stored = %+v", after)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, task); err != nil || !found || taskAfter.Status != shared.TaskInProgress {
		t.Fatalf("release did not preserve in-flight task: %+v found=%v err=%v", taskAfter, found, err)
	}
}

// TestIssueOwnerArgumentValidation covers malformed MCP arguments.
func TestIssueOwnerArgumentValidation(t *testing.T) {
	f := newOwnerFixture(t)
	req := f.createOwned(f.leaderA, "arg-validation")
	old := f.touchOld(req)

	call := func(args map[string]any) *shared.Error {
		t.Helper()
		_, toolErr := f.env.callTool(f.leaderA, "issue_owner", args)
		return toolErr
	}
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "steal"}), shared.CodeBadArg, "action must be claim, transfer, or release", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "transfer"}), shared.CodeBadArg, "ownerAgentId is required for transfer", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "release", "ownerAgentId": f.leaderB}), shared.CodeBadArg, "release takes no ownerAgentId", "")
	requireOwnerErr(t, call(map[string]any{"issueId": "", "action": "claim"}), shared.CodeBadArg, "issueId is required", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "claim", "reason": strings.Repeat("x", 2001)}), shared.CodeBadArg, "reason is too long", "")
	// niuma cannot use ownership tools.
	worker, _, _ := f.env.spawnWorker(f.leaderA, map[string]any{"name": "Dev"})
	_, toolErr := f.env.callTool(worker, "issue_owner", map[string]any{"issueId": req, "action": "claim"})
	requireOwnerErr(t, toolErr, shared.CodeToolForbidden, "only allowed for leaders and the cos", "")
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("invalid ownership args changed state: %+v", got)
	}
	if got := len(f.audits(req)); got != 0 {
		t.Fatalf("invalid ownership args wrote audits: %d", got)
	}
}

// TestIssueUpdateRejectsOwnerAgentId covers the T2 permission matrix for
// ownership fields on issue_update: the CoS may assign/release an active
// leader via ownerAgentId (audited as issue.update), the responsible leader
// cannot send ownerAgentId (or any non-frame field) and writes nothing, and
// invalid CoS ownership targets are BAD_ARG.
func TestIssueUpdateRejectsOwnerAgentId(t *testing.T) {
	f := newOwnerFixture(t)
	req := f.createOwned(f.leaderA, "issue-update-owner-key")
	old := f.touchOld(req)
	auditTotal := func() int {
		t.Helper()
		var n int
		if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
			t.Fatalf("count audit_log: %v", err)
		}
		return n
	}

	// Leader with any extra field (including ownerAgentId) is FORBIDDEN as a
	// whole call: nothing is written or audited.
	baseAudits := auditTotal()
	for _, tc := range []struct {
		name string
		args map[string]any
		code string
	}{
		{"ownerAgentId", map[string]any{"issueId": req, "ownerAgentId": f.leaderB}, shared.CodeForbidden},
		{"ownerAgentId empty", map[string]any{"issueId": req, "ownerAgentId": ""}, shared.CodeForbidden},
		{"ownerAgentId null", map[string]any{"issueId": req, "ownerAgentId": nil}, shared.CodeBadArg},
		{"title", map[string]any{"issueId": req, "title": "should-not-apply"}, shared.CodeForbidden},
		{"status", map[string]any{"issueId": req, "status": shared.IssueOpen}, shared.CodeForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, toolErr := f.env.callTool(f.leaderA, "issue_update", tc.args)
			requireOwnerErr(t, toolErr, tc.code, "", "")
			if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.Title != "issue-update-owner-key" || got.UpdatedAt != old || got.Frame != "" {
				t.Fatalf("rejected issue_update changed state: %+v", got)
			}
			if got := auditTotal(); got != baseAudits {
				t.Fatalf("rejected issue_update wrote audits: %d -> %d", baseAudits, got)
			}
		})
	}

	// Leader sending frame plus ownerAgentId is rejected as a whole.
	if _, toolErr := f.env.callTool(f.leaderA, "issue_update", map[string]any{
		"issueId": req, "frame": "x", "ownerAgentId": f.leaderB,
	}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("leader frame+ownerAgentId: want FORBIDDEN, got %v", toolErr)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.Frame != "" || got.UpdatedAt != old {
		t.Fatalf("leader frame+ownerAgentId changed state: %+v", got)
	}
	if got := auditTotal(); got != baseAudits {
		t.Fatalf("leader frame+ownerAgentId wrote audits: %d -> %d", baseAudits, got)
	}

	// CoS can assign and release ownership via issue_update, audited as
	// issue.update with before/after details.
	updated, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": req, "ownerAgentId": f.leaderB,
	})
	if toolErr != nil {
		t.Fatalf("cos issue_update owner: %v", toolErr)
	}
	if got := updated.(map[string]any); got["ownerAgentId"] != f.leaderB || got["ownerName"] != f.nameB {
		t.Fatalf("cos issue_update owner result = %v", got)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderB || got.UpdatedAt == old {
		t.Fatalf("cos issue_update owner stored = %+v", got)
	}
	var auditDetail string
	if err := f.env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'issue.update' AND target = ? ORDER BY id DESC LIMIT 1`, req).Scan(&auditDetail); err != nil {
		t.Fatalf("read issue.update audit: %v", err)
	}
	detail := map[string]any{}
	if err := json.Unmarshal([]byte(auditDetail), &detail); err != nil {
		t.Fatalf("decode issue.update detail: %v", err)
	}
	if !strings.Contains(fmt.Sprint(detail["changed"]), "ownerAgentId") ||
		!strings.Contains(fmt.Sprint(detail["previousOwnerAgentId"]), f.leaderA) ||
		!strings.Contains(fmt.Sprint(detail["ownerAgentId"]), f.leaderB) {
		t.Fatalf("owner issue.update audit detail = %s", auditDetail)
	}
	released, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": req, "ownerAgentId": "",
	})
	if toolErr != nil || released.(map[string]any)["ownerAgentId"] != "" {
		t.Fatalf("cos issue_update release: %v err=%v", released, toolErr)
	}

	// CoS ownership validation: non-leader target is BAD_ARG and writes nothing.
	beforeBad := auditTotal()
	_, toolErr = f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": req, "ownerAgentId": f.sec,
	})
	requireOwnerErr(t, toolErr, shared.CodeBadArg, "active (non-archived) leader", "")
	if got := f.stored(req); got.OwnerAgentID != "" {
		t.Fatalf("invalid cos owner target changed state: %+v", got)
	}
	if got := auditTotal(); got != beforeBad {
		t.Fatalf("invalid cos owner target wrote audits: %d -> %d", beforeBad, got)
	}

	// Missing issueId is BAD_ARG; CoS can still update ordinary fields.
	if _, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{"title": "no-id"}); toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "issueId") {
		t.Fatalf("missing issueId: want BAD_ARG, got %v", toolErr)
	}
	secUpdated, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": req, "title": "renamed-without-owner",
	})
	if toolErr != nil {
		t.Fatalf("normal cos issue_update: %v", toolErr)
	}
	if got := secUpdated.(map[string]any); got["title"] != "renamed-without-owner" {
		t.Fatalf("normal cos issue_update result = %v", got)
	}
	if got := f.stored(req); got.UpdatedAt == old || got.Title != "renamed-without-owner" || got.OwnerAgentID != "" {
		t.Fatalf("normal cos issue_update stored = %+v", got)
	}
}
