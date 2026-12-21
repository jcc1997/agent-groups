package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	beforeRoom, berr := env.app.GetRoom(ctx, acc.RoomID)
	if berr != nil {
		t.Fatalf("GetRoom before approve: %v", berr)
	}
	if beforeRoom.UnreadCount == 0 {
		t.Fatalf("acceptance room unreadCount before approve = 0, want > 0")
	}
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
	afterRoom, aerr := env.app.GetRoom(ctx, acc.RoomID)
	if aerr != nil {
		t.Fatalf("GetRoom after approve: %v", aerr)
	}
	if afterRoom.UnreadCount != 0 {
		t.Fatalf("acceptance room unreadCount after approve = %d, want 0 (Leader nav dot must clear)", afterRoom.UnreadCount)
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
	if n := acceptanceResultCount(t, env); n != 0 {
		t.Fatalf("missing leader got %d acceptance result cards", n)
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
	if beforeClosed, gerr := env.app.GetRoom(ctx, accClosed.RoomID); gerr != nil || beforeClosed.UnreadCount == 0 {
		t.Fatalf("closed acceptance room unreadCount before approve = %+v err=%v, want > 0", beforeClosed, gerr)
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
	if afterClosed, gerr := env.app.GetRoom(ctx, accClosed.RoomID); gerr != nil || afterClosed.UnreadCount != 0 {
		t.Fatalf("closed acceptance room unreadCount after approve = %+v err=%v, want 0", afterClosed, gerr)
	}

	// Rejected card: approve conflicts and leaves the state alone.
	reqRej := closureRequirement(t, env, leaderID, projectID, "H4 已打回需求")
	accRej := closureSubmit(t, env, leaderID, reqRej, "已打回", "go test ./...", "feat/h4-rej", []string{"commit:ddddddd"})
	if _, err := env.app.BossRejectAcceptance(ctx, accRej.AcceptanceID, shared.AcceptanceRejectInput{Reason: "返工"}); err != nil {
		t.Fatalf("BossRejectAcceptance: %v", err)
	}
	if roomAfterReject, gerr := env.app.GetRoom(ctx, accRej.RoomID); gerr != nil || roomAfterReject.UnreadCount != 0 {
		t.Fatalf("acceptance room unreadCount after reject = %+v err=%v, want 0", roomAfterReject, gerr)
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
	if beforeWd, gerr := env.app.GetRoom(ctx, accWd.RoomID); gerr != nil || beforeWd.UnreadCount == 0 {
		t.Fatalf("acceptance room unreadCount before withdraw = %+v err=%v, want > 0", beforeWd, gerr)
	}
	if _, toolErr := env.callTool(leaderID, "acceptance_withdraw", map[string]any{"acceptanceId": accWd.AcceptanceID}); toolErr != nil {
		t.Fatalf("acceptance_withdraw: %v", toolErr)
	}
	if roomAfterWd, gerr := env.app.GetRoom(ctx, accWd.RoomID); gerr != nil || roomAfterWd.UnreadCount != 0 {
		t.Fatalf("acceptance room unreadCount after withdraw = %+v err=%v, want 0", roomAfterWd, gerr)
	}
	if _, err := env.app.BossApproveAcceptance(ctx, accWd.AcceptanceID, shared.AcceptanceApproveInput{}); err == nil {
		t.Fatalf("approve withdrawn acceptance succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("approve withdrawn acceptance error = %v", err)
	}
}

func TestAcceptanceOutcomePathsClearBossUnread(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("H4 已读游标 leader")
	projectID := closureProject(t, env, leaderID, "H4 已读游标项目")
	unread := func(label, roomID string) int {
		t.Helper()
		detail, err := env.app.GetRoom(ctx, roomID)
		if err != nil {
			t.Fatalf("GetRoom(%s): %v", label, err)
		}
		return detail.UnreadCount
	}

	// Supersede goes through resolveAcceptance; closing the room must mark it read.
	reqSuper := closureRequirement(t, env, leaderID, projectID, "H4 替代清未读")
	accSuper := closureSubmit(t, env, leaderID, reqSuper, "等待替代", "go test ./...", "feat/h4-unread-super", []string{"commit:fffffff"})
	if got := unread("supersede before", accSuper.RoomID); got == 0 {
		t.Fatalf("supersede room unreadCount before outcome = 0, want > 0")
	}
	if _, err := env.app.BossSupersedeAcceptance(ctx, accSuper.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "新需求替代"}); err != nil {
		t.Fatalf("BossSupersedeAcceptance: %v", err)
	}
	if got := unread("supersede after", accSuper.RoomID); got != 0 {
		t.Fatalf("acceptance room unreadCount after supersede = %d, want 0", got)
	}

	// Closed-room reject fallback (resolveAcceptance) must mark the room read too.
	reqClosed := closureRequirement(t, env, leaderID, projectID, "H4 关房打回清未读")
	accClosed := closureSubmit(t, env, leaderID, reqClosed, "房间已关闭后打回", "go test ./...", "feat/h4-unread-close", []string{"commit:ggggggg"})
	if _, err := env.db.Exec(`UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`,
		shared.RoomClosed, "2026-12-19T00:00:00Z", accClosed.RoomID); err != nil {
		t.Fatalf("close room fixture: %v", err)
	}
	if got := unread("closed-room reject before", accClosed.RoomID); got == 0 {
		t.Fatalf("closed-room reject unreadCount before outcome = 0, want > 0")
	}
	if _, err := env.app.BossRejectAcceptance(ctx, accClosed.AcceptanceID, shared.AcceptanceRejectInput{Reason: "需返工"}); err != nil {
		t.Fatalf("BossRejectAcceptance closed room: %v", err)
	}
	if got := unread("closed-room reject after", accClosed.RoomID); got != 0 {
		t.Fatalf("acceptance room unreadCount after closed-room reject = %d, want 0", got)
	}

	// Secretary relaying a legacy room decision as the Boss: the Boss cursor must
	// clear as well, otherwise the closed room stays unread for the Boss.
	secID, _ := env.seedSecretary()
	reqSec := closureRequirement(t, env, leaderID, projectID, "H4 秘书代裁决清未读")
	accSec := closureSubmit(t, env, leaderID, reqSec, "秘书代裁决", "go test ./...", "feat/h4-unread-sec", []string{"commit:hhhhhhh"})
	secAgent, found, serr := env.store.GetAgent(ctx, secID)
	if serr != nil || !found {
		t.Fatalf("GetAgent(secretary): found=%v err=%v", found, serr)
	}
	if got := unread("secretary decision before", accSec.RoomID); got == 0 {
		t.Fatalf("secretary-decision room unreadCount before outcome = 0, want > 0")
	}
	decisionData, _ := json.Marshal(shared.DecisionData{RefMessageID: accSec.AcceptanceID, Decision: shared.DecisionApproved, Note: "代 boss 通过"})
	if _, err := env.app.decideByActor(ctx, agentActor(secAgent), accSec.RoomID, shared.BossMessageInput{Kind: shared.MessageDecision, Data: decisionData}); err != nil {
		t.Fatalf("secretary decideByActor: %v", err)
	}
	if got := unread("secretary decision after", accSec.RoomID); got != 0 {
		t.Fatalf("acceptance room unreadCount after secretary decision = %d, want 0", got)
	}

	// Manual read-only close of an open acceptance room with no submitted card
	// (legacy drift fixture: card already resolved, room left open).
	reqManual := closureRequirement(t, env, leaderID, projectID, "H4 只读关房清未读")
	accManual := closureSubmit(t, env, leaderID, reqManual, "只读关房", "go test ./...", "feat/h4-unread-manual", []string{"commit:iiiiiii"})
	if _, err := env.db.Exec(`UPDATE acceptances SET status = ? WHERE id = ?`, shared.AcceptanceRejected, accManual.AcceptanceID); err != nil {
		t.Fatalf("manual-close fixture: %v", err)
	}
	if got := unread("manual close before", accManual.RoomID); got == 0 {
		t.Fatalf("manual-close room unreadCount before close = 0, want > 0")
	}
	if _, err := env.app.CloseRoom(ctx, accManual.RoomID); err != nil {
		t.Fatalf("CloseRoom read-only acceptance: %v", err)
	}
	if got := unread("manual close after", accManual.RoomID); got != 0 {
		t.Fatalf("acceptance room unreadCount after read-only close = %d, want 0", got)
	}
}

// LEAD-08 terminal guard: a submitted card left over on an already terminal
// requirement (closed or cancelled) is refused, never resurrects the
// requirement or rewrites closedAt, and is closed as superseded instead of
// staying pending forever.
func TestBossApproveAcceptanceTerminalRequirementRefused(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("H4 终态守卫 leader")
	projectID := closureProject(t, env, leaderID, "H4 终态守卫项目")

	for _, status := range []string{shared.RequirementClosed, shared.RequirementCancelled} {
		status := status
		t.Run(status, func(t *testing.T) {
			reqID := closureRequirement(t, env, leaderID, projectID, "终态守卫-"+status)
			acc := closureSubmit(t, env, leaderID, reqID, "终态下残留卡", "go test ./...", "feat/h4-terminal",
				[]string{"commit:cccccccccccccccccccccccccccccccccccccccc"})
			closedAt := "2026-12-19T09:00:00Z"
			if err := env.store.SetRequirementStatus(ctx, reqID, status, closedAt, nowString()); err != nil {
				t.Fatalf("fixture set requirement %s: %v", status, err)
			}

			if _, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "不该通过"}); err == nil {
				t.Fatalf("approve on %s requirement succeeded", status)
			} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict ||
				e.Message != "requirement is already closed or accepted" || e.Hint == "" {
				t.Fatalf("approve on %s requirement error = %v", status, err)
			}

			if req := closureRequirementState(t, env, reqID); req.Status != status || req.ClosedAt != closedAt {
				t.Fatalf("refused approve changed terminal requirement: %+v, want %s closedAt=%s", req, status, closedAt)
			}
			if card := closureAcceptanceState(t, env, acc.AcceptanceID); card.Status != shared.AcceptanceSuperseded || card.ResolvedAt == "" {
				t.Fatalf("leftover card after refused approve = %+v, want superseded", card)
			}
			if got := closureCardStatus(t, env, acc.RoomID, acc.AcceptanceID); got != shared.CardSuperseded {
				t.Fatalf("card projection after refused approve = %q, want superseded", got)
			}
			if room := closureRoomState(t, env, acc.RoomID); room.Status != shared.RoomClosed {
				t.Fatalf("acceptance room after refused approve = %+v, want closed", room)
			}
			supersedes := closureAuditsByAction(t, env, acc.AcceptanceID, "acceptance.supersede")
			if len(supersedes) != 1 {
				t.Fatalf("supersede audits = %d, want 1: %+v", len(supersedes), supersedes)
			}
			detail := closureDetail(t, supersedes[0])
			if detail["auto"] != true || detail["source"] != "acceptance.approve" ||
				detail["requirementStatus"] != status || detail["outcome"] != shared.AcceptanceSuperseded {
				t.Fatalf("supersede audit detail = %#v", detail)
			}
			if decisions := closureAuditsByAction(t, env, acc.AcceptanceID, "decision"); len(decisions) != 0 {
				t.Fatalf("refused approve wrote decision audits: %+v", decisions)
			}

			// Replay: the card is no longer submitted, so the guard is stable:
			// no second supersede audit and no requirement write.
			if _, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{}); err == nil {
				t.Fatalf("replayed approve succeeded")
			}
			if supersedes := closureAuditsByAction(t, env, acc.AcceptanceID, "acceptance.supersede"); len(supersedes) != 1 {
				t.Fatalf("replay wrote extra supersede audits: %+v", supersedes)
			}
			if req := closureRequirementState(t, env, reqID); req.Status != status || req.ClosedAt != closedAt {
				t.Fatalf("replay changed terminal requirement: %+v", req)
			}
		})
	}
}

