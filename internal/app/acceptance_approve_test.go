package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

// H4: Boss approve directly resolves a submitted acceptance without relying on
// an acceptance room or a leader membership row. These tests cover the normal
// open-room path (task convergence, notice, knowledge, audit, replay) and the
// orphan path (missing leader + missing room row), plus closed-room and
// conflicting-state guards.

func approveNoticeCount(t *testing.T, env *appEnv, agentID string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM notices WHERE agent_id = ? AND kind = ?`, agentID, "acceptance.resolved").Scan(&n); err != nil {
		t.Fatalf("count acceptance.resolved notices for %s: %v", agentID, err)
	}
	return n
}

func TestBossApproveAcceptanceDirectOpenRoomConvergesTasks(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("H4 直接通过 leader")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	projectID := closureProject(t, env, leaderID, "H4 直接通过项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "H4 直接通过需求")

	out, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": "实现直接通过"})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID := truthMap(t, out)["id"].(string)

	acc := closureSubmit(t, env, leaderID, reqID, "完成直接通过", "go test ./...", "feat/h4-approve", []string{"commit:aaaaaaa"})
	res, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "验收通过，辛苦"})
	if err != nil {
		t.Fatalf("BossApproveAcceptance: %v", err)
	}
	if !res.Changed || res.Acceptance.Status != shared.AcceptanceAccepted || res.Acceptance.ResolvedAt == "" {
		t.Fatalf("approve result = %+v", res)
	}
	if res.Requirement.Status != shared.RequirementAccepted || res.Requirement.ClosedAt == "" {
		t.Fatalf("approved requirement = %+v", res.Requirement)
	}
	if res.Room == nil || res.Room.Status != shared.RoomClosed || res.Room.ClosedAt == "" {
		t.Fatalf("approved room = %+v, want closed", res.Room)
	}
	if res.Message != nil {
		t.Fatalf("direct approve should not write a decision message: %+v", res.Message)
	}

	// Room row closed; card projection approved (derived from acceptance row).
	if room := closureRoomState(t, env, acc.RoomID); room.Status != shared.RoomClosed {
		t.Fatalf("room after approve = %+v", room)
	}
	if got := closureCardStatus(t, env, acc.RoomID, acc.AcceptanceID); got != shared.CardApproved {
		t.Fatalf("card status after approve = %q", got)
	}

	// Linked open task converged to done, audited source=acceptance (H2).
	task, found, terr := env.store.GetTask(ctx, taskID)
	if terr != nil || !found {
		t.Fatalf("GetTask(%s): found=%v err=%v", taskID, found, terr)
	}
	if task.Status != shared.TaskDone {
		t.Fatalf("task status = %q, want done", task.Status)
	}
	audits := truthAuditDetails(t, env, "task.status", taskID)
	if len(audits) != 1 {
		t.Fatalf("task.status audits = %d, want 1: %#v", len(audits), audits)
	}
	if a := audits[0]; a["status"] != shared.TaskDone || a["fromStatus"] != shared.TaskBacklog ||
		a["auto"] != true || a["source"] != "acceptance" || a["requirementId"] != reqID ||
		a["requirementStatus"] != shared.RequirementAccepted {
		t.Fatalf("task convergence audit = %#v", a)
	}
	summary := truthAuditDetails(t, env, "requirement.tasks.converged", reqID)
	if len(summary) != 1 || summary[0]["source"] != "acceptance" || summary[0]["changedCount"] != float64(1) {
		t.Fatalf("requirement.tasks.converged = %#v", summary)
	}

	// Decision audit: outcome accepted + acceptance/requirement/round/reason.
	decisionAudits := closureAuditsByAction(t, env, acc.AcceptanceID, "decision")
	if len(decisionAudits) != 1 {
		t.Fatalf("decision audits = %d, want 1", len(decisionAudits))
	}
	detail := closureDetail(t, decisionAudits[0])
	if decisionAudits[0].ActorID != shared.BossMemberID ||
		detail["decision"] != shared.DecisionApproved || detail["outcome"] != shared.AcceptanceAccepted ||
		detail["reason"] != "验收通过，辛苦" || detail["acceptanceId"] != acc.AcceptanceID ||
		detail["requirementId"] != reqID || detail["round"] != float64(1) ||
		detail["requirementStatus"] != shared.RequirementAccepted {
		t.Fatalf("approve audit = actor %q detail %#v", decisionAudits[0].ActorID, detail)
	}

	// Leader notice exists; acceptance knowledge memory was written.
	if n := approveNoticeCount(t, env, leaderID); n != 1 {
		t.Fatalf("acceptance.resolved notices = %d, want 1", n)
	}
	memoryPath := filepath.Join(env.dir, "projects", projectID, "knowledge", "acceptance", reqID+".md")
	if _, statErr := os.Stat(memoryPath); statErr != nil {
		t.Fatalf("acceptance knowledge missing at %s: %v", memoryPath, statErr)
	}

	// Replay: changed=false, no duplicate audit and no duplicate notice.
	replay, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "验收通过，辛苦"})
	if err != nil || replay.Changed || replay.Acceptance.Status != shared.AcceptanceAccepted {
		t.Fatalf("approve replay = %+v err=%v", replay, err)
	}
	if got := len(closureAuditsByAction(t, env, acc.AcceptanceID, "decision")); got != 1 {
		t.Fatalf("approve replay added decision audits: %d", got)
	}
	if n := approveNoticeCount(t, env, leaderID); n != 1 {
		t.Fatalf("approve replay added notices: %d", n)
	}

	// Other outcomes after acceptance conflict; unknown id is not found.
	if _, err := env.app.BossRejectAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceRejectInput{Reason: "太晚打回"}); err == nil {
		t.Fatalf("reject after accept succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("reject after accept error = %v", err)
	}
	if _, err := env.app.BossSupersedeAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "太晚替代"}); err == nil {
		t.Fatalf("supersede after accept succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("supersede after accept error = %v", err)
	}
	if _, err := env.app.BossApproveAcceptance(ctx, "msg_missing", shared.AcceptanceApproveInput{}); err == nil {
		t.Fatalf("approve missing acceptance succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("approve missing acceptance error = %v", err)
	}
}

func TestBossApproveAcceptanceOrphanMissingLeaderAndRoomRow(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("H4 孤儿 leader")
	projectID := closureProject(t, env, leaderID, "H4 孤儿项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "H4 孤儿需求")
	acc := closureSubmit(t, env, leaderID, reqID, "孤儿提交", "go test ./...", "feat/h4-orphan", []string{"commit:bbbbbbb"})

	// Simulate the real legacy orphan: no leader row and no room row, only the
	// acceptance references their ids.
	if _, err := env.db.Exec(`UPDATE acceptances SET leader_id = ?, room_id = ? WHERE id = ?`,
		"leader_missing_h4", "room_missing_h4", acc.AcceptanceID); err != nil {
		t.Fatalf("orphan acceptance fixture: %v", err)
	}
	list, err := env.app.BossAcceptanceList(ctx, "submitted", "")
	if err != nil {
		t.Fatalf("BossAcceptanceList: %v", err)
	}
	item := closureItemByID(t, list, acc.AcceptanceID)
	flags := closureFlagSet(item)
	if !flags[shared.AcceptanceFlagLeaderMissing] || item.LeaderStatus != "missing" || item.RoomStatus != "missing" {
		t.Fatalf("orphan queue item = %+v", item)
	}

	res, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "孤儿卡也通过"})
	if err != nil {
		t.Fatalf("BossApproveAcceptance orphan: %v", err)
	}
	if !res.Changed || res.Acceptance.Status != shared.AcceptanceAccepted || res.Acceptance.ResolvedAt == "" {
		t.Fatalf("orphan approve result = %+v", res)
	}
	if res.Requirement.Status != shared.RequirementAccepted || res.Requirement.ClosedAt == "" {
		t.Fatalf("orphan approved requirement = %+v", res.Requirement)
	}
	if res.Room != nil {
		t.Fatalf("orphan approve room = %+v, want nil (room row missing)", res.Room)
	}
	// No notice is written for a missing leader: approval never depends on it.
	if n := approveNoticeCount(t, env, "leader_missing_h4"); n != 0 {
		t.Fatalf("missing leader got %d acceptance.resolved notices", n)
	}
	decisionAudits := closureAuditsByAction(t, env, acc.AcceptanceID, "decision")
	if len(decisionAudits) != 1 {
		t.Fatalf("orphan decision audits = %d, want 1", len(decisionAudits))
	}
	detail := closureDetail(t, decisionAudits[0])
	if decisionAudits[0].ActorID != shared.BossMemberID || detail["outcome"] != shared.AcceptanceAccepted ||
		detail["decision"] != shared.DecisionApproved || detail["acceptanceId"] != acc.AcceptanceID ||
		detail["requirementId"] != reqID || detail["round"] != float64(1) {
		t.Fatalf("orphan approve audit = actor %q detail %#v", decisionAudits[0].ActorID, detail)
	}
	// Replay is idempotent.
	replay, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{})
	if err != nil || replay.Changed {
		t.Fatalf("orphan approve replay = %+v err=%v", replay, err)
	}
	if got := len(closureAuditsByAction(t, env, acc.AcceptanceID, "decision")); got != 1 {
		t.Fatalf("orphan replay added audits: %d", got)
	}
	// The queue no longer lists it as submitted.
	after, err := env.app.BossAcceptanceList(ctx, "submitted", "")
	if err != nil {
		t.Fatalf("BossAcceptanceList after: %v", err)
	}
	for _, entry := range after.Acceptances {
		if entry.ID == acc.AcceptanceID {
			t.Fatalf("approved orphan still listed as submitted: %+v", entry)
		}
	}
}

func TestBossApproveAcceptanceClosedRoomAndNonSubmittedStates(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("H4 已关房 leader")
	projectID := closureProject(t, env, leaderID, "H4 已关房项目")

	// Room already closed: approval still succeeds and returns the closed room.
	reqClosed := closureRequirement(t, env, leaderID, projectID, "H4 已关房需求")
	accClosed := closureSubmit(t, env, leaderID, reqClosed, "房间已关", "go test ./...", "feat/h4-closed", []string{"commit:ccccccc"})
	if _, err := env.db.Exec(`UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`,
		shared.RoomClosed, "2026-12-19T00:00:00Z", accClosed.RoomID); err != nil {
		t.Fatalf("close room fixture: %v", err)
	}
	res, err := env.app.BossApproveAcceptance(ctx, accClosed.AcceptanceID, shared.AcceptanceApproveInput{})
	if err != nil {
		t.Fatalf("approve closed-room acceptance: %v", err)
	}
	if !res.Changed || res.Acceptance.Status != shared.AcceptanceAccepted ||
		res.Room == nil || res.Room.Status != shared.RoomClosed {
		t.Fatalf("closed-room approve = %+v", res)
	}
	if req := closureRequirementState(t, env, reqClosed); req.Status != shared.RequirementAccepted {
		t.Fatalf("closed-room requirement = %+v", req)
	}

	// Rejected card: approve conflicts and leaves the state alone.
	reqRej := closureRequirement(t, env, leaderID, projectID, "H4 已打回需求")
	accRej := closureSubmit(t, env, leaderID, reqRej, "已打回", "go test ./...", "feat/h4-rej", []string{"commit:ddddddd"})
	if _, err := env.app.BossRejectAcceptance(ctx, accRej.AcceptanceID, shared.AcceptanceRejectInput{Reason: "返工"}); err != nil {
		t.Fatalf("BossRejectAcceptance: %v", err)
	}
	if _, err := env.app.BossApproveAcceptance(ctx, accRej.AcceptanceID, shared.AcceptanceApproveInput{}); err == nil {
		t.Fatalf("approve rejected acceptance succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("approve rejected acceptance error = %v", err)
	}
	if got := closureAcceptanceState(t, env, accRej.AcceptanceID).Status; got != shared.AcceptanceRejected {
		t.Fatalf("rejected acceptance mutated to %q", got)
	}

	// Withdrawn card: approve conflicts.
	reqWd := closureRequirement(t, env, leaderID, projectID, "H4 已撤回需求")
	accWd := closureSubmit(t, env, leaderID, reqWd, "已撤回", "go test ./...", "feat/h4-wd", []string{"commit:eeeeeee"})
	if _, toolErr := env.callTool(leaderID, "acceptance_withdraw", map[string]any{"acceptanceId": accWd.AcceptanceID}); toolErr != nil {
		t.Fatalf("acceptance_withdraw: %v", toolErr)
	}
	if _, err := env.app.BossApproveAcceptance(ctx, accWd.AcceptanceID, shared.AcceptanceApproveInput{}); err == nil {
		t.Fatalf("approve withdrawn acceptance succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("approve withdrawn acceptance error = %v", err)
	}
}
