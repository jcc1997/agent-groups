package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func (f *ownerFixture) countAudit(action string) int {
	f.t.Helper()
	var n int
	if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		f.t.Fatalf("count audit %s: %v", action, err)
	}
	return n
}

func (f *ownerFixture) taskNoteCount(taskID string) int {
	f.t.Helper()
	var n int
	if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM task_notes WHERE task_id = ?`, taskID).Scan(&n); err != nil {
		f.t.Fatalf("count task notes: %v", err)
	}
	return n
}

func (f *ownerFixture) taskCount(reqID string) int {
	f.t.Helper()
	tasks, err := f.env.store.ListTasks(f.ctx, reqID)
	if err != nil {
		f.t.Fatalf("list tasks: %v", err)
	}
	return len(tasks)
}

// TestIssueInFlightGuardOnWorkTools covers the 5.3 task permission matrix and
// the old in-flight protection: a non-owner leader cannot create/update tasks,
// edit, assign, change status or note work on another active leader's
// in-flight issue (structured guard), nor on unowned/archived-owner issues
// (plain FORBIDDEN); the CoS is never guard-blocked. Owners and task-owning
// niuma keep working. A1's acceptance_submit contract is intentionally
// unchanged (pinned verbatim below).
func TestIssueInFlightGuardOnWorkTools(t *testing.T) {
	f := newOwnerFixture(t)

	req := f.createOwned(f.leaderA, "guarded-work")
	inProgress := f.inProgressTask(f.leaderA, req, "in-progress work")
	backlog := f.createTask(f.leaderA, req, "backlog work")
	old := f.touchOld(req)
	baseTasks := f.taskCount(req)
	baseCreateAudits := f.countAudit("task.create")

	// issue_update: a non-owner leader is rejected (new matrix only allows
	// the owner leader's Frame); 5.3 lets the CoS edit any issue even while
	// another leader is in flight.
	_, toolErr := f.env.callTool(f.leaderB, "issue_update", map[string]any{
		"issueId": req, "frame": "hijack frame",
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("non-owner leader issue_update frame: want FORBIDDEN, got %v", toolErr)
	}
	if got := f.stored(req); got.Title != "guarded-work" || got.UpdatedAt != old || got.OwnerAgentID != f.leaderA || got.Frame != "" {
		t.Fatalf("rejected leader issue_update changed state: %+v", got)
	}
	reqCos := f.createOwned(f.leaderA, "cos-unblocked-work")
	cosTask := f.inProgressTask(f.leaderA, reqCos, "cos in-progress work")
	cosUpdated, cosErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": reqCos, "title": "cos hijack", "frame": "cos frame",
	})
	if cosErr != nil {
		t.Fatalf("cos issue_update while in flight: %v", cosErr)
	}
	if got := cosUpdated.(map[string]any); got["title"] != "cos hijack" || got["frame"] != "cos frame" || got["ownerAgentId"] != f.leaderA {
		t.Fatalf("cos issue_update result = %v", cosUpdated)
	}
	if got := f.stored(reqCos); got.Title != "cos hijack" || got.Frame != "cos frame" || got.OwnerAgentID != f.leaderA || got.UpdatedAt == old {
		t.Fatalf("cos issue_update stored = %+v", got)
	}
	if _, cosTaskErr := f.env.callTool(f.sec, "task_create", map[string]any{
		"issueId": reqCos, "title": "cos new work",
	}); cosTaskErr != nil {
		t.Fatalf("cos task_create while in flight: %v", cosTaskErr)
	}
	_ = cosTask

	// task_create: another leader cannot start new work.
	baseCreateAudits = f.countAudit("task.create")
	for _, actor := range []string{f.leaderB} {
		_, toolErr := f.env.callTool(actor, "task_create", map[string]any{
			"issueId": req, "title": "new work",
		})
		requireOwnerProtectedError(t, toolErr, req, f.leaderA, f.nameA, "task_create", []string{inProgress}, false)
	}
	if got := f.taskCount(req); got != baseTasks {
		t.Fatalf("blocked task_create changed task count: %d -> %d", baseTasks, got)
	}
	if got := f.countAudit("task.create"); got != baseCreateAudits {
		t.Fatalf("blocked task_create wrote audit rows: %d -> %d", baseCreateAudits, got)
	}

	// task_update / task_status / task_assign / task_note: non-owner leaders
	// cannot move backlog work into progress or interfere with tasks.
	blocked := []struct {
		name   string
		tool   string
		args   map[string]any
		action string
	}{
		{"task_update", "task_update", map[string]any{"taskId": backlog, "status": shared.TaskInProgress}, "task_update"},
		{"task_status", "task_status", map[string]any{"taskId": backlog, "status": shared.TaskInProgress}, "task_status"},
		{"task_assign", "task_assign", map[string]any{"taskId": backlog, "ownerAgentId": f.leaderB}, "task_assign"},
		{"task_note", "task_note", map[string]any{"taskId": inProgress, "text": "hijack note"}, "task_note"},
	}
	for _, tc := range blocked {
		_, toolErr := f.env.callTool(f.leaderB, tc.tool, tc.args)
		requireOwnerProtectedError(t, toolErr, req, f.leaderA, f.nameA, tc.action, []string{inProgress}, false)
	}
	// Also block an in-progress -> done status transition by another leader.
	_, toolErr = f.env.callTool(f.leaderB, "task_update", map[string]any{
		"taskId": inProgress, "status": shared.TaskDone,
	})
	requireOwnerProtectedError(t, toolErr, req, f.leaderA, f.nameA, "task_update", []string{inProgress}, false)
	if got := f.stored(req); got.UpdatedAt != old {
		t.Fatalf("blocked task mutations bumped issue updated_at: %+v", got)
	}
	backlogTask, found, err := f.env.store.GetTask(f.ctx, backlog)
	if err != nil || !found || backlogTask.Status != shared.TaskBacklog || backlogTask.OwnerAgentID != f.leaderA {
		t.Fatalf("blocked task mutations changed backlog task: %+v found=%v err=%v", backlogTask, found, err)
	}
	inProgressTask, found, err := f.env.store.GetTask(f.ctx, inProgress)
	if err != nil || !found || inProgressTask.Status != shared.TaskInProgress || inProgressTask.OwnerAgentID != f.leaderA {
		t.Fatalf("blocked task mutations changed in-progress task: %+v found=%v err=%v", inProgressTask, found, err)
	}
	if got := f.taskNoteCount(inProgress); got != 0 {
		t.Fatalf("blocked task_note wrote %d notes", got)
	}
	if got := f.countAudit("task.note"); got != 0 {
		t.Fatalf("blocked task_note wrote %d audits", got)
	}

	// Project whiteboard writes are outside the 7-tool in-flight guard: the
	// cos keeps boss-level project document access while the leader's issue is
	// in flight and the write is audited as board.edit.
	if _, toolErr := f.env.callTool(f.sec, "board_edit", map[string]any{
		"projectId": f.projectID, "path": "owner/guard.board.jsonl",
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "cos board note while owner works"}},
	}); toolErr != nil {
		t.Fatalf("cos board_edit while owner works: %v", toolErr)
	}
	if got := f.countAudit("board.edit"); got != 1 {
		t.Fatalf("board.edit audit count = %d, want 1", got)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("board write changed issue ownership/updated_at: %+v", got)
	}

	// The owner keeps control of its Frame while in flight.
	updated, toolErr := f.env.callTool(f.leaderA, "issue_update", map[string]any{
		"issueId": req, "frame": "owner frame",
	})
	if toolErr != nil {
		t.Fatalf("owner issue_update frame: %v", toolErr)
	}
	if got := updated.(map[string]any); got["frame"] != "owner frame" || got["ownerStatus"] != "active" || got["inFlight"] != true {
		t.Fatalf("owner issue_update result = %v", got)
	}
	ownNew := f.createTask(f.leaderA, req, "owner new work")
	if _, toolErr := f.env.callTool(f.leaderA, "task_update", map[string]any{
		"taskId": ownNew, "status": shared.TaskInProgress,
	}); toolErr != nil {
		t.Fatalf("owner task_update new task: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderA, "task_note", map[string]any{
		"taskId": inProgress, "text": "owner note",
	}); toolErr != nil {
		t.Fatalf("owner task_note: %v", toolErr)
	}
	if got := f.taskNoteCount(inProgress); got != 1 {
		t.Fatalf("owner task_note count = %d, want 1", got)
	}

	// A niuma owning a task can still work on it under the protected
	// issue (the guard only binds non-owner project actors).
	worker, _, _ := f.env.spawnWorker(f.leaderA, map[string]any{"name": "Dev"})
	if _, toolErr := f.env.callTool(f.leaderA, "task_assign", map[string]any{
		"taskId": backlog, "ownerAgentId": worker,
	}); toolErr != nil {
		t.Fatalf("owner task_assign to niuma: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(worker, "task_update", map[string]any{
		"taskId": backlog, "status": shared.TaskInProgress,
	}); toolErr != nil {
		t.Fatalf("niuma owner task_update: %v", toolErr)
	}

	// Owner currently running WITHOUT an in-progress task is NOT in flight:
	// ownerRunning is informational only and never triggers the guard.
	reqRun := f.createOwned(f.leaderA, "running-only")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderA, shared.AgentRunning, "sess-guard", nowString()); err != nil {
		t.Fatalf("set leader A running: %v", err)
	}
	assertOwnerProjection(t, f.readReq(f.leaderA, reqRun), "active", f.nameA, true, false, 0, nil)
	if _, toolErr := f.env.callTool(f.leaderA, "task_create", map[string]any{"issueId": reqRun, "title": "own work on running owner"}); toolErr != nil {
		t.Fatalf("owner task_create with ownerRunning only: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "task_create", map[string]any{"issueId": reqRun, "title": "foreign work on running owner"}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("non-owner task_create with ownerRunning only: want FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{"issueId": reqRun, "title": "running-only edited"}); toolErr != nil {
		t.Fatalf("cos issue_update with ownerRunning only: %v", toolErr)
	}
	// issue_owner is CoS-only: the leader's claim is rejected without writes,
	// and the CoS claim succeeds even though the old owner is running.
	if _, toolErr := f.owner(f.leaderB, reqRun, "claim", "", "leader claim is not allowed"); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader claim with ownerRunning only = %v, want TOOL_FORBIDDEN", toolErr)
	}
	if got := f.stored(reqRun); got.OwnerAgentID != f.leaderA {
		t.Fatalf("rejected leader claim changed owner = %q, want %q", got.OwnerAgentID, f.leaderA)
	}
	if _, toolErr := f.owner(f.sec, reqRun, "claim", f.leaderB, "cos claims running-only issue"); toolErr != nil {
		t.Fatalf("cos claim with ownerRunning only: %v", toolErr)
	}
	if got := f.stored(reqRun); got.OwnerAgentID != f.leaderB {
		t.Fatalf("cos claim with ownerRunning only owner = %q, want %q", got.OwnerAgentID, f.leaderB)
	}
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderA, shared.AgentIdle, "sess-guard", nowString()); err != nil {
		t.Fatalf("reset leader A idle: %v", err)
	}

	// Unowned issues: leaders do not own them, so only the CoS may create
	// tasks (and the old guard does not block the CoS).
	reqUnowned := f.createByCoS("guard-unowned", "")
	uTask := f.inProgressTask(f.sec, reqUnowned, "unowned in-progress work")
	beforeUnowned := f.taskCount(reqUnowned)
	beforeCreateAudits := f.countAudit("task.create")
	if _, toolErr := f.env.callTool(f.leaderB, "task_create", map[string]any{
		"issueId": reqUnowned, "title": "parallel work",
	}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("leader task_create on unowned issue: want FORBIDDEN, got %v", toolErr)
	}
	if got := f.taskCount(reqUnowned); got != beforeUnowned {
		t.Fatalf("denied leader task_create on unowned issue wrote a task: %d -> %d", beforeUnowned, got)
	}
	if got := f.countAudit("task.create"); got != beforeCreateAudits {
		t.Fatalf("denied leader task_create on unowned issue wrote audit: %d -> %d", beforeCreateAudits, got)
	}
	if _, toolErr := f.env.callTool(f.sec, "task_create", map[string]any{
		"issueId": reqUnowned, "title": "cos parallel work",
	}); toolErr != nil {
		t.Fatalf("cos task_create on unowned issue: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": reqUnowned, "title": "unowned edited",
	}); toolErr != nil {
		t.Fatalf("cos issue_update on unowned issue: %v", toolErr)
	}
	if got := f.stored(reqUnowned); got.OwnerAgentID != "" {
		t.Fatalf("editing unowned issue implicitly claimed it: %+v", got)
	}
	_ = uTask

	// Archived (stale) owners: the issue is still owned by leader C, so a
	// non-owner leader cannot create tasks; the CoS may edit/claim and becomes
	// the active owner, after which the old owner is protected in flight.
	reqArch := f.createOwned(f.leaderC, "guard-archived")
	archTask := f.inProgressTask(f.leaderC, reqArch, "archived work")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderC, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader C: %v", err)
	}
	beforeArchTasks := f.taskCount(reqArch)
	if _, toolErr := f.env.callTool(f.leaderB, "task_create", map[string]any{
		"issueId": reqArch, "title": "takeover work",
	}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("leader task_create on archived-owner issue: want FORBIDDEN, got %v", toolErr)
	}
	if got := f.taskCount(reqArch); got != beforeArchTasks {
		t.Fatalf("denied leader task_create on archived-owner issue wrote a task: %d -> %d", beforeArchTasks, got)
	}
	if _, toolErr := f.env.callTool(f.sec, "issue_update", map[string]any{
		"issueId": reqArch, "title": "archived owner edited",
	}); toolErr != nil {
		t.Fatalf("cos issue_update on archived-owner issue: %v", toolErr)
	}
	// A1 acceptance contract: before claiming, another leader is still
	// rejected with the exact baseline message and no hint.
	_, toolErr = f.env.callTool(f.leaderB, "acceptance_submit", map[string]any{
		"issueId": reqArch, "summary": "try stale acceptance",
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden || toolErr.Message != "issue belongs to another leader" || toolErr.Hint != "" {
		t.Fatalf("acceptance_submit on stale-owner issue = %v, want exact A1 rejection", toolErr)
	}
	// Claiming the stale issue makes B the active owner; acceptance
	// then succeeds and the new owner is protected in flight. issue_owner
	// is CoS-only, so a leader claim is rejected without changing ownership.
	if _, toolErr := f.owner(f.leaderB, reqArch, "claim", "", "leader cannot take over archived work"); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader claim archived-owner issue = %v, want TOOL_FORBIDDEN", toolErr)
	}
	if got := f.stored(reqArch); got.OwnerAgentID != f.leaderC {
		t.Fatalf("rejected leader claim changed archived-owner issue: %+v", got)
	}
	if _, toolErr := f.owner(f.sec, reqArch, "claim", f.leaderB, "cos assigns archived work to B"); toolErr != nil {
		t.Fatalf("cos claim archived-owner issue: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "acceptance_submit", map[string]any{
		"issueId": reqArch, "summary": "takeover acceptance after claim",
	}); toolErr != nil {
		t.Fatalf("acceptance_submit after stale claim: %v", toolErr)
	}
	_, toolErr = f.env.callTool(f.leaderA, "task_create", map[string]any{
		"issueId": reqArch, "title": "other leader work",
	})
	requireOwnerProtectedError(t, toolErr, reqArch, f.leaderB, f.nameB, "task_create", []string{archTask}, false)

	// Issue guard: old owner A is now blocked from req, still owned by
	// A? No: req is owned by A; B (non-owner) must be rejected by A1's exact
	// acceptance message too, and that contract is unchanged.
	_, toolErr = f.env.callTool(f.leaderB, "acceptance_submit", map[string]any{
		"issueId": req, "summary": "other leader acceptance",
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden || toolErr.Message != "issue belongs to another leader" || toolErr.Hint != "" {
		t.Fatalf("acceptance_submit on owned issue = %v, want exact A1 rejection", toolErr)
	}
	if got := f.stored(req); got.Status != shared.IssueDraft || got.OwnerAgentID != f.leaderA {
		t.Fatalf("rejected acceptance changed issue: %+v", got)
	}
}

func ownerStrPtr(s string) *string { return &s }

func asSharedError(t *testing.T, err error) *shared.Error {
	t.Helper()
	if err == nil {
		return nil
	}
	e, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("error is not a domain error: %v", err)
	}
	return e
}

// TestBossOverrideIssueOwner covers the legitimate exception: the
// authenticated Boss HTTP app path can assign/transfer/release ownership
// regardless of in-flight state, requires reason + scope, sets the owner
// directly (no bypass token), audits who/when/from/to/reason/scope, and
// exposes the ownership audit trail for the Boss.
func TestBossOverrideIssueOwner(t *testing.T) {
	f := newOwnerFixture(t)
	req := f.createOwned(f.leaderA, "override-target")
	task := f.inProgressTask(f.leaderA, req, "boss-visible work")
	old := f.touchOld(req)

	// Validation: ownerAgentId (even empty string), reason and scope required.
	_, err := f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: nil, Reason: "missing target", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "ownerAgentId is required", "")
	_, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "  ", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "reason is required", "")
	_, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "no scope", Scope: "",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "scope is required", "")

	// Target validation: missing, non-leader and archived leaders are rejected.
	_, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr("ghost-leader"), Reason: "ghost", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeNotFound, "owner agent not found", "")
	_, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.sec), Reason: "not leader", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "active (non-archived) leader", "")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderB, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader B: %v", err)
	}
	_, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderB), Reason: "archived", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "active (non-archived) leader", "")
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("rejected Boss overrides changed state: %+v", got)
	}
	if got := len(f.audits(req)); got != 0 {
		t.Fatalf("rejected Boss overrides wrote audits: %d", got)
	}

	// Valid override to C while A's issue is in flight.
	res, err := f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "Boss reassigns while A works on it", Scope: "in-flight",
	})
	if err != nil {
		t.Fatalf("Boss override in-flight assign: %v", err)
	}
	if !res.Changed || res.Action != "override" || res.PreviousOwnerAgentID != f.leaderA {
		t.Fatalf("override result meta = %+v", res)
	}
	if res.Issue.OwnerAgentID != f.leaderC || res.Issue.OwnerStatus != "active" ||
		res.Issue.OwnerName != f.nameC || !res.Issue.InFlight || res.Issue.InFlightTaskCount != 1 ||
		len(res.Issue.InFlightTaskIDs) != 1 || res.Issue.InFlightTaskIDs[0] != task {
		t.Fatalf("override result issue = %+v", res.Issue)
	}
	stored := f.stored(req)
	if stored.OwnerAgentID != f.leaderC || stored.UpdatedAt == old || stored.Title != "override-target" {
		t.Fatalf("override stored issue = %+v", stored)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, task); err != nil || !found || taskAfter.Status != shared.TaskInProgress || taskAfter.Branch != "feat/owner-lifecycle" {
		t.Fatalf("override did not preserve task: %+v found=%v err=%v", taskAfter, found, err)
	}
	audits := f.audits(req)
	if len(audits) != 1 {
		t.Fatalf("override audits = %d, want 1: %+v", len(audits), audits)
	}
	a := audits[0]
	if a.Actor != shared.BossMemberID || a.Action != "issue.owner.override" || a.DelegatedBy != "" || a.CreatedAt == "" {
		t.Fatalf("override audit row = %+v", a)
	}
	if a.Detail["from"] != f.leaderA || a.Detail["to"] != f.leaderC || a.Detail["fromOwnerStatus"] != "active" ||
		a.Detail["reason"] != "Boss reassigns while A works on it" || a.Detail["scope"] != "in-flight" ||
		a.Detail["override"] != true || a.Detail["inFlight"] != true || a.Detail["inFlightTaskCount"] != float64(1) ||
		!stringSliceHas(a.Detail["inFlightTaskIds"], task) || a.Detail["actorRole"] != shared.RoleBoss ||
		a.Detail["action"] != "override" {
		t.Fatalf("override audit detail = %#v", a.Detail)
	}

	// The override authorized this transfer only: a leader still cannot call
	// issue_owner (CoS-only), and the CoS ownership path stays available for
	// in-flight issues (a no-op claim to the current owner writes nothing).
	if _, toolErr := f.owner(f.leaderA, req, "claim", f.leaderA, "leader cannot bypass"); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader claim after override = %v, want TOOL_FORBIDDEN", toolErr)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderC {
		t.Fatalf("leader claim changed owner after override: %+v", got)
	}
	if got := len(f.audits(req)); got != 1 {
		t.Fatalf("blocked leader attempt after override wrote audits: %d", got)
	}
	noopRes, noopErr := f.owner(f.sec, req, "claim", f.leaderC, "cos confirms current owner")
	if noopErr != nil || noopRes["changed"] != false || noopRes["previousOwnerAgentId"] != f.leaderC {
		t.Fatalf("cos no-op claim after override = %v, err=%v", noopRes, noopErr)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderC {
		t.Fatalf("cos no-op claim changed owner: %+v", got)
	}
	if got := len(f.audits(req)); got != 1 {
		t.Fatalf("cos no-op claim after override wrote audits: %d", got)
	}

	// CoS keeps the same ownership permission as issue_update even while the
	// target issue has in-flight work; the old Leader-era in-flight block does
	// not apply to the CoS.
	// Leader B was archived by the target validation above, so use a fresh
	// active leader for the CoS in-flight transfer.
	transferTarget, _, _ := f.env.createLeader("Transfer Target")
	cosReq := f.createOwned(f.leaderA, "cos-inflight-transfer")
	cosTask := f.inProgressTask(f.leaderA, cosReq, "cos rebalance work")
	cosRes, cosErr := f.owner(f.sec, cosReq, "transfer", transferTarget, "cos rebalances in-flight issue")
	if cosErr != nil || cosRes["changed"] != true || cosRes["previousOwnerAgentId"] != f.leaderA {
		t.Fatalf("cos transfer in-flight issue = %v, err=%v", cosRes, cosErr)
	}
	if got := f.stored(cosReq); got.OwnerAgentID != transferTarget {
		t.Fatalf("cos transfer in-flight stored = %+v", got)
	}
	if got := f.audits(cosReq); len(got) != 1 || got[0].Actor != f.sec || got[0].Action != "issue.transfer" ||
		got[0].Detail["inFlight"] != true || !stringSliceHas(got[0].Detail["inFlightTaskIds"], cosTask) {
		t.Fatalf("cos transfer in-flight audits = %+v", got)
	}

	// Boss release override (explicit empty ownerAgentId): ownership becomes
	// empty, in-flight work is preserved, and the audit records who/when/from/to/reason/scope.
	old = f.touchOld(req)
	res, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(""), Reason: "Boss releases after handover conflict", Scope: "owner",
	})
	if err != nil {
		t.Fatalf("Boss override release: %v", err)
	}
	if !res.Changed || res.Action != "override" || res.PreviousOwnerAgentID != f.leaderC ||
		res.Issue.OwnerAgentID != "" || res.Issue.OwnerStatus != "none" ||
		!res.Issue.InFlight || res.Issue.InFlightTaskCount != 1 {
		t.Fatalf("override release result = %+v", res)
	}
	if after := f.stored(req); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("override release stored = %+v", after)
	}
	audits = f.audits(req)
	if len(audits) != 2 || audits[1].Actor != shared.BossMemberID || audits[1].Action != "issue.owner.override" ||
		audits[1].Detail["from"] != f.leaderC || audits[1].Detail["to"] != "" ||
		audits[1].Detail["reason"] != "Boss releases after handover conflict" || audits[1].Detail["scope"] != "owner" ||
		audits[1].Detail["override"] != true || audits[1].Detail["fromOwnerStatus"] != "active" ||
		audits[1].Detail["inFlight"] != true {
		t.Fatalf("override release audit = %+v", audits[1])
	}

	// Boss audit trail read: newest first, ownership actions only, limit honored.
	trail, err := f.env.app.BossIssueOwnerAudits(f.ctx, req, 20)
	if err != nil {
		t.Fatalf("BossIssueOwnerAudits: %v", err)
	}
	if len(trail) != 2 || trail[0].ID <= trail[1].ID {
		t.Fatalf("Boss audit trail = %+v, want 2 rows newest first", trail)
	}
	if trail[0].ActorID != shared.BossMemberID || trail[0].Action != "issue.owner.override" ||
		trail[1].ActorID != shared.BossMemberID || trail[1].Action != "issue.owner.override" {
		t.Fatalf("Boss audit trail actions = %+v", trail)
	}
	if !strings.Contains(string(trail[0].Detail), `"to":""`) || !strings.Contains(string(trail[1].Detail), `"to":"`+f.leaderC+`"`) {
		t.Fatalf("Boss audit trail detail = %s / %s", trail[0].Detail, trail[1].Detail)
	}
	limited, err := f.env.app.BossIssueOwnerAudits(f.ctx, req, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != trail[0].ID {
		t.Fatalf("Boss audit trail limit=1 = %+v err=%v", limited, err)
	}

	// No-op override (same current owner) changes nothing, bumps no
	// updated_at and writes no new audit row.
	old = f.touchOld(req)
	res, err = f.env.app.BossOverrideIssueOwner(f.ctx, req, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(""), Reason: "still unowned", Scope: "owner",
	})
	if err != nil {
		t.Fatalf("no-op override: %v", err)
	}
	if res.Changed || res.Action != "override" || res.PreviousOwnerAgentID != "" || res.Issue.OwnerAgentID != "" {
		t.Fatalf("no-op override result = %+v", res)
	}
	if got := f.stored(req); got.UpdatedAt != old {
		t.Fatalf("no-op override bumped updated_at: %+v", got)
	}
	if got := len(f.audits(req)); got != 2 {
		t.Fatalf("no-op override wrote audit: %d", got)
	}

	// After release, the unowned issue is claimable again by the CoS (work
	// kept); a leader's own claim is still rejected by the CoS-only gate.
	if _, leaderErr := f.owner(f.leaderA, req, "claim", "", "leader claims released issue"); leaderErr == nil || leaderErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader claim after Boss release = %v, want TOOL_FORBIDDEN", leaderErr)
	}
	if got := f.stored(req); got.OwnerAgentID != "" {
		t.Fatalf("rejected leader claim after release changed owner: %+v", got)
	}
	if got := len(f.audits(req)); got != 2 {
		t.Fatalf("rejected leader claim after release wrote audits: %d", got)
	}
	claimRes, claimErr := f.owner(f.sec, req, "claim", f.leaderA, "cos claims released issue")
	if claimErr != nil {
		t.Fatalf("cos claim after Boss release: %v", claimErr)
	}
	if claimRes["changed"] != true || claimRes["previousOwnerAgentId"] != "" || claimRes["issue"].(map[string]any)["ownerAgentId"] != f.leaderA {
		t.Fatalf("cos claim after release result = %v", claimRes)
	}
	trail, err = f.env.app.BossIssueOwnerAudits(f.ctx, req, 20)
	if err != nil || len(trail) != 3 || trail[0].Action != "issue.claim" || trail[0].ActorID != f.sec {
		t.Fatalf("Boss audit trail after claim = %+v err=%v", trail, err)
	}

	// Stale (left) owner: Boss override records the prior left status.
	reqLeft := f.createOwned(f.leaderA, "left-override")
	if _, err := f.env.db.Exec(`UPDATE issues SET owner_agent_id = 'proud-james' WHERE id = ?`, reqLeft); err != nil {
		t.Fatalf("simulate left owner: %v", err)
	}
	res, err = f.env.app.BossOverrideIssueOwner(f.ctx, reqLeft, shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "fix stale owner", Scope: "stale-owner",
	})
	if err != nil {
		t.Fatalf("override left owner: %v", err)
	}
	if !res.Changed || res.PreviousOwnerAgentID != "proud-james" || res.Issue.OwnerAgentID != f.leaderC ||
		res.Issue.OwnerStatus != "active" {
		t.Fatalf("override left owner result = %+v", res)
	}
	leftAudits := f.audits(reqLeft)
	if len(leftAudits) != 1 || leftAudits[0].Detail["from"] != "proud-james" ||
		leftAudits[0].Detail["fromOwnerStatus"] != "left" || leftAudits[0].Detail["scope"] != "stale-owner" {
		t.Fatalf("override left owner audit = %+v", leftAudits)
	}
	// Audit read filters to ownership actions only (issue.create audit
	// targets the same issue but is excluded).
	leftTrail, err := f.env.app.BossIssueOwnerAudits(f.ctx, reqLeft, 20)
	if err != nil || len(leftTrail) != 1 || leftTrail[0].Action != "issue.owner.override" || leftTrail[0].Target != reqLeft {
		t.Fatalf("left owner Boss audit trail = %+v err=%v", leftTrail, err)
	}

	// Unknown issue.
	_, err = f.env.app.BossOverrideIssueOwner(f.ctx, "iss_missing_owner", shared.IssueOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "missing", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeNotFound, "issue not found", "")
	if _, err := f.env.app.BossIssueOwnerAudits(f.ctx, "iss_missing_owner", 20); err == nil {
		t.Fatalf("audits of unknown issue: want not found")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("audits of unknown issue error = %v", err)
	}
}

func stringSliceHas(v any, want string) bool {
	switch xs := v.(type) {
	case []any:
		for _, x := range xs {
			if s, _ := x.(string); s == want {
				return true
			}
		}
	case []string:
		for _, s := range xs {
			if s == want {
				return true
			}
		}
	}
	return false
}