// ----- H5: visible Boss acceptance result card in the leader room -----

// acceptanceResultCards returns the Boss-authored acceptance result cards in
// the room (the deterministic client message id marks them).
func acceptanceResultCards(t *testing.T, env *appEnv, roomID string) []shared.Message {
	t.Helper()
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 100)
	if err != nil {
		t.Fatalf("ListMessagesPage(%s): %v", roomID, err)
	}
	out := []shared.Message{}
	for _, m := range page.Messages {
		if m.Kind == shared.MessageAcceptance && m.AuthorID == shared.BossMemberID &&
			strings.HasPrefix(m.ClientMsgID, shared.BossMemberID+":acceptance-result:") {
			out = append(out, m)
		}
	}
	return out
}

func acceptanceResultCount(t *testing.T, env *appEnv) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE kind = ? AND client_msg_id LIKE ?`,
		shared.MessageAcceptance, shared.BossMemberID+":acceptance-result:%").Scan(&n); err != nil {
		t.Fatalf("count acceptance result cards: %v", err)
	}
	return n
}

func acceptanceResultData(t *testing.T, m shared.Message) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal(m.Data, &data); err != nil {
		t.Fatalf("decode acceptance result data %s: %v", m.Data, err)
	}
	return data
}

// bossDecisionMessagesInRoom counts the plain decision lines the Boss authored
// in a room: the acceptance result must be an acceptance card, not one of them.
func bossDecisionMessagesInRoom(t *testing.T, env *appEnv, roomID string) int {
	t.Helper()
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 100)
	if err != nil {
		t.Fatalf("ListMessagesPage(%s): %v", roomID, err)
	}
	n := 0
	for _, m := range page.Messages {
		if m.Kind == shared.MessageDecision && m.AuthorID == shared.BossMemberID {
			n++
		}
	}
	return n
}

func TestBossApproveAcceptancePostsBossResultCardInLeaderRoom(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 通过卡片 leader")
	projectID := closureProject(t, env, leaderID, "H5 通过卡片项目")
	reqTitle := "H5 通过卡片需求"
	reqID := closureRequirement(t, env, leaderID, projectID, reqTitle)
	acc := closureSubmit(t, env, leaderID, reqID, "完成通过卡片", "go test ./...", "feat/h5-card", []string{"commit:aaaaaaa"})

	before := env.app.Bus().LastID()
	res, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "验收通过，辛苦"})
	if err != nil || !res.Changed {
		t.Fatalf("BossApproveAcceptance: res=%+v err=%v", res, err)
	}

	cards := acceptanceResultCards(t, env, leaderRoomID)
	if len(cards) != 1 {
		t.Fatalf("acceptance result cards in leader room = %d, want 1", len(cards))
	}
	card := cards[0]
	if card.AuthorKind != shared.AuthorBoss || card.Kind != shared.MessageAcceptance {
		t.Fatalf("result card author/kind = %s/%s, want boss/acceptance", card.AuthorKind, card.Kind)
	}
	if !strings.Contains(card.Text, reqTitle) || !strings.Contains(card.Text, "验收通过，辛苦") {
		t.Fatalf("result card text = %q, want requirement title + boss note", card.Text)
	}
	data := acceptanceResultData(t, card)
	if data["decision"] != shared.DecisionApproved || data["note"] != "验收通过，辛苦" ||
		data["requirementId"] != reqID || data["acceptanceId"] != acc.AcceptanceID ||
		data["refMessageId"] != acc.AcceptanceID || data["requirementTitle"] != reqTitle ||
		data["summary"] != "完成通过卡片" || data["branch"] != "feat/h5-card" ||
		data["round"] != float64(1) || data["howVerified"] != "go test ./..." {
		t.Fatalf("result card data = %#v", data)
	}
	if ev, _ := data["evidence"].([]any); len(ev) != 1 || ev[0] != "commit:aaaaaaa" {
		t.Fatalf("result card evidence = %#v", data["evidence"])
	}

	// Card projection: the message stream renders a real acceptance card
	// (approved, with the Boss note), not a decision line.
	if card.Card == nil || card.Card.Kind != shared.CardAcceptance ||
		card.Card.Status != shared.CardApproved || card.Card.Note != "验收通过，辛苦" ||
		card.Card.RequirementID != reqID {
		t.Fatalf("result card projection = %+v", card.Card)
	}
	if n := bossDecisionMessagesInRoom(t, env, leaderRoomID); n != 0 {
		t.Fatalf("Boss decision lines in leader room = %d, want 0", n)
	}

	// SSE: the card is published as message.created for the leader room.
	replay, _, cancel := env.app.Bus().Subscribe(before, 512)
	cancel()
	visible := false
	for _, ev := range replay {
		if ev.Type != "message.created" {
			continue
		}
		var payload struct {
			RoomID  string `json:"roomId"`
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("decode message.created: %v", err)
		}
		if payload.RoomID == leaderRoomID && payload.Message.ID == card.ID {
			visible = true
		}
	}
	if !visible {
		t.Fatalf("result card %s not published as message.created in room %s", card.ID, leaderRoomID)
	}

	// The original leader-inbox notice is kept next to the new card.
	if n := approveNoticeCount(t, env, leaderID); n != 1 {
		t.Fatalf("acceptance.resolved notices = %d, want 1", n)
	}

	// Replay is idempotent: changed=false and no second card.
	replayRes, rerr := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{})
	if rerr != nil || replayRes.Changed {
		t.Fatalf("approve replay = %+v err=%v", replayRes, rerr)
	}
	if got := acceptanceResultCount(t, env); got != 1 {
		t.Fatalf("acceptance result cards after replay = %d, want 1", got)
	}
}

func TestBossApproveAcceptanceCardFailureDoesNotBlockApproval(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 发卡失败 leader")
	projectID := closureProject(t, env, leaderID, "H5 发卡失败项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "H5 发卡失败需求")
	acc := closureSubmit(t, env, leaderID, reqID, "发卡失败", "go test ./...", "feat/h5-fail", []string{"commit:bbbbbbb"})

	// Inject a real insert failure for the result card at the DB boundary:
	// the card write must stay best-effort after the approval transaction.
	if _, err := env.db.Exec(`CREATE TRIGGER h5_fail_result_card BEFORE INSERT ON messages
		WHEN NEW.client_msg_id LIKE 'boss:acceptance-result:%'
		BEGIN SELECT RAISE(ABORT, 'injected acceptance result card failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	res, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "仍然通过"})
	if err != nil || !res.Changed || res.Acceptance.Status != shared.AcceptanceAccepted {
		t.Fatalf("approve with failing card = %+v err=%v, want committed acceptance", res, err)
	}
	if got := closureAcceptanceState(t, env, acc.AcceptanceID).Status; got != shared.AcceptanceAccepted {
		t.Fatalf("acceptance status = %q, want accepted", got)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementAccepted {
		t.Fatalf("requirement status = %q, want accepted", req.Status)
	}
	if got := acceptanceResultCount(t, env); got != 0 {
		t.Fatalf("acceptance result cards after injected failure = %d, want 0", got)
	}
	if cards := acceptanceResultCards(t, env, leaderRoomID); len(cards) != 0 {
		t.Fatalf("leader room cards after injected failure = %d, want 0", len(cards))
	}
}

func TestAcceptanceRoomDecisionPostsBossResultCardInLeaderRoom(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 房内裁决 leader")
	projectID := closureProject(t, env, leaderID, "H5 房内裁决项目")
	reqTitle := "H5 房内裁决需求"
	reqID := closureRequirement(t, env, leaderID, projectID, reqTitle)
	acc := closureSubmit(t, env, leaderID, reqID, "房内裁决", "go test ./...", "feat/h5-decide", []string{"commit:ccccccc"})

	decisionData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: acc.AcceptanceID, Decision: shared.DecisionApproved, Note: "房内通过",
	})
	if _, err := env.app.BossSendMessage(ctx, acc.RoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: decisionData,
	}); err != nil {
		t.Fatalf("boss decide in acceptance room: %v", err)
	}

	cards := acceptanceResultCards(t, env, leaderRoomID)
	if len(cards) != 1 {
		t.Fatalf("acceptance result cards in leader room = %d, want 1", len(cards))
	}
	data := acceptanceResultData(t, cards[0])
	if data["decision"] != shared.DecisionApproved || data["acceptanceId"] != acc.AcceptanceID ||
		data["requirementId"] != reqID || data["note"] != "房内通过" {
		t.Fatalf("result card data = %#v", data)
	}
	if !strings.Contains(cards[0].Text, reqTitle) {
		t.Fatalf("result card text = %q, want requirement title", cards[0].Text)
	}
	if cards[0].Card == nil || cards[0].Card.Status != shared.CardApproved || cards[0].Card.Note != "房内通过" {
		t.Fatalf("result card projection = %+v", cards[0].Card)
	}
	if got := acceptanceResultCount(t, env); got != 1 {
		t.Fatalf("acceptance result cards after room decision = %d, want 1", got)
	}
}

