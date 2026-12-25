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

// requireIssueOwnerDenied asserts a rejected issue_owner call writes
// nothing: same stored issue (including updated_at) and no ownership audit.
func (f *ownerFixture) requireIssueOwnerDenied(actor, reqID, action, owner, reason, wantCode, msgContains string) {
	f.t.Helper()
	before := f.stored(reqID)
	beforeAudits := len(f.audits(reqID))
	_, toolErr := f.owner(actor, reqID, action, owner, reason)
	if toolErr == nil {
		f.t.Fatalf("issue_owner(%s, %s, %s) succeeded, want %s", actor, reqID, action, wantCode)
	}
	if toolErr.Code != wantCode {
		f.t.Fatalf("issue_owner(%s, %s) code = %q, want %q (%v)", actor, reqID, toolErr.Code, wantCode, toolErr)
	}
	if msgContains != "" && !strings.Contains(toolErr.Message, msgContains) {
		f.t.Fatalf("issue_owner(%s, %s) message = %q, want containing %q", actor, reqID, toolErr.Message, msgContains)
	}
	if after := f.stored(reqID); !reflect.DeepEqual(before, after) {
		f.t.Fatalf("rejected issue_owner changed stored issue:\nbefore=%+v\nafter=%+v", before, after)
	}
	if got := len(f.audits(reqID)); got != beforeAudits {
		f.t.Fatalf("rejected issue_owner wrote ownership audits: %d -> %d", beforeAudits, got)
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
	f.requireIssueOwnerDenied(f.leaderA, req, "claim", "", "leader cannot claim", shared.CodeToolForbidden, "cos")
	_ = old
	res, toolErr := f.owner(f.sec, req, "claim", f.leaderA, "cos claims from non-leader owner")
	if toolErr != nil {
		t.Fatalf("cos claim from non-leader owner: %v", toolErr)
	}
	if res["changed"] != true || res["previousOwnerAgentId"] != f.sec {
		t.Fatalf("claim from non-leader owner result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameA, false, false, 0, nil)
	if after := f.stored(req); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("claim from non-leader owner stored = %+v", after)
	}
	audits := f.audits(req)
	if len(audits) != 1 || audits[0].Action != "issue.claim" || audits[0].Actor != f.sec ||
		audits[0].DelegatedBy != shared.BossMemberID || audits[0].CreatedAt == "" ||
		audits[0].Detail["from"] != f.sec || audits[0].Detail["to"] != f.leaderA ||
		audits[0].Detail["fromOwnerStatus"] != "left" {
		t.Fatalf("claim from non-leader owner audit = %+v", audits)
	}
}

// TestIssueClaimLifecycle covers the CoS-only issue_owner permission matrix:
// leader/Niuma calls are rejected with TOOL_FORBIDDEN and zero writes/audits;
// the CoS may claim/transfer/release unowned, left, archived and active-other
// issues, including active in-flight ones (same permission as issue_update),
// with audit rows, updated_at bumps, work/Frame preservation and no-ops.
func TestIssueClaimLifecycle(t *testing.T) {
	f := newOwnerFixture(t)

	// --- unowned issue with in-progress work: CoS claims, leader denied ---
	reqU := f.createByCoS("claim-unowned", "")
	uTask := f.inProgressTask(f.leaderA, reqU, "unowned work")
	old := f.touchOld(reqU)
	f.requireIssueOwnerDenied(f.leaderA, reqU, "claim", "", "leader cannot claim", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(f.leaderB, reqU, "claim", f.leaderA, "leader cannot assign", shared.CodeToolForbidden, "cos")
	res, toolErr := f.owner(f.sec, reqU, "claim", f.leaderA, "cos takes over unowned work")
	if toolErr != nil {
		t.Fatalf("cos claim unowned in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != "" {
		t.Fatalf("cos claim unowned result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameA, false, true, 1, []string{uTask})
	if after := f.stored(reqU); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old ||
		after.Title != "claim-unowned" || after.Goal != "goal-claim-unowned" {
		t.Fatalf("cos claim unowned stored = %+v", after)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, uTask); err != nil || !found || taskAfter.Status != shared.TaskInProgress {
		t.Fatalf("claimunowned changed task: %+v found=%v err=%v", taskAfter, found, err)
	}
	audits := f.audits(reqU)
	if len(audits) != 1 || audits[0].Action != "issue.claim" || audits[0].Actor != f.sec ||
		audits[0].Detail["from"] != "" || audits[0].Detail["to"] != f.leaderA ||
		audits[0].Detail["fromOwnerStatus"] != "none" || audits[0].Detail["inFlight"] != true ||
		audits[0].Detail["inFlightTaskCount"] != float64(1) ||
		!stringSliceHas(audits[0].Detail["inFlightTaskIds"], uTask) ||
		audits[0].Detail["reason"] != "cos takes over unowned work" {
		t.Fatalf("cos claim unowned audit = %+v", audits)
	}

	// CoS transfer/release/claim while the issue is in flight all succeed;
	// the old Leader-era in-flight block no longer applies to the CoS.
	old = f.touchOld(reqU)
	res, toolErr = f.owner(f.sec, reqU, "transfer", f.leaderB, "cos rebalances in-flight work")
	if toolErr != nil {
		t.Fatalf("cos transfer in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("cos transfer in-flight result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameB, false, true, 1, []string{uTask})
	if after := f.stored(reqU); after.OwnerAgentID != f.leaderB || after.UpdatedAt == old {
		t.Fatalf("cos transfer in-flight stored = %+v", after)
	}
	audits = f.audits(reqU)
	if len(audits) != 2 || audits[1].Action != "issue.transfer" || audits[1].Actor != f.sec ||
		audits[1].Detail["from"] != f.leaderA || audits[1].Detail["to"] != f.leaderB ||
		audits[1].Detail["fromOwnerStatus"] != "active" || audits[1].Detail["inFlight"] != true ||
		!stringSliceHas(audits[1].Detail["inFlightTaskIds"], uTask) {
		t.Fatalf("cos transfer in-flight audit = %+v", audits)
	}
	old = f.touchOld(reqU)
	res, toolErr = f.owner(f.sec, reqU, "release", "", "cos releases in-flight work")
	if toolErr != nil {
		t.Fatalf("cos release in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != f.leaderB {
		t.Fatalf("cos release in-flight result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, true, 1, []string{uTask})
	if after := f.stored(reqU); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("cos release in-flight stored = %+v", after)
	}
	audits = f.audits(reqU)
	if len(audits) != 3 || audits[2].Action != "issue.release" || audits[2].Actor != f.sec ||
		audits[2].Detail["from"] != f.leaderB || audits[2].Detail["to"] != "" ||
		audits[2].Detail["inFlight"] != true || !stringSliceHas(audits[2].Detail["inFlightTaskIds"], uTask) {
		t.Fatalf("cos release in-flight audit = %+v", audits)
	}
	old = f.touchOld(reqU)
	res, toolErr = f.owner(f.sec, reqU, "claim", f.leaderC, "cos claims in-flight work for C")
	if toolErr != nil {
		t.Fatalf("cos claim in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != "" {
		t.Fatalf("cos claim in-flight result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameC, false, true, 1, []string{uTask})
	if after := f.stored(reqU); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old {
		t.Fatalf("cos claim in-flight stored = %+v", after)
	}
	audits = f.audits(reqU)
	if len(audits) != 4 || audits[3].Action != "issue.claim" || audits[3].Actor != f.sec ||
		audits[3].Detail["from"] != "" || audits[3].Detail["to"] != f.leaderC ||
		audits[3].Detail["fromOwnerStatus"] != "none" || audits[3].Detail["inFlight"] != true {
		t.Fatalf("cos claim in-flight audit = %+v", audits)
	}

	// --- left (missing agent) owner in flight: leader denied, CoS claims ---
	reqLeft := f.createOwned(f.leaderB, "claim-left")
	if _, err := f.env.db.Exec(`UPDATE issues SET owner_agent_id = 'proud-james' WHERE id = ?`, reqLeft); err != nil {
		t.Fatalf("simulate left owner: %v", err)
	}
	leftTask := f.inProgressTask(f.leaderA, reqLeft, "left owner work")
	old = f.touchOld(reqLeft)
	f.requireIssueOwnerDenied(f.leaderA, reqLeft, "claim", "", "leader cannot claim left", shared.CodeToolForbidden, "cos")
	res, toolErr = f.owner(f.sec, reqLeft, "claim", f.leaderA, "cos claims left-owner issue")
	if toolErr != nil {
		t.Fatalf("cos claim left owner: %v", toolErr)
	}
	if res["changed"] != true || res["previousOwnerAgentId"] != "proud-james" {
		t.Fatalf("cos claim left owner result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameA, false, true, 1, []string{leftTask})
	if after := f.stored(reqLeft); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("cos claim left owner stored = %+v", after)
	}
	audits = f.audits(reqLeft)
	if len(audits) != 1 || audits[0].Action != "issue.claim" || audits[0].Actor != f.sec ||
		audits[0].Detail["from"] != "proud-james" || audits[0].Detail["to"] != f.leaderA ||
		audits[0].Detail["fromOwnerStatus"] != "left" || audits[0].Detail["inFlight"] != true {
		t.Fatalf("cos claim left owner audit = %+v", audits)
	}

	// --- archived owner with in-flight work: leader denied, CoS claims ---
	reqArch := f.createOwned(f.leaderC, "claim-archived")
	archTask := f.inProgressTask(f.leaderC, reqArch, "archived owner work")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderC, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader C: %v", err)
	}
	old = f.touchOld(reqArch)
	f.requireIssueOwnerDenied(f.leaderB, reqArch, "claim", "", "leader cannot claim archived", shared.CodeToolForbidden, "cos")
	res, toolErr = f.owner(f.sec, reqArch, "claim", f.leaderB, "cos claims archived-owner issue")
	if toolErr != nil {
		t.Fatalf("cos claim archived owner: %v", toolErr)
	}
	if res["changed"] != true || res["previousOwnerAgentId"] != f.leaderC {
		t.Fatalf("cos claim archived owner result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameB, false, true, 1, []string{archTask})
	if after := f.stored(reqArch); after.OwnerAgentID != f.leaderB || after.UpdatedAt == old {
		t.Fatalf("cos claim archived owner stored = %+v", after)
	}
	audits = f.audits(reqArch)
	if len(audits) != 1 || audits[0].Action != "issue.claim" || audits[0].Actor != f.sec ||
		audits[0].Detail["from"] != f.leaderC || audits[0].Detail["to"] != f.leaderB ||
		audits[0].Detail["fromOwnerStatus"] != "archived" || audits[0].Detail["inFlight"] != true {
		t.Fatalf("cos claim archived owner audit = %+v", audits)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, archTask); err != nil || !found || taskAfter.Status != shared.TaskInProgress {
		t.Fatalf("claim archived changed task: %+v found=%v err=%v", taskAfter, found, err)
	}

	// --- active non-in-flight owner: Leader denied for every action;
	// CoS may claim(current)/transfer/release, non-inflight metadata false. ---
	leaderD, _, _ := f.env.createLeader("Leader D")
	reqActive := f.createOwned(f.leaderB, "claim-active")
	old = f.touchOld(reqActive)
	f.requireIssueOwnerDenied(f.leaderA, reqActive, "claim", f.leaderA, "leader cannot claim active", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(f.leaderA, reqActive, "transfer", f.leaderB, "leader cannot transfer", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(f.leaderB, reqActive, "release", "", "owner leader cannot release", shared.CodeToolForbidden, "cos")
	if after := f.stored(reqActive); after.OwnerAgentID != f.leaderB || after.UpdatedAt != old {
		t.Fatalf("rejected active leader calls changed issue: %+v", after)
	}
	if got := len(f.audits(reqActive)); got != 0 {
		t.Fatalf("rejected active leader calls wrote audits: %d", got)
	}
	// CoS claim for current active owner to another leader (claim sets owner).
	res, toolErr = f.owner(f.sec, reqActive, "claim", f.leaderA, "cos claims active for A")
	if toolErr != nil {
		t.Fatalf("cos claim active: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != f.leaderB {
		t.Fatalf("cos claim active result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameA, false, false, 0, nil)
	if after := f.stored(reqActive); after.OwnerAgentID != f.leaderA || after.UpdatedAt == old {
		t.Fatalf("cos claim active stored = %+v", after)
	}
	// CoS transfer active non-inflight.
	old = f.touchOld(reqActive)
	res, toolErr = f.owner(f.sec, reqActive, "transfer", leaderD, "cos transfers active to D")
	if toolErr != nil {
		t.Fatalf("cos transfer active: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("cos transfer active result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.env.agent(leaderD).Name, false, false, 0, nil)
	if after := f.stored(reqActive); after.OwnerAgentID != leaderD || after.UpdatedAt == old {
		t.Fatalf("cos transfer active stored = %+v", after)
	}
	audits = f.audits(reqActive)
	if len(audits) != 2 || audits[0].Action != "issue.claim" || audits[0].Detail["inFlight"] != false ||
		audits[0].Detail["from"] != f.leaderB || audits[0].Detail["to"] != f.leaderA ||
		audits[1].Action != "issue.transfer" || audits[1].Detail["from"] != f.leaderA ||
		audits[1].Detail["to"] != leaderD || audits[1].Detail["inFlight"] != false ||
		audits[1].Detail["fromOwnerStatus"] != "active" {
		t.Fatalf("cos active ownership audits = %+v", audits)
	}
	// CoS release active non-inflight.
	old = f.touchOld(reqActive)
	res, toolErr = f.owner(f.sec, reqActive, "release", "", "cos releases active")
	if toolErr != nil {
		t.Fatalf("cos release active: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != leaderD {
		t.Fatalf("cos release active result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, false, 0, nil)
	if after := f.stored(reqActive); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("cos release active stored = %+v", after)
	}
	audits = f.audits(reqActive)
	if len(audits) != 3 || audits[2].Action != "issue.release" || audits[2].Detail["from"] != leaderD ||
		audits[2].Detail["to"] != "" || audits[2].Detail["inFlight"] != false ||
		audits[2].Detail["fromOwnerStatus"] != "active" {
		t.Fatalf("cos release active audit = %+v", audits)
	}

	// --- CoS release own in-flight issue preserves work, then CoS claims
	// again while it is unowned + in flight. Workspace/Frame untouched. ---
	reqOwn := f.createOwned(f.leaderA, "claim-own")
	ownTask := f.inProgressTask(f.leaderA, reqOwn, "own work")
	if _, toolErr := f.env.callTool(f.leaderA, "issue_update", map[string]any{"issueId": reqOwn, "frame": "own frame"}); toolErr != nil {
		t.Fatalf("owner frame before release: %v", toolErr)
	}
	old = f.touchOld(reqOwn)
	f.requireIssueOwnerDenied(f.leaderA, reqOwn, "release", "", "owner leader cannot release own", shared.CodeToolForbidden, "cos")
	res, toolErr = f.owner(f.sec, reqOwn, "release", "", "cos releases own in-flight issue")
	if toolErr != nil {
		t.Fatalf("cos release own in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("cos release own result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, true, 1, []string{ownTask})
	if after := f.stored(reqOwn); after.OwnerAgentID != "" || after.UpdatedAt == old || after.Frame != "own frame" {
		t.Fatalf("cos release own stored = %+v", after)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, ownTask); err != nil || !found || taskAfter.Status != shared.TaskInProgress || taskAfter.OwnerAgentID != f.leaderA {
		t.Fatalf("release own changed task: %+v found=%v err=%v", taskAfter, found, err)
	}
	res, toolErr = f.owner(f.sec, reqOwn, "claim", f.leaderB, "cos claims released in-flight issue")
	if toolErr != nil {
		t.Fatalf("cos claim released in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "claim" || res["previousOwnerAgentId"] != "" {
		t.Fatalf("cos claim released in-flight result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameB, false, true, 1, []string{ownTask})
	audits = f.audits(reqOwn)
	if len(audits) != 2 || audits[0].Action != "issue.release" || audits[0].Actor != f.sec ||
		audits[0].Detail["from"] != f.leaderA || audits[0].Detail["inFlight"] != true ||
		audits[1].Action != "issue.claim" || audits[1].Actor != f.sec ||
		audits[1].Detail["from"] != "" || audits[1].Detail["to"] != f.leaderB ||
		audits[1].Detail["fromOwnerStatus"] != "none" || audits[1].Detail["inFlight"] != true {
		t.Fatalf("cos own release/claim audits = %+v", audits)
	}

	// --- no-op CoS calls change nothing, bump no updated_at and audit none ---
	reqNoop := f.createOwned(f.leaderA, "claim-noop")
	old = f.touchOld(reqNoop)
	res, toolErr = f.owner(f.sec, reqNoop, "claim", f.leaderA, "already owner")
	if toolErr != nil || res["changed"] != false || res["action"] != "claim" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("no-op cos claim current owner = %v err=%v", res, toolErr)
	}
	if after := f.stored(reqNoop); after.UpdatedAt != old || after.OwnerAgentID != f.leaderA {
		t.Fatalf("no-op cos claim changed issue: %+v", after)
	}
	if got := len(f.audits(reqNoop)); got != 0 {
		t.Fatalf("no-op cos claim wrote audits: %d", got)
	}
	reqNoopU := f.createByCoS("claim-noop-unowned", "")
	old = f.touchOld(reqNoopU)
	res, toolErr = f.owner(f.sec, reqNoopU, "release", "", "already unowned")
	if toolErr != nil || res["changed"] != false || res["action"] != "release" || res["previousOwnerAgentId"] != "" {
		t.Fatalf("no-op cos release unowned = %v err=%v", res, toolErr)
	}
	if after := f.stored(reqNoopU); after.UpdatedAt != old || after.OwnerAgentID != "" {
		t.Fatalf("no-op cos release changed issue: %+v", after)
	}
	if got := len(f.audits(reqNoopU)); got != 0 {
		t.Fatalf("no-op cos release wrote audits: %d", got)
	}

	// --- Niuma cannot use issue_owner at all ---
	worker, _, _ := f.env.spawnWorker(f.leaderA, map[string]any{"name": "Dev"})
	f.requireIssueOwnerDenied(worker, reqNoop, "claim", "", "niuma claim", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(worker, reqNoop, "release", "", "niuma release", shared.CodeToolForbidden, "cos")
}

// TestIssueTransferAndReleaseLifecycle covers transfer/release lifecycle:
// leaders are rejected by the role gate, the CoS can transfer/release even
// when the issue works in flight, task/branch work is preserved, target and
// argument validation rejects ghost/non-leader/archived targets without
// writes, and CoS active/non-inflight transfers succeed.
func TestIssueTransferAndReleaseLifecycle(t *testing.T) {
	f := newOwnerFixture(t)

	// Active owner A with in-progress work: Leader transfer/release denied by
	// the CoS-only gate; CoS transfer succeeds and preserves work.
	req := f.createOwned(f.leaderA, "transfer-owned")
	task := f.inProgressTask(f.leaderA, req, "transfer work")
	if _, toolErr := f.env.callTool(f.leaderA, "issue_update", map[string]any{"issueId": req, "frame": "A frame"}); toolErr != nil {
		t.Fatalf("owner frame before transfer: %v", toolErr)
	}
	old := f.touchOld(req)
	f.requireIssueOwnerDenied(f.leaderA, req, "transfer", f.leaderC, "leader cannot transfer", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(f.leaderB, req, "release", "", "non-owner leader cannot release", shared.CodeToolForbidden, "cos")
	res, toolErr := f.owner(f.sec, req, "transfer", f.leaderC, "cos hands over to C")
	if toolErr != nil {
		t.Fatalf("cos transfer in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("cos transfer result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameC, false, true, 1, []string{task})
	if after := f.stored(req); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old || after.Frame != "A frame" {
		t.Fatalf("cos transfer stored = %+v", after)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, task); err != nil || !found || taskAfter.Status != shared.TaskInProgress || taskAfter.Branch != "feat/owner-lifecycle" {
		t.Fatalf("transfer changed task: %+v found=%v err=%v", taskAfter, found, err)
	}
	audits := f.audits(req)
	if len(audits) != 1 || audits[0].Action != "issue.transfer" || audits[0].Actor != f.sec ||
		audits[0].Detail["from"] != f.leaderA || audits[0].Detail["to"] != f.leaderC ||
		audits[0].Detail["fromOwnerStatus"] != "active" || audits[0].Detail["inFlight"] != true ||
		!stringSliceHas(audits[0].Detail["inFlightTaskIds"], task) ||
		audits[0].Detail["reason"] != "cos hands over to C" {
		t.Fatalf("cos transfer audit = %+v", audits)
	}

	// Old owner A can no longer release by role gate; CoS can release while
	// in flight and work is preserved.
	old = f.touchOld(req)
	f.requireIssueOwnerDenied(f.leaderA, req, "release", "", "old owner leader cannot release", shared.CodeToolForbidden, "cos")
	res, toolErr = f.owner(f.sec, req, "release", "", "cos releases in-flight issue")
	if toolErr != nil {
		t.Fatalf("cos release transferred in-flight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "release" || res["previousOwnerAgentId"] != f.leaderC {
		t.Fatalf("cos release result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, true, 1, []string{task})
	if after := f.stored(req); after.OwnerAgentID != "" || after.UpdatedAt == old || after.Frame != "A frame" {
		t.Fatalf("cos release stored = %+v", after)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, task); err != nil || !found || taskAfter.Status != shared.TaskInProgress {
		t.Fatalf("release changed task: %+v found=%v err=%v", taskAfter, found, err)
	}
	audits = f.audits(req)
	if len(audits) != 2 || audits[1].Action != "issue.release" || audits[1].Actor != f.sec ||
		audits[1].Detail["from"] != f.leaderC || audits[1].Detail["to"] != "" ||
		audits[1].Detail["fromOwnerStatus"] != "active" || audits[1].Detail["inFlight"] != true ||
		audits[1].Detail["reason"] != "cos releases in-flight issue" {
		t.Fatalf("cos release audit = %+v", audits)
	}

	// Target validation on active owner (CoS): ghost -> NOT_FOUND, cos/non-leader
	// -> BAD_ARG, archived leader -> BAD_ARG, all with zero writes/audits.
	reqTarget := f.createOwned(f.leaderA, "transfer-target-validation")
	taskTarget := f.inProgressTask(f.leaderA, reqTarget, "target work")
	old = f.touchOld(reqTarget)
	_, toolErr = f.owner(f.sec, reqTarget, "transfer", "ghost-leader", "ghost")
	requireOwnerErr(t, toolErr, shared.CodeNotFound, "owner agent not found", "")
	if after := f.stored(reqTarget); after.OwnerAgentID != f.leaderA || after.UpdatedAt != old {
		t.Fatalf("ghost target changed issue: %+v", after)
	}
	_, toolErr = f.owner(f.sec, reqTarget, "transfer", f.sec, "cos is not a leader target")
	requireOwnerErr(t, toolErr, shared.CodeBadArg, "active (non-archived) leader", "")
	if after := f.stored(reqTarget); after.OwnerAgentID != f.leaderA || after.UpdatedAt != old {
		t.Fatalf("non-leader target changed issue: %+v", after)
	}
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderB, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader B: %v", err)
	}
	_, toolErr = f.owner(f.sec, reqTarget, "transfer", f.leaderB, "archived target")
	requireOwnerErr(t, toolErr, shared.CodeBadArg, "active (non-archived) leader", "")
	if after := f.stored(reqTarget); after.OwnerAgentID != f.leaderA || after.UpdatedAt != old {
		t.Fatalf("archived target changed issue: %+v", after)
	}
	if got := len(f.audits(reqTarget)); got != 0 {
		t.Fatalf("invalid transfer targets wrote audits: %d", got)
	}
	// CoS invalid missing args also write nothing.
	f.requireIssueOwnerDenied(f.sec, reqTarget, "transfer", "", "missing target", shared.CodeBadArg, "ownerAgentId is required for transfer")
	f.requireIssueOwnerDenied(f.sec, reqTarget, "release", f.leaderC, "release with target", shared.CodeBadArg, "release takes no ownerAgentId")

	// CoS transfer non-inflight active issue to another active leader succeeds;
	// work preserves and audit marks inFlight=false.
	old = f.touchOld(reqTarget)
	res, toolErr = f.owner(f.sec, reqTarget, "transfer", f.leaderC, "cos transfers active non-inflight")
	if toolErr != nil {
		t.Fatalf("cos transfer active non-inflight: %v", toolErr)
	}
	if res["changed"] != true || res["action"] != "transfer" || res["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("cos transfer active result = %v", res)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameC, false, true, 1, []string{taskTarget})
	if after := f.stored(reqTarget); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old {
		t.Fatalf("cos transfer active stored = %+v", after)
	}
	audits = f.audits(reqTarget)
	if len(audits) != 1 || audits[0].Action != "issue.transfer" || audits[0].Actor != f.sec ||
		audits[0].Detail["from"] != f.leaderA || audits[0].Detail["to"] != f.leaderC ||
		audits[0].Detail["inFlight"] != true ||
		!stringSliceHas(audits[0].Detail["inFlightTaskIds"], taskTarget) {
		t.Fatalf("cos transfer active audit = %+v", audits)
	}

	// Non-inflight active transfer by CoS on a clean issue: inFlight=false in
	// audit/result, no tasks touched.
	reqClean := f.createOwned(f.leaderA, "transfer-clean-active")
	old = f.touchOld(reqClean)
	res, toolErr = f.owner(f.sec, reqClean, "transfer", f.leaderC, "cos transfers clean active")
	if toolErr != nil {
		t.Fatalf("cos transfer clean active: %v", toolErr)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "active", f.nameC, false, false, 0, nil)
	if after := f.stored(reqClean); after.OwnerAgentID != f.leaderC || after.UpdatedAt == old {
		t.Fatalf("cos transfer clean stored = %+v", after)
	}
	audits = f.audits(reqClean)
	if len(audits) != 1 || audits[0].Action != "issue.transfer" || audits[0].Actor != f.sec ||
		audits[0].Detail["inFlight"] != false || audits[0].Detail["fromOwnerStatus"] != "active" ||
		audits[0].Detail["from"] != f.leaderA || audits[0].Detail["to"] != f.leaderC {
		t.Fatalf("cos transfer clean audit = %+v", audits)
	}
	// CoS release clean active.
	old = f.touchOld(reqClean)
	res, toolErr = f.owner(f.sec, reqClean, "release", "", "cos releases clean active")
	if toolErr != nil {
		t.Fatalf("cos release clean active: %v", toolErr)
	}
	assertOwnerProjection(t, res["issue"].(map[string]any), "none", "", false, false, 0, nil)
	if after := f.stored(reqClean); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("cos release clean stored = %+v", after)
	}
	audits = f.audits(reqClean)
	if len(audits) != 2 || audits[1].Action != "issue.release" || audits[1].Actor != f.sec ||
		audits[1].Detail["from"] != f.leaderC || audits[1].Detail["to"] != "" ||
		audits[1].Detail["inFlight"] != false {
		t.Fatalf("cos release clean audit = %+v", audits)
	}
}

// TestIssueOwnerArgumentValidation covers malformed MCP arguments and the
// role gate without writes/audits: CoS invalid actions/targets/reason/empty
// issueId are BAD_ARG; Leader/Niuma are TOOL_FORBIDDEN even for otherwise
// valid actions and write nothing.
func TestIssueOwnerArgumentValidation(t *testing.T) {
	f := newOwnerFixture(t)
	req := f.createOwned(f.leaderA, "arg-validation")
	old := f.touchOld(req)

	callAs := func(actor string, args map[string]any) *shared.Error {
		t.Helper()
		_, toolErr := f.env.callTool(actor, "issue_owner", args)
		return toolErr
	}
	call := func(args map[string]any) *shared.Error { return callAs(f.sec, args) }
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "steal"}), shared.CodeBadArg, "action must be claim, transfer, or release", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "transfer"}), shared.CodeBadArg, "ownerAgentId is required for transfer", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "claim"}), shared.CodeBadArg, "ownerAgentId is required when the cos claims", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "release", "ownerAgentId": f.leaderB}), shared.CodeBadArg, "release takes no ownerAgentId", "")
	requireOwnerErr(t, call(map[string]any{"issueId": "", "action": "claim"}), shared.CodeBadArg, "issueId is required", "")
	requireOwnerErr(t, call(map[string]any{"issueId": req, "action": "claim", "ownerAgentId": f.leaderB, "reason": strings.Repeat("x", 2001)}), shared.CodeBadArg, "reason is too long", "")

	// Leader and Niuma are rejected by role before any ownership work,
	// including for otherwise valid CoS requests and malformed args.
	f.requireIssueOwnerDenied(f.leaderA, req, "claim", "", "leader claim", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(f.leaderA, req, "release", "", "leader release", shared.CodeToolForbidden, "cos")
	f.requireIssueOwnerDenied(f.leaderA, req, "transfer", f.leaderB, "leader transfer", shared.CodeToolForbidden, "cos")
	worker, _, _ := f.env.spawnWorker(f.leaderA, map[string]any{"name": "Dev"})
	f.requireIssueOwnerDenied(worker, req, "claim", "", "niuma claim", shared.CodeToolForbidden, "cos")
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("invalid ownership args changed state: %+v", got)
	}
	if got := len(f.audits(req)); got != 0 {
		t.Fatalf("invalid ownership args wrote audits: %d", got)
	}
}

// TestIssueUpdateRejectsOwnerAgentId covers the T2 permission matrix for
// ownership fields on issue_update: Leader may send only frame (any known
// extra key, even empty/null, is FORBIDDEN as a whole); unknown/alias keys
// (snake_case, case variants, acceptance/constraints, arbitrary) are BAD_ARG;
// the CoS may assign/release an active leader via ownerAgentId (audited as
// issue.update), and invalid CoS targets are BAD_ARG without writes.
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
	stateUnchanged := func(t *testing.T, wantFrame, wantUpdated string) {
		t.Helper()
		got := f.stored(req)
		if got.OwnerAgentID != f.leaderA || got.Title != "issue-update-owner-key" || got.Frame != wantFrame ||
			got.Status != shared.IssueDraft || got.Priority != shared.IssuePriorityMedium || got.UpdatedAt != wantUpdated {
			t.Fatalf("rejected issue_update changed state: %+v (want frame=%q updatedAt=%q)", got, wantFrame, wantUpdated)
		}
	}

	// Leader with any known extra field (including empty or null) is
	// FORBIDDEN as a whole call: nothing is written or audited.
	baseAudits := auditTotal()
	for _, tc := range []struct {
		name string
		args map[string]any
		code string
	}{
		{"ownerAgentId", map[string]any{"issueId": req, "ownerAgentId": f.leaderB}, shared.CodeForbidden},
		{"ownerAgentId empty", map[string]any{"issueId": req, "ownerAgentId": ""}, shared.CodeForbidden},
		{"ownerAgentId null", map[string]any{"issueId": req, "ownerAgentId": nil}, shared.CodeForbidden},
		{"title", map[string]any{"issueId": req, "title": "should-not-apply"}, shared.CodeForbidden},
		{"title null", map[string]any{"issueId": req, "title": nil}, shared.CodeForbidden},
		{"title empty", map[string]any{"issueId": req, "title": ""}, shared.CodeForbidden},
		{"goal null", map[string]any{"issueId": req, "goal": nil}, shared.CodeForbidden},
		{"frame plus ownerAgentId", map[string]any{"issueId": req, "frame": "x", "ownerAgentId": f.leaderB}, shared.CodeForbidden},
		{"frame plus ownerAgentId null", map[string]any{"issueId": req, "frame": "x", "ownerAgentId": nil}, shared.CodeForbidden},
		{"frame plus title", map[string]any{"issueId": req, "frame": "x", "title": "should-not-apply"}, shared.CodeForbidden},
		{"frame plus title null", map[string]any{"issueId": req, "frame": "x", "title": nil}, shared.CodeForbidden},
		{"frame plus status", map[string]any{"issueId": req, "frame": "x", "status": shared.IssueOpen}, shared.CodeForbidden},
		{"frame plus status null", map[string]any{"issueId": req, "frame": "x", "status": nil}, shared.CodeForbidden},
		{"frame plus priority", map[string]any{"issueId": req, "frame": "x", "priority": "low"}, shared.CodeForbidden},
		{"frame plus track", map[string]any{"issueId": req, "frame": "x", "track": "研发"}, shared.CodeForbidden},
		{"frame plus waitingOnIssueId", map[string]any{"issueId": req, "frame": "x", "waitingOnIssueId": nil}, shared.CodeForbidden},
		{"frame plus archived false", map[string]any{"issueId": req, "frame": "x", "archived": false}, shared.CodeForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, toolErr := f.env.callTool(f.leaderA, "issue_update", tc.args)
			requireOwnerErr(t, toolErr, tc.code, "", "")
			stateUnchanged(t, "", old)
			if got := auditTotal(); got != baseAudits {
				t.Fatalf("rejected issue_update wrote audits: %d -> %d", baseAudits, got)
			}
		})
	}
	// Sanity: the owner leader can still update frame alone.
	frameUpdated, toolErr := f.env.callToolFull(f.leaderA, "issue_update", map[string]any{"issueId": req, "frame": "leader frame"})
	if toolErr != nil || frameUpdated.(map[string]any)["frame"] != "leader frame" {
		t.Fatalf("leader frame-only update: %v err=%v", frameUpdated, toolErr)
	}
	if got := f.stored(req); got.Frame != "leader frame" || got.OwnerAgentID != f.leaderA || got.UpdatedAt == old {
		t.Fatalf("leader frame update stored = %+v", got)
	}
	frameOld := f.touchOld(req)

	// Unknown/alias keys must be rejected as unknown argument(s), not silently
	// dropped: snake_case, case variants, acceptance/constraints and bogus keys
	// all yield BAD_ARG naming the field, with zero writes/audits.
	baseAudits = auditTotal()
	for _, tc := range []struct {
		name    string
		args    map[string]any
		unknown string
	}{
		{"owner_agent_id snake_case", map[string]any{"issueId": req, "frame": "X", "owner_agent_id": f.leaderB}, "owner_agent_id"},
		{"OWNERAGENTID case alias", map[string]any{"issueId": req, "frame": "X", "OWNERAGENTID": f.leaderB}, "OWNERAGENTID"},
		{"OwnerAgentId mixed case", map[string]any{"issueId": req, "frame": "X", "OwnerAgentId": f.leaderB}, "OwnerAgentId"},
		{"Owner_Agent_Id mixed snake", map[string]any{"issueId": req, "frame": "X", "Owner_Agent_Id": f.leaderB}, "Owner_Agent_Id"},
		{"acceptance legacy field", map[string]any{"issueId": req, "frame": "X", "acceptance": "a"}, "acceptance"},
		{"constraints legacy field", map[string]any{"issueId": req, "frame": "X", "constraints": "c"}, "constraints"},
		{"bogus key", map[string]any{"issueId": req, "frame": "X", "bogusKey": true}, "bogusKey"},
		{"multiple unknown keys", map[string]any{"issueId": req, "frame": "X", "owner_agent_id": f.leaderB, "acceptance": "a"}, "owner_agent_id"},
		{"title case alias", map[string]any{"issueId": req, "frame": "X", "Title": "bad"}, "Title"},
		{"priority snake alias", map[string]any{"issueId": req, "frame": "X", "priority_level": "high"}, "priority_level"},
	} {
		t.Run("unknown "+tc.name, func(t *testing.T) {
			_, toolErr := f.env.callTool(f.leaderA, "issue_update", tc.args)
			requireOwnerErr(t, toolErr, shared.CodeBadArg, "unknown argument(s)", "")
			if !strings.Contains(toolErr.Message, tc.unknown) {
				t.Fatalf("unknown-key error message = %q, want naming %q", toolErr.Message, tc.unknown)
			}
			stateUnchanged(t, "leader frame", frameOld)
			if got := auditTotal(); got != baseAudits {
				t.Fatalf("unknown-key issue_update wrote audits: %d -> %d", baseAudits, got)
			}
		})
	}
	// CoS is also subject to strict key validation (no silent drops).
	for _, tc := range []struct {
		name    string
		args    map[string]any
		unknown string
	}{
		{"snake owner", map[string]any{"issueId": req, "owner_agent_id": f.leaderB}, "owner_agent_id"},
		{"case alias", map[string]any{"issueId": req, "OWNERAGENTID": f.leaderB}, "OWNERAGENTID"},
		{"acceptance", map[string]any{"issueId": req, "acceptance": "x"}, "acceptance"},
		{"constraints", map[string]any{"issueId": req, "constraints": "x"}, "constraints"},
		{"unknown", map[string]any{"issueId": req, "nope": 1}, "nope"},
	} {
		t.Run("cos unknown "+tc.name, func(t *testing.T) {
			_, toolErr := f.env.callTool(f.sec, "issue_update", tc.args)
			requireOwnerErr(t, toolErr, shared.CodeBadArg, "unknown argument(s)", "")
			if !strings.Contains(toolErr.Message, tc.unknown) {
				t.Fatalf("cos unknown-key error message = %q, want naming %q", toolErr.Message, tc.unknown)
			}
			stateUnchanged(t, "leader frame", frameOld)
			if got := auditTotal(); got != baseAudits {
				t.Fatalf("cos unknown-key issue_update wrote audits: %d -> %d", baseAudits, got)
			}
		})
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
	if got := f.stored(req); got.OwnerAgentID != f.leaderB || got.UpdatedAt == frameOld {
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
	ownerBefore := f.stored(req).OwnerAgentID
	_, toolErr = f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": req, "ownerAgentId": f.sec,
	})
	requireOwnerErr(t, toolErr, shared.CodeBadArg, "active (non-archived) leader", "")
	if got := f.stored(req); got.OwnerAgentID != ownerBefore {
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
	if got := f.stored(req); got.Title != "renamed-without-owner" || got.OwnerAgentID != "" {
		t.Fatalf("normal cos issue_update stored = %+v", got)
	}
}
