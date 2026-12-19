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

// TestRequirementInFlightGuardOnWorkTools covers the second half of the
// in-flight protection: a non-owner project actor cannot create/update tasks,
// edit, assign, change status or note work on another active leader's
// in-flight requirement. Owners and task-owning niuma keep working; unowned
// and stale-owner requirements stay open. A1's acceptance_submit contract is
// intentionally unchanged (pinned verbatim below).
func TestRequirementInFlightGuardOnWorkTools(t *testing.T) {
	f := newOwnerFixture(t)

	req := f.createOwned(f.leaderA, "guarded-work")
	inProgress := f.inProgressTask(f.leaderA, req, "in-progress work")
	backlog := f.createTask(f.leaderA, req, "backlog work")
	old := f.touchOld(req)
	baseTasks := f.taskCount(req)
	baseCreateAudits := f.countAudit("task.create")

	// requirement_update: another leader and the secretary are both blocked.
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"leader", map[string]any{"requirementId": req, "title": "hijack"}},
		{"secretary", map[string]any{"requirementId": req, "title": "secretary hijack"}},
	} {
		actor := f.leaderB
		if tc.name == "secretary" {
			actor = f.sec
		}
		_, toolErr := f.env.callTool(actor, "requirement_update", tc.args)
		requireOwnerProtectedError(t, toolErr, req, f.leaderA, f.nameA, "requirement_update", []string{inProgress}, false)
	}
	if got := f.stored(req); got.Title != "guarded-work" || got.UpdatedAt != old || got.OwnerAgentID != f.leaderA {
		t.Fatalf("guarded requirement_update changed state: %+v", got)
	}

	// task_create: another leader and the secretary cannot start new work.
	for _, actor := range []string{f.leaderB, f.sec} {
		_, toolErr := f.env.callTool(actor, "task_create", map[string]any{
			"requirementId": req, "title": "new work",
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
	_, toolErr := f.env.callTool(f.leaderB, "task_update", map[string]any{
		"taskId": inProgress, "status": shared.TaskDone,
	})
	requireOwnerProtectedError(t, toolErr, req, f.leaderA, f.nameA, "task_update", []string{inProgress}, false)
	if got := f.stored(req); got.UpdatedAt != old {
		t.Fatalf("blocked task mutations bumped requirement updated_at: %+v", got)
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

	// Board writes are outside the 7-tool in-flight guard: the secretary keeps
	// existing boss-level board access on the active owner's in-flight
	// requirement and the write is audited under the existing board action.
	if _, toolErr := f.env.callTool(f.sec, "block_insert", map[string]any{
		"requirementId": req, "text": "secretary board note while owner works",
	}); toolErr != nil {
		t.Fatalf("secretary block_insert on in-flight requirement: %v", toolErr)
	}
	if got := f.countAudit("board.block_insert"); got != 1 {
		t.Fatalf("board.block_insert audit count = %d, want 1", got)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("board write changed requirement ownership/updated_at: %+v", got)
	}

	// The owner keeps full control while in flight.
	updated, toolErr := f.env.callTool(f.leaderA, "requirement_update", map[string]any{
		"requirementId": req, "title": "guarded-work-renamed",
	})
	if toolErr != nil {
		t.Fatalf("owner requirement_update: %v", toolErr)
	}
	if got := updated.(map[string]any); got["title"] != "guarded-work-renamed" || got["ownerStatus"] != "active" || got["inFlight"] != true {
		t.Fatalf("owner requirement_update result = %v", got)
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
	// requirement (the guard only binds non-owner project actors).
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
	if _, toolErr := f.env.callTool(f.leaderB, "task_create", map[string]any{"requirementId": reqRun, "title": "work on running owner"}); toolErr != nil {
		t.Fatalf("task_create with ownerRunning only: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "requirement_update", map[string]any{"requirementId": reqRun, "title": "running-only edited"}); toolErr != nil {
		t.Fatalf("requirement_update with ownerRunning only: %v", toolErr)
	}
	if _, toolErr := f.owner(f.leaderB, reqRun, "claim", "", "owner is only running, not marked working"); toolErr != nil {
		t.Fatalf("leader claim with ownerRunning only: %v", toolErr)
	}
	if got := f.stored(reqRun); got.OwnerAgentID != f.leaderB {
		t.Fatalf("claim with ownerRunning only owner = %q, want %q", got.OwnerAgentID, f.leaderB)
	}
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderA, shared.AgentIdle, "sess-guard", nowString()); err != nil {
		t.Fatalf("reset leader A idle: %v", err)
	}

	// Unowned requirements are not guarded (A1/ownerless behavior preserved).
	reqUnowned := f.createBySecretary("guard-unowned", "")
	uTask := f.inProgressTask(f.leaderA, reqUnowned, "unowned in-progress work")
	if _, toolErr := f.env.callTool(f.leaderB, "task_create", map[string]any{
		"requirementId": reqUnowned, "title": "parallel work",
	}); toolErr != nil {
		t.Fatalf("task_create on unowned requirement: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "requirement_update", map[string]any{
		"requirementId": reqUnowned, "title": "unowned edited",
	}); toolErr != nil {
		t.Fatalf("requirement_update on unowned requirement: %v", toolErr)
	}
	if got := f.stored(reqUnowned); got.OwnerAgentID != "" {
		t.Fatalf("editing unowned requirement implicitly claimed it: %+v", got)
	}
	_ = uTask

	// Stale (archived) owners are not guarded: leaders can take over/work on
	// the requirement before claiming; once claimed, the new active owner is
	// protected in flight.
	reqArch := f.createOwned(f.leaderC, "guard-archived")
	archTask := f.inProgressTask(f.leaderC, reqArch, "archived work")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderC, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader C: %v", err)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "task_create", map[string]any{
		"requirementId": reqArch, "title": "takeover work",
	}); toolErr != nil {
		t.Fatalf("task_create on archived-owner requirement: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "requirement_update", map[string]any{
		"requirementId": reqArch, "title": "archived owner edited",
	}); toolErr != nil {
		t.Fatalf("requirement_update on archived-owner requirement: %v", toolErr)
	}
	// A1 acceptance contract: before claiming, another leader is still
	// rejected with the exact baseline message and no hint.
	_, toolErr = f.env.callTool(f.leaderB, "acceptance_submit", map[string]any{
		"requirementId": reqArch, "summary": "try stale acceptance",
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden || toolErr.Message != "requirement belongs to another leader" || toolErr.Hint != "" {
		t.Fatalf("acceptance_submit on stale-owner requirement = %v, want exact A1 rejection", toolErr)
	}
	// Claiming the stale requirement makes B the active owner; acceptance
	// then succeeds and the new owner is protected in flight.
	if _, toolErr := f.owner(f.leaderB, reqArch, "claim", "", "take over archived work"); toolErr != nil {
		t.Fatalf("claim archived-owner requirement: %v", toolErr)
	}
	if _, toolErr := f.env.callTool(f.leaderB, "acceptance_submit", map[string]any{
		"requirementId": reqArch, "summary": "takeover acceptance after claim",
	}); toolErr != nil {
		t.Fatalf("acceptance_submit after stale claim: %v", toolErr)
	}
	_, toolErr = f.env.callTool(f.leaderA, "task_create", map[string]any{
		"requirementId": reqArch, "title": "other leader work",
	})
	requireOwnerProtectedError(t, toolErr, reqArch, f.leaderB, f.nameB, "task_create", []string{archTask}, false)

	// Requirement guard: old owner A is now blocked from req, still owned by
	// A? No: req is owned by A; B (non-owner) must be rejected by A1's exact
	// acceptance message too, and that contract is unchanged.
	_, toolErr = f.env.callTool(f.leaderB, "acceptance_submit", map[string]any{
		"requirementId": req, "summary": "other leader acceptance",
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden || toolErr.Message != "requirement belongs to another leader" || toolErr.Hint != "" {
		t.Fatalf("acceptance_submit on owned requirement = %v, want exact A1 rejection", toolErr)
	}
	if got := f.stored(req); got.Status != shared.RequirementOpen || got.OwnerAgentID != f.leaderA {
		t.Fatalf("rejected acceptance changed requirement: %+v", got)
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

// TestBossOverrideRequirementOwner covers the legitimate exception: the
// authenticated Boss HTTP app path can assign/transfer/release ownership
// regardless of in-flight state, requires reason + scope, sets the owner
// directly (no bypass token), audits who/when/from/to/reason/scope, and
// exposes the ownership audit trail for the Boss.
func TestBossOverrideRequirementOwner(t *testing.T) {
	f := newOwnerFixture(t)
	req := f.createOwned(f.leaderA, "override-target")
	task := f.inProgressTask(f.leaderA, req, "boss-visible work")
	old := f.touchOld(req)

	// Validation: ownerAgentId (even empty string), reason and scope required.
	_, err := f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: nil, Reason: "missing target", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "ownerAgentId is required", "")
	_, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "  ", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "reason is required", "")
	_, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "no scope", Scope: "",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "scope is required", "")

	// Target validation: missing, non-leader and archived leaders are rejected.
	_, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr("ghost-leader"), Reason: "ghost", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeNotFound, "owner agent not found", "")
	_, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.sec), Reason: "not leader", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "active (non-archived) leader", "")
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderB, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive leader B: %v", err)
	}
	_, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderB), Reason: "archived", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeBadArg, "active (non-archived) leader", "")
	if got := f.stored(req); got.OwnerAgentID != f.leaderA || got.UpdatedAt != old {
		t.Fatalf("rejected Boss overrides changed state: %+v", got)
	}
	if got := len(f.audits(req)); got != 0 {
		t.Fatalf("rejected Boss overrides wrote audits: %d", got)
	}

	// Valid override to C while A's requirement is in flight.
	res, err := f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "Boss reassigns while A works on it", Scope: "in-flight",
	})
	if err != nil {
		t.Fatalf("Boss override in-flight assign: %v", err)
	}
	if !res.Changed || res.Action != "override" || res.PreviousOwnerAgentID != f.leaderA {
		t.Fatalf("override result meta = %+v", res)
	}
	if res.Requirement.OwnerAgentID != f.leaderC || res.Requirement.OwnerStatus != "active" ||
		res.Requirement.OwnerName != f.nameC || !res.Requirement.InFlight || res.Requirement.InFlightTaskCount != 1 ||
		len(res.Requirement.InFlightTaskIDs) != 1 || res.Requirement.InFlightTaskIDs[0] != task {
		t.Fatalf("override result requirement = %+v", res.Requirement)
	}
	stored := f.stored(req)
	if stored.OwnerAgentID != f.leaderC || stored.UpdatedAt == old || stored.Title != "override-target" {
		t.Fatalf("override stored requirement = %+v", stored)
	}
	if taskAfter, found, err := f.env.store.GetTask(f.ctx, task); err != nil || !found || taskAfter.Status != shared.TaskInProgress || taskAfter.Branch != "feat/owner-lifecycle" {
		t.Fatalf("override did not preserve task: %+v found=%v err=%v", taskAfter, found, err)
	}
	audits := f.audits(req)
	if len(audits) != 1 {
		t.Fatalf("override audits = %d, want 1: %+v", len(audits), audits)
	}
	a := audits[0]
	if a.Actor != shared.BossMemberID || a.Action != "requirement.owner.override" || a.DelegatedBy != "" || a.CreatedAt == "" {
		t.Fatalf("override audit row = %+v", a)
	}
	if a.Detail["from"] != f.leaderA || a.Detail["to"] != f.leaderC || a.Detail["fromOwnerStatus"] != "active" ||
		a.Detail["reason"] != "Boss reassigns while A works on it" || a.Detail["scope"] != "in-flight" ||
		a.Detail["override"] != true || a.Detail["inFlight"] != true || a.Detail["inFlightTaskCount"] != float64(1) ||
		!stringSliceHas(a.Detail["inFlightTaskIds"], task) || a.Detail["actorRole"] != shared.RoleBoss ||
		a.Detail["action"] != "override" {
		t.Fatalf("override audit detail = %#v", a.Detail)
	}

	// The override authorized this transfer only: there is no bypass token,
	// and the new owner C is protected in flight as usual.
	for _, actor := range []string{f.leaderA, f.sec} {
		_, toolErr := f.owner(actor, req, "claim", f.leaderA, "try to bypass")
		requireOwnerProtectedError(t, toolErr, req, f.leaderC, f.nameC, "claim", []string{task}, false)
	}
	if got := f.stored(req); got.OwnerAgentID != f.leaderC {
		t.Fatalf("non-Boss actor took over after override: %+v", got)
	}
	if got := len(f.audits(req)); got != 1 {
		t.Fatalf("blocked non-Boss attempts after override wrote audits: %d", got)
	}

	// Boss release override (explicit empty ownerAgentId): ownership becomes
	// empty, in-flight work is preserved, and the audit records who/when/from/to/reason/scope.
	old = f.touchOld(req)
	res, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(""), Reason: "Boss releases after handover conflict", Scope: "owner",
	})
	if err != nil {
		t.Fatalf("Boss override release: %v", err)
	}
	if !res.Changed || res.Action != "override" || res.PreviousOwnerAgentID != f.leaderC ||
		res.Requirement.OwnerAgentID != "" || res.Requirement.OwnerStatus != "none" ||
		!res.Requirement.InFlight || res.Requirement.InFlightTaskCount != 1 {
		t.Fatalf("override release result = %+v", res)
	}
	if after := f.stored(req); after.OwnerAgentID != "" || after.UpdatedAt == old {
		t.Fatalf("override release stored = %+v", after)
	}
	audits = f.audits(req)
	if len(audits) != 2 || audits[1].Actor != shared.BossMemberID || audits[1].Action != "requirement.owner.override" ||
		audits[1].Detail["from"] != f.leaderC || audits[1].Detail["to"] != "" ||
		audits[1].Detail["reason"] != "Boss releases after handover conflict" || audits[1].Detail["scope"] != "owner" ||
		audits[1].Detail["override"] != true || audits[1].Detail["fromOwnerStatus"] != "active" ||
		audits[1].Detail["inFlight"] != true {
		t.Fatalf("override release audit = %+v", audits[1])
	}

	// Boss audit trail read: newest first, ownership actions only, limit honored.
	trail, err := f.env.app.BossRequirementOwnerAudits(f.ctx, req, 20)
	if err != nil {
		t.Fatalf("BossRequirementOwnerAudits: %v", err)
	}
	if len(trail) != 2 || trail[0].ID <= trail[1].ID {
		t.Fatalf("Boss audit trail = %+v, want 2 rows newest first", trail)
	}
	if trail[0].ActorID != shared.BossMemberID || trail[0].Action != "requirement.owner.override" ||
		trail[1].ActorID != shared.BossMemberID || trail[1].Action != "requirement.owner.override" {
		t.Fatalf("Boss audit trail actions = %+v", trail)
	}
	if !strings.Contains(string(trail[0].Detail), `"to":""`) || !strings.Contains(string(trail[1].Detail), `"to":"`+f.leaderC+`"`) {
		t.Fatalf("Boss audit trail detail = %s / %s", trail[0].Detail, trail[1].Detail)
	}
	limited, err := f.env.app.BossRequirementOwnerAudits(f.ctx, req, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != trail[0].ID {
		t.Fatalf("Boss audit trail limit=1 = %+v err=%v", limited, err)
	}

	// No-op override (same current owner) changes nothing, bumps no
	// updated_at and writes no new audit row.
	old = f.touchOld(req)
	res, err = f.env.app.BossOverrideRequirementOwner(f.ctx, req, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(""), Reason: "still unowned", Scope: "owner",
	})
	if err != nil {
		t.Fatalf("no-op override: %v", err)
	}
	if res.Changed || res.Action != "override" || res.PreviousOwnerAgentID != "" || res.Requirement.OwnerAgentID != "" {
		t.Fatalf("no-op override result = %+v", res)
	}
	if got := f.stored(req); got.UpdatedAt != old {
		t.Fatalf("no-op override bumped updated_at: %+v", got)
	}
	if got := len(f.audits(req)); got != 2 {
		t.Fatalf("no-op override wrote audit: %d", got)
	}

	// After release, the unowned requirement is claimable again (work kept).
	claimRes, claimErr := f.owner(f.leaderA, req, "claim", "", "claim released requirement")
	if claimErr != nil {
		t.Fatalf("claim after Boss release: %v", claimErr)
	}
	if claimRes["changed"] != true || claimRes["previousOwnerAgentId"] != "" || claimRes["requirement"].(map[string]any)["ownerAgentId"] != f.leaderA {
		t.Fatalf("claim after release result = %v", claimRes)
	}
	trail, err = f.env.app.BossRequirementOwnerAudits(f.ctx, req, 20)
	if err != nil || len(trail) != 3 || trail[0].Action != "requirement.claim" || trail[0].ActorID != f.leaderA {
		t.Fatalf("Boss audit trail after claim = %+v err=%v", trail, err)
	}

	// Stale (left) owner: Boss override records the prior left status.
	reqLeft := f.createOwned(f.leaderA, "left-override")
	if _, err := f.env.db.Exec(`UPDATE requirements SET owner_agent_id = 'proud-james' WHERE id = ?`, reqLeft); err != nil {
		t.Fatalf("simulate left owner: %v", err)
	}
	res, err = f.env.app.BossOverrideRequirementOwner(f.ctx, reqLeft, shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "fix stale owner", Scope: "stale-owner",
	})
	if err != nil {
		t.Fatalf("override left owner: %v", err)
	}
	if !res.Changed || res.PreviousOwnerAgentID != "proud-james" || res.Requirement.OwnerAgentID != f.leaderC ||
		res.Requirement.OwnerStatus != "active" {
		t.Fatalf("override left owner result = %+v", res)
	}
	leftAudits := f.audits(reqLeft)
	if len(leftAudits) != 1 || leftAudits[0].Detail["from"] != "proud-james" ||
		leftAudits[0].Detail["fromOwnerStatus"] != "left" || leftAudits[0].Detail["scope"] != "stale-owner" {
		t.Fatalf("override left owner audit = %+v", leftAudits)
	}
	// Audit read filters to ownership actions only (requirement.create audit
	// targets the same requirement but is excluded).
	leftTrail, err := f.env.app.BossRequirementOwnerAudits(f.ctx, reqLeft, 20)
	if err != nil || len(leftTrail) != 1 || leftTrail[0].Action != "requirement.owner.override" || leftTrail[0].Target != reqLeft {
		t.Fatalf("left owner Boss audit trail = %+v err=%v", leftTrail, err)
	}

	// Unknown requirement.
	_, err = f.env.app.BossOverrideRequirementOwner(f.ctx, "req_missing_owner", shared.RequirementOwnerOverrideInput{
		OwnerAgentID: ownerStrPtr(f.leaderC), Reason: "missing", Scope: "in-flight",
	})
	requireOwnerErr(t, asSharedError(t, err), shared.CodeNotFound, "requirement not found", "")
	if _, err := f.env.app.BossRequirementOwnerAudits(f.ctx, "req_missing_owner", 20); err == nil {
		t.Fatalf("audits of unknown requirement: want not found")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("audits of unknown requirement error = %v", err)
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