func TestAcceptanceRoomRejectPostsBossResultCardInLeaderRoom(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 房内打回 leader")
	projectID := closureProject(t, env, leaderID, "H5 房内打回项目")
	reqTitle := "H5 房内打回需求"
	reqID := closureRequirement(t, env, leaderID, projectID, reqTitle)
	acc := closureSubmit(t, env, leaderID, reqID, "房内打回", "go test ./...", "feat/h5-reject", []string{"commit:ddddddd"})

	decisionData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: acc.AcceptanceID, Decision: shared.DecisionRejected, Note: "证据不足，请补测试",
	})
	if _, err := env.app.BossSendMessage(ctx, acc.RoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: decisionData,
	}); err != nil {
		t.Fatalf("boss reject in acceptance room: %v", err)
	}

	cards := acceptanceResultCards(t, env, leaderRoomID)
	if len(cards) != 1 {
		t.Fatalf("acceptance result cards in leader room = %d, want 1", len(cards))
	}
	data := acceptanceResultData(t, cards[0])
	if data["decision"] != shared.DecisionRejected || data["note"] != "证据不足，请补测试" ||
		data["acceptanceId"] != acc.AcceptanceID {
		t.Fatalf("result card data = %#v", data)
	}
	if cards[0].Card == nil || cards[0].Card.Status != shared.CardRejected || cards[0].Card.Note != "证据不足，请补测试" {
		t.Fatalf("result card projection = %+v", cards[0].Card)
	}
	if got := closureAcceptanceState(t, env, acc.AcceptanceID).Status; got != shared.AcceptanceRejected {
		t.Fatalf("acceptance status = %q, want rejected", got)
	}
	if n := approveNoticeCount(t, env, leaderID); n != 1 {
		t.Fatalf("acceptance.resolved notices = %d, want 1", n)
	}
}

func TestBossRejectAcceptanceClosedRoomPostsBossResultCard(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 关房打回 leader")
	projectID := closureProject(t, env, leaderID, "H5 关房打回项目")
	reqTitle := "H5 关房打回需求"
	reqID := closureRequirement(t, env, leaderID, projectID, reqTitle)
	acc := closureSubmit(t, env, leaderID, reqID, "关房打回", "go test ./...", "feat/h5-closed-reject", []string{"commit:eeeeeee"})
	if _, err := env.db.Exec(`UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`,
		shared.RoomClosed, "2026-12-19T00:00:00Z", acc.RoomID); err != nil {
		t.Fatalf("close room fixture: %v", err)
	}

	// Closed room: BossRejectAcceptance resolves the card directly
	// (resolveAcceptance) instead of posting a decision into a read-only room.
	if _, err := env.app.BossRejectAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceRejectInput{Reason: "房间关了也要给原因"}); err != nil {
		t.Fatalf("BossRejectAcceptance closed room: %v", err)
	}
	cards := acceptanceResultCards(t, env, leaderRoomID)
	if len(cards) != 1 {
		t.Fatalf("acceptance result cards in leader room = %d, want 1", len(cards))
	}
	data := acceptanceResultData(t, cards[0])
	if data["decision"] != shared.DecisionRejected || data["note"] != "房间关了也要给原因" {
		t.Fatalf("result card data = %#v", data)
	}
	if cards[0].Card == nil || cards[0].Card.Status != shared.CardRejected || cards[0].Card.Note != "房间关了也要给原因" {
		t.Fatalf("result card projection = %+v", cards[0].Card)
	}

	// Replay is idempotent: changed=false and no second card.
	replay, err := env.app.BossRejectAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceRejectInput{Reason: "房间关了也要给原因"})
	if err != nil || replay.Changed {
		t.Fatalf("reject replay = %+v err=%v", replay, err)
	}
	if got := acceptanceResultCount(t, env); got != 1 {
		t.Fatalf("acceptance result cards after replay = %d, want 1", got)
	}
}
