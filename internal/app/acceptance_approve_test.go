package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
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

// closureSeedLegacyRoom moves an acceptance card into a fresh legacy
// acceptance room (the pre-conversation layout) so the legacy room behavior
// stays covered after acceptance_submit started posting into the leader room.
func closureSeedLegacyRoom(t *testing.T, env *appEnv, leaderID string, acc closureSubmission) string {
	t.Helper()
	ctx := context.Background()
	now := nowString()
	roomID := id.New("room")
	room := shared.Room{ID: roomID, Kind: shared.RoomAcceptance, Title: "验收：legacy", Status: shared.RoomOpen, CreatedAt: now}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: roomID, AgentID: leaderID, Role: shared.RoleLeader, DisplayName: "legacy leader", JoinedAt: now},
	}
	if err := env.store.CreateRoom(ctx, room, members); err != nil {
		t.Fatalf("seed legacy acceptance room: %v", err)
	}
	if _, err := env.db.Exec(`UPDATE messages SET room_id = ?, seq = 1 WHERE id = ?`, roomID, acc.AcceptanceID); err != nil {
		t.Fatalf("move card to legacy room: %v", err)
	}
	if _, err := env.db.Exec(`UPDATE acceptances SET room_id = ? WHERE id = ?`, roomID, acc.AcceptanceID); err != nil {
		t.Fatalf("move acceptance to legacy room: %v", err)
	}
	return roomID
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
	if res.Room == nil || res.Room.Kind != shared.RoomLeader || res.Room.Status != shared.RoomOpen {
		t.Fatalf("approved room = %+v, want the open leader room", res.Room)
	}
	if res.Message != nil {
		t.Fatalf("direct approve should not write a decision message: %+v", res.Message)
	}

	// The leader room stays open; card projection approved (derived from acceptance row).
	if room := closureRoomState(t, env, acc.RoomID); room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
		t.Fatalf("room after approve = %+v, want the open leader room", room)
	}
	afterRoom, aerr := env.app.GetRoom(ctx, acc.RoomID)
	if aerr != nil {
		t.Fatalf("GetRoom after approve: %v", aerr)
	}
	if afterRoom.UnreadCount == 0 {
		t.Fatalf("leader room unreadCount after approve = %d, want > 0 (no decision message advances the Boss cursor)", afterRoom.UnreadCount)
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
	leaderID, _, leaderRoomID := env.createLeader("H4 孤儿 leader")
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
	if n := bossDecisionMessagesInRoom(t, env, leaderRoomID); n != 0 {
		t.Fatalf("missing leader got %d Boss decision messages", n)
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

	// Legacy acceptance room already closed: approval still succeeds and
	// returns the closed room.
	reqClosed := closureRequirement(t, env, leaderID, projectID, "H4 已关房需求")
	accClosed := closureSubmit(t, env, leaderID, reqClosed, "房间已关", "go test ./...", "feat/h4-closed", []string{"commit:ccccccc"})
	legacyRoom := closureSeedLegacyRoom(t, env, leaderID, accClosed)
	if _, err := env.db.Exec(`UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`,
		shared.RoomClosed, "2026-12-19T00:00:00Z", legacyRoom); err != nil {
		t.Fatalf("close room fixture: %v", err)
	}
	if beforeClosed, gerr := env.app.GetRoom(ctx, legacyRoom); gerr != nil || beforeClosed.UnreadCount == 0 {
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
	if afterClosed, gerr := env.app.GetRoom(ctx, legacyRoom); gerr != nil || afterClosed.UnreadCount != 0 {
		t.Fatalf("closed acceptance room unreadCount after approve = %+v err=%v, want 0", afterClosed, gerr)
	}

	// Rejected card: approve conflicts and leaves the state alone.
	reqRej := closureRequirement(t, env, leaderID, projectID, "H4 已打回需求")
	accRej := closureSubmit(t, env, leaderID, reqRej, "已打回", "go test ./...", "feat/h4-rej", []string{"commit:ddddddd"})
	if _, err := env.app.BossRejectAcceptance(ctx, accRej.AcceptanceID, shared.AcceptanceRejectInput{Reason: "返工"}); err != nil {
		t.Fatalf("BossRejectAcceptance: %v", err)
	}
	// No decision message advances the Boss cursor: the leader room stays
	// unread until the Boss reads the updated card.
	if roomAfterReject, gerr := env.app.GetRoom(ctx, accRej.RoomID); gerr != nil || roomAfterReject.UnreadCount == 0 {
		t.Fatalf("leader room unreadCount after reject = %+v err=%v, want > 0", roomAfterReject, gerr)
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
	// Withdraw posts no decision message, so the leader room stays unread for
	// the Boss (the card is still there to read; only the acceptance is resolved).
	if roomAfterWd, gerr := env.app.GetRoom(ctx, accWd.RoomID); gerr != nil || roomAfterWd.UnreadCount == 0 {
		t.Fatalf("leader room unreadCount after withdraw = %+v err=%v, want > 0", roomAfterWd, gerr)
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
	// Supersede posts no message into the leader room: the card stays unread
	// until the Boss actually opens the conversation.
	if got := unread("supersede after", accSuper.RoomID); got == 0 {
		t.Fatalf("leader room unreadCount after supersede = %d, want > 0", got)
	}

	// Closed legacy acceptance room: the closed-room reject fallback
	// (resolveAcceptance) marks that room read.
	reqClosed := closureRequirement(t, env, leaderID, projectID, "H4 关房打回清未读")
	accClosed := closureSubmit(t, env, leaderID, reqClosed, "房间已关闭后打回", "go test ./...", "feat/h4-unread-close", []string{"commit:ggggggg"})
	legacyClosed := closureSeedLegacyRoom(t, env, leaderID, accClosed)
	if _, err := env.db.Exec(`UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`,
		shared.RoomClosed, "2026-12-19T00:00:00Z", legacyClosed); err != nil {
		t.Fatalf("close room fixture: %v", err)
	}
	if got := unread("closed-room reject before", legacyClosed); got == 0 {
		t.Fatalf("closed-room reject unreadCount before outcome = 0, want > 0")
	}
	if _, err := env.app.BossRejectAcceptance(ctx, accClosed.AcceptanceID, shared.AcceptanceRejectInput{Reason: "需返工"}); err != nil {
		t.Fatalf("BossRejectAcceptance closed room: %v", err)
	}
	if got := unread("closed-room reject after", legacyClosed); got != 0 {
		t.Fatalf("closed acceptance room unreadCount after closed-room reject = %d, want 0", got)
	}

	// Secretary relaying a decision: only the secretary's cursor advances, so
	// the Boss's unread count in the leader room stays until the Boss reads it.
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
	if got := unread("secretary decision after", accSec.RoomID); got == 0 {
		t.Fatalf("leader room unreadCount after secretary decision = %d, want > 0", got)
	}

	// Manual read-only close of an open legacy acceptance room with no
	// submitted card (legacy drift fixture: card already resolved, room open).
	reqManual := closureRequirement(t, env, leaderID, projectID, "H4 只读关房清未读")
	accManual := closureSubmit(t, env, leaderID, reqManual, "只读关房", "go test ./...", "feat/h4-unread-manual", []string{"commit:iiiiiii"})
	legacyManual := closureSeedLegacyRoom(t, env, leaderID, accManual)
	if _, err := env.db.Exec(`UPDATE acceptances SET status = ? WHERE id = ?`, shared.AcceptanceRejected, accManual.AcceptanceID); err != nil {
		t.Fatalf("manual-close fixture: %v", err)
	}
	if got := unread("manual close before", legacyManual); got == 0 {
		t.Fatalf("manual-close room unreadCount before close = 0, want > 0")
	}
	if _, err := env.app.CloseRoom(ctx, legacyManual); err != nil {
		t.Fatalf("CloseRoom read-only acceptance: %v", err)
	}
	if got := unread("manual close after", legacyManual); got != 0 {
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
			if room := closureRoomState(t, env, acc.RoomID); room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
				t.Fatalf("leader room after refused approve = %+v, want open", room)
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

// ----- H5: conversation-first acceptance (one updatable card) -----

// acceptanceMessagesInRoom returns the acceptance cards in the room.
func acceptanceMessagesInRoom(t *testing.T, env *appEnv, roomID string) []shared.Message {
	t.Helper()
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 100)
	if err != nil {
		t.Fatalf("ListMessagesPage(%s): %v", roomID, err)
	}
	out := []shared.Message{}
	for _, m := range page.Messages {
		if m.Kind == shared.MessageAcceptance {
			out = append(out, m)
		}
	}
	return out
}

// bossDecisionMessagesInRoom counts the standalone Boss decision lines in a
// room: acceptance decisions must update the card instead of posting one.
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

func acceptanceMessageByID(t *testing.T, env *appEnv, roomID, messageID string) shared.Message {
	t.Helper()
	for _, m := range acceptanceMessagesInRoom(t, env, roomID) {
		if m.ID == messageID {
			return m
		}
	}
	t.Fatalf("acceptance message %s not found in room %s", messageID, roomID)
	return shared.Message{}
}

func messageDataMap(t *testing.T, m shared.Message) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal(m.Data, &data); err != nil {
		t.Fatalf("decode message data %s: %v", m.Data, err)
	}
	return data
}

func TestBossApproveAcceptanceUpdatesCardInLeaderRoom(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 通过 leader")
	projectID := closureProject(t, env, leaderID, "H5 通过项目")
	reqTitle := "H5 通过需求"
	reqID := closureRequirement(t, env, leaderID, projectID, reqTitle)
	acc := closureSubmit(t, env, leaderID, reqID, "完成通过", "go test ./...", "feat/h5-card", []string{"commit:aaaaaaa"})
	if acc.RoomID != leaderRoomID {
		t.Fatalf("acceptance room = %s, want leader room %s", acc.RoomID, leaderRoomID)
	}

	before := env.app.Bus().LastID()
	res, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "验收通过，辛苦"})
	if err != nil || !res.Changed {
		t.Fatalf("BossApproveAcceptance: res=%+v err=%v", res, err)
	}

	// Same card, updated in place: one acceptance message, no decision line.
	cards := acceptanceMessagesInRoom(t, env, leaderRoomID)
	if len(cards) != 1 || cards[0].ID != acc.AcceptanceID {
		t.Fatalf("acceptance cards in leader room = %+v, want only the original %s", cards, acc.AcceptanceID)
	}
	card := cards[0]
	data := messageDataMap(t, card)
	if data["decision"] != shared.DecisionApproved || data["note"] != "验收通过，辛苦" ||
		data["decidedBy"] != shared.BossMemberID || data["decidedAt"] == nil {
		t.Fatalf("updated card data = %#v", data)
	}
	if card.Card == nil || card.Card.Kind != shared.CardAcceptance || card.Card.Status != shared.CardApproved ||
		card.Card.Note != "验收通过，辛苦" || card.Card.RequirementID != reqID {
		t.Fatalf("approved card projection = %+v", card.Card)
	}
	if n := bossDecisionMessagesInRoom(t, env, leaderRoomID); n != 0 {
		t.Fatalf("Boss decision lines in leader room = %d, want 0", n)
	}

	// SSE: message.updated for the same card (no decision message.created).
	replay, _, cancel := env.app.Bus().Subscribe(before, 512)
	cancel()
	sawCardUpdate := false
	for _, ev := range replay {
		switch ev.Type {
		case "message.updated":
			var payload struct {
				RoomID  string `json:"roomId"`
				Message struct {
					ID string `json:"id"`
				} `json:"message"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				t.Fatalf("decode message.updated: %v", err)
			}
			if payload.RoomID == leaderRoomID && payload.Message.ID == acc.AcceptanceID {
				sawCardUpdate = true
			}
		case "message.created":
			var payload struct {
				Message struct {
					Kind string `json:"kind"`
				} `json:"message"`
			}
			_ = json.Unmarshal(ev.Data, &payload)
			if payload.Message.Kind == shared.MessageDecision {
				t.Fatalf("acceptance approval published a decision message.created")
			}
		}
	}
	if !sawCardUpdate {
		t.Fatalf("approval did not publish message.updated for card %s", acc.AcceptanceID)
	}

	// The original leader-inbox notice is kept.
	if n := approveNoticeCount(t, env, leaderID); n != 1 {
		t.Fatalf("acceptance.resolved notices = %d, want 1", n)
	}

	// Replay is idempotent: card data unchanged, no second card.
	replayRes, rerr := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{})
	if rerr != nil || replayRes.Changed {
		t.Fatalf("approve replay = %+v err=%v", replayRes, rerr)
	}
	if got := len(acceptanceMessagesInRoom(t, env, leaderRoomID)); got != 1 {
		t.Fatalf("acceptance cards after replay = %d, want 1", got)
	}
	if got := messageDataMap(t, acceptanceMessageByID(t, env, leaderRoomID, acc.AcceptanceID))["decidedAt"]; got != data["decidedAt"] {
		t.Fatalf("replay rewrote card decidedAt %v -> %v", data["decidedAt"], got)
	}
}

func TestAcceptanceRoomDecisionUpdatesCard(t *testing.T) {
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
		t.Fatalf("boss decide in leader room: %v", err)
	}

	// The leader room is not an acceptance room: it must stay open.
	if room := closureRoomState(t, env, leaderRoomID); room.Status != shared.RoomOpen {
		t.Fatalf("leader room after decision = %+v, want open", room)
	}
	card := acceptanceMessageByID(t, env, leaderRoomID, acc.AcceptanceID)
	if card.Card == nil || card.Card.Status != shared.CardApproved || card.Card.Note != "房内通过" {
		t.Fatalf("approved card projection = %+v", card.Card)
	}
	if data := messageDataMap(t, card); data["decision"] != shared.DecisionApproved || data["note"] != "房内通过" {
		t.Fatalf("approved card data = %#v", data)
	}
	if n := bossDecisionMessagesInRoom(t, env, leaderRoomID); n != 0 {
		t.Fatalf("Boss decision lines after in-room approval = %d, want 0", n)
	}
}

func TestAcceptanceRoomRejectUpdatesCard(t *testing.T) {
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
		t.Fatalf("boss reject in leader room: %v", err)
	}

	if room := closureRoomState(t, env, leaderRoomID); room.Status != shared.RoomOpen {
		t.Fatalf("leader room after reject = %+v, want open", room)
	}
	card := acceptanceMessageByID(t, env, leaderRoomID, acc.AcceptanceID)
	if card.Card == nil || card.Card.Status != shared.CardRejected || card.Card.Note != "证据不足，请补测试" {
		t.Fatalf("rejected card projection = %+v", card.Card)
	}
	if data := messageDataMap(t, card); data["decision"] != shared.DecisionRejected || data["note"] != "证据不足，请补测试" {
		t.Fatalf("rejected card data = %#v", data)
	}
	if got := closureAcceptanceState(t, env, acc.AcceptanceID).Status; got != shared.AcceptanceRejected {
		t.Fatalf("acceptance status = %q, want rejected", got)
	}
	if n := approveNoticeCount(t, env, leaderID); n != 1 {
		t.Fatalf("acceptance.resolved notices = %d, want 1", n)
	}
	if n := bossDecisionMessagesInRoom(t, env, leaderRoomID); n != 0 {
		t.Fatalf("Boss decision lines after in-room reject = %d, want 0", n)
	}
}

func TestBossRejectAcceptanceClosedRoomUpdatesCard(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("H5 关房打回 leader")
	projectID := closureProject(t, env, leaderID, "H5 关房打回项目")
	reqTitle := "H5 关房打回需求"
	reqID := closureRequirement(t, env, leaderID, projectID, reqTitle)
	acc := closureSubmit(t, env, leaderID, reqID, "关房打回", "go test ./...", "feat/h5-closed-reject", []string{"commit:eeeeeee"})
	legacyRoom := closureSeedLegacyRoom(t, env, leaderID, acc)
	if _, err := env.db.Exec(`UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`,
		shared.RoomClosed, "2026-12-19T00:00:00Z", legacyRoom); err != nil {
		t.Fatalf("close room fixture: %v", err)
	}

	// Closed legacy room: BossRejectAcceptance resolves the card directly
	// (resolveAcceptance) and still writes the reason on the card.
	if _, err := env.app.BossRejectAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceRejectInput{Reason: "房间关了也要给原因"}); err != nil {
		t.Fatalf("BossRejectAcceptance closed room: %v", err)
	}
	card := acceptanceMessageByID(t, env, legacyRoom, acc.AcceptanceID)
	if card.Card == nil || card.Card.Status != shared.CardRejected || card.Card.Note != "房间关了也要给原因" {
		t.Fatalf("rejected card projection = %+v", card.Card)
	}
	if data := messageDataMap(t, card); data["decision"] != shared.DecisionRejected || data["note"] != "房间关了也要给原因" {
		t.Fatalf("rejected card data = %#v", data)
	}

	// Replay is idempotent: no rewrite.
	replay, err := env.app.BossRejectAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceRejectInput{Reason: "房间关了也要给原因"})
	if err != nil || replay.Changed {
		t.Fatalf("reject replay = %+v err=%v", replay, err)
	}
	if got := messageDataMap(t, acceptanceMessageByID(t, env, legacyRoom, acc.AcceptanceID))["decidedAt"]; got != messageDataMap(t, card)["decidedAt"] {
		t.Fatalf("replay rewrote card decidedAt")
	}
}

func TestBossApproveAcceptanceCardFailureDoesNotBlockApproval(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 发卡失败 leader")
	projectID := closureProject(t, env, leaderID, "H5 发卡失败项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "H5 发卡失败需求")
	acc := closureSubmit(t, env, leaderID, reqID, "发卡失败", "go test ./...", "feat/h5-fail", []string{"commit:bbbbbbb"})

	// Inject a real update failure for the card at the DB boundary: the card
	// write must stay best-effort after the acceptance transaction.
	if _, err := env.db.Exec(`CREATE TRIGGER h5_fail_acceptance_card_update BEFORE UPDATE ON messages
		WHEN OLD.kind = 'acceptance' AND NEW.data != OLD.data
		BEGIN SELECT RAISE(ABORT, 'injected acceptance card update failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	res, err := env.app.BossApproveAcceptance(ctx, acc.AcceptanceID, shared.AcceptanceApproveInput{Note: "仍然通过"})
	if err != nil || !res.Changed || res.Acceptance.Status != shared.AcceptanceAccepted {
		t.Fatalf("approve with failing card update = %+v err=%v, want committed acceptance", res, err)
	}
	if got := closureAcceptanceState(t, env, acc.AcceptanceID).Status; got != shared.AcceptanceAccepted {
		t.Fatalf("acceptance status = %q, want accepted", got)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementAccepted {
		t.Fatalf("requirement status = %q, want accepted", req.Status)
	}
	card := acceptanceMessageByID(t, env, leaderRoomID, acc.AcceptanceID)
	if card.Card == nil || card.Card.Status != shared.CardApproved || card.Card.Note != "" {
		t.Fatalf("card projection after injected failure = %+v, want approved without note", card.Card)
	}
	if data := messageDataMap(t, card); data["decision"] != nil || data["note"] != nil {
		t.Fatalf("card data after injected failure = %#v, want no decision", data)
	}
}

func TestAcceptanceResubmitUpdatesSameCard(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoomID := env.createLeader("H5 重提交 leader")
	projectID := closureProject(t, env, leaderID, "H5 重提交项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "H5 重提交需求")
	first := closureSubmit(t, env, leaderID, reqID, "第一版", "go test ./...", "feat/h5-resubmit", []string{"commit:1111111"})

	// Same requirement set: the pending card is updated (content/round), not
	// duplicated.
	secondOut, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": reqID,
		"summary":       "第二版补证据",
		"howVerified":   "go test ./... && make check",
		"evidence":      []string{"commit:2222222", "cmd:make check"},
		"branch":        "feat/h5-resubmit",
	})
	if toolErr != nil {
		t.Fatalf("second acceptance_submit: %v", toolErr)
	}
	second := secondOut.(map[string]any)
	if second["acceptanceId"] != first.AcceptanceID {
		t.Fatalf("second submit acceptanceId = %v, want the same updatable card %s", second["acceptanceId"], first.AcceptanceID)
	}
	if got := second["round"].(float64); got != 2 {
		t.Fatalf("second submit round = %v, want 2", got)
	}
	cards := acceptanceMessagesInRoom(t, env, leaderRoomID)
	if len(cards) != 1 {
		t.Fatalf("acceptance cards after resubmit = %d, want 1", len(cards))
	}
	data := messageDataMap(t, cards[0])
	if data["summary"] != "第二版补证据" || data["round"] != float64(2) || data["howVerified"] != "go test ./... && make check" {
		t.Fatalf("updated card data = %#v", data)
	}
	if ev, _ := data["evidence"].([]any); len(ev) != 2 {
		t.Fatalf("updated card evidence = %#v", data["evidence"])
	}
	acc := closureAcceptanceState(t, env, first.AcceptanceID)
	if acc.Round != 2 || acc.Summary != "第二版补证据" {
		t.Fatalf("updated acceptance row = %+v", acc)
	}
	if req := closureRequirementState(t, env, reqID); req.AcceptanceRound != 2 {
		t.Fatalf("requirement round after resubmit = %+v, want 2", req)
	}
	if audits := closureAuditsByAction(t, env, first.AcceptanceID, "acceptance.submit"); len(audits) != 2 {
		t.Fatalf("submit audits = %d, want 2", len(audits))
	}
}

// A rejected card is reused for the next submission: same message/acceptance id
// comes back as a fresh round (round+1, new content/evidence, no decision note),
// the requirement returns to accepting, and the Boss can approve on that same
// card. The old reject audit is kept next to the new submit audit.
func TestAcceptanceResubmitAfterRejectReusesCard(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("H5 打回重提 leader")
	projectID := closureProject(t, env, leaderID, "H5 打回重提项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "H5 打回重提需求")
	first := closureSubmit(t, env, leaderID, reqID, "第一版", "go test ./...", "feat/h5-reuse", []string{"commit:1111111"})

	reason := "证据不足：补多需求测试"
	if _, err := env.app.BossRejectAcceptance(ctx, first.AcceptanceID, shared.AcceptanceRejectInput{Reason: reason}); err != nil {
		t.Fatalf("reject first card: %v", err)
	}
	if got := closureAcceptanceState(t, env, first.AcceptanceID).Status; got != shared.AcceptanceRejected {
		t.Fatalf("acceptance after reject = %q", got)
	}
	if got := closureCardStatus(t, env, leaderRoomID, first.AcceptanceID); got != shared.CardRejected {
		t.Fatalf("card after reject = %q", got)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementOpen {
		t.Fatalf("requirement after reject = %+v, want open", req)
	}

	second := closureSubmit(t, env, leaderID, reqID, "第二版补证据", "go test ./... && make check", "feat/h5-reuse", []string{"commit:2222222", "cmd:make check"})
	if second.AcceptanceID != first.AcceptanceID || second.MessageID != first.MessageID {
		t.Fatalf("resubmit after reject = %+v, want the rejected card %s reused", second, first.AcceptanceID)
	}
	if second.Round != 2 {
		t.Fatalf("resubmit round = %d, want 2", second.Round)
	}
	cards := acceptanceMessagesInRoom(t, env, leaderRoomID)
	if len(cards) != 1 {
		t.Fatalf("acceptance cards after resubmit = %d, want 1 (no new card)", len(cards))
	}
	data := messageDataMap(t, cards[0])
	if data["summary"] != "第二版补证据" || data["round"] != float64(2) ||
		data["howVerified"] != "go test ./... && make check" || data["branch"] != "feat/h5-reuse" {
		t.Fatalf("reused card data = %#v", data)
	}
	if ev, _ := data["evidence"].([]any); len(ev) != 2 {
		t.Fatalf("reused card evidence = %#v", data["evidence"])
	}
	for _, stale := range []string{"decision", "note", "decidedAt", "decidedBy"} {
		if v, ok := data[stale]; ok && v != nil {
			t.Fatalf("reused card kept previous-round %q = %v", stale, v)
		}
	}
	acc := closureAcceptanceState(t, env, first.AcceptanceID)
	if acc.Status != shared.AcceptanceSubmitted || acc.ResolvedAt != "" || acc.Round != 2 || acc.Summary != "第二版补证据" {
		t.Fatalf("reused acceptance row = %+v", acc)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementAccepting || req.AcceptanceRound != 2 {
		t.Fatalf("requirement after resubmit = %+v, want accepting round 2", req)
	}
	if got := closureCardStatus(t, env, leaderRoomID, first.AcceptanceID); got != shared.CardPending {
		t.Fatalf("reused card projection = %q, want pending", got)
	}

	// The old reject audit is preserved and the new submit is marked as a reuse.
	decisions := closureAuditsByAction(t, env, first.AcceptanceID, "decision")
	if len(decisions) != 1 || closureDetail(t, decisions[0])["reason"] != reason {
		t.Fatalf("reject audits after resubmit = %+v", decisions)
	}
	submits := closureAuditsByAction(t, env, first.AcceptanceID, "acceptance.submit")
	if len(submits) != 2 {
		t.Fatalf("submit audits after resubmit = %d, want 2", len(submits))
	}
	reuseDetail := closureDetail(t, submits[0])
	if reuseDetail["reusedRejected"] != true || reuseDetail["updated"] != true || reuseDetail["round"] != float64(2) {
		t.Fatalf("reuse submit audit detail = %#v", reuseDetail)
	}
	if oldDetail := closureDetail(t, submits[1]); oldDetail["reusedRejected"] != nil {
		t.Fatalf("first submit audit marked as reuse: %#v", oldDetail)
	}

	// Boss approves on the same card: it resolves normally.
	decisionData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: first.AcceptanceID, Decision: shared.DecisionApproved, Note: "第二轮通过",
	})
	if _, err := env.app.BossSendMessage(ctx, leaderRoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: decisionData,
	}); err != nil {
		t.Fatalf("approve reused card: %v", err)
	}
	if got := closureAcceptanceState(t, env, first.AcceptanceID).Status; got != shared.AcceptanceAccepted {
		t.Fatalf("acceptance after second approve = %q, want accepted", got)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementAccepted {
		t.Fatalf("requirement after second approve = %+v", req)
	}
	card := acceptanceMessageByID(t, env, leaderRoomID, first.AcceptanceID)
	if card.Card == nil || card.Card.Status != shared.CardApproved || card.Card.Note != "第二轮通过" || card.Card.Round != 2 {
		t.Fatalf("approved reused card = %+v", card.Card)
	}
}

// Reuse is limited to submitted/rejected cards in the same leader room with the
// same requirement set: withdrawn/accepted/superseded cards and other rooms
// never get rewritten.
func TestAcceptanceResubmitReuseGuards(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderA, _, roomA := env.createLeader("H5 复用边界 A")
	leaderB, _, roomB := env.createLeader("H5 复用边界 B")
	projectID := closureProject(t, env, leaderA, "H5 复用边界项目")

	// Withdrawn is not reused.
	reqW := closureRequirement(t, env, leaderA, projectID, "边界-已撤回")
	cardW := closureSubmit(t, env, leaderA, reqW, "撤回前", "go test ./...", "feat/guard", []string{"PR #61"})
	if _, err := env.callTool(leaderA, "acceptance_withdraw", map[string]any{"acceptanceId": cardW.AcceptanceID}); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	nextW := closureSubmit(t, env, leaderA, reqW, "撤回后重提", "go test ./...", "feat/guard", []string{"PR #61"})
	if nextW.AcceptanceID == cardW.AcceptanceID {
		t.Fatalf("withdrawn card was reused: %+v", nextW)
	}
	if got := closureAcceptanceState(t, env, cardW.AcceptanceID).Status; got != shared.AcceptanceWithdrawn {
		t.Fatalf("withdrawn card changed to %q", got)
	}

	// Accepted is not reused; the terminal requirement refuses the submit and
	// leaves the accepted card untouched.
	reqA := closureRequirement(t, env, leaderA, projectID, "边界-已通过")
	cardA := closureSubmit(t, env, leaderA, reqA, "通过卡", "go test ./...", "feat/guard", []string{"PR #62"})
	if _, err := env.app.BossApproveAcceptance(ctx, cardA.AcceptanceID, shared.AcceptanceApproveInput{}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	beforeA := messageDataMap(t, acceptanceMessageByID(t, env, roomA, cardA.AcceptanceID))
	if _, err := env.callTool(leaderA, "acceptance_submit", map[string]any{"requirementId": reqA, "summary": "不该新建"}); err == nil {
		t.Fatalf("submit on accepted requirement succeeded")
	}
	afterA := messageDataMap(t, acceptanceMessageByID(t, env, roomA, cardA.AcceptanceID))
	if afterA["round"] != beforeA["round"] || afterA["summary"] != beforeA["summary"] {
		t.Fatalf("accepted card was rewritten: before=%#v after=%#v", beforeA, afterA)
	}
	if got := closureAcceptanceState(t, env, cardA.AcceptanceID).Status; got != shared.AcceptanceAccepted {
		t.Fatalf("accepted card status = %q", got)
	}

	// Superseded is not reused (the cancelled requirement refuses the submit).
	reqS := closureRequirement(t, env, leaderA, projectID, "边界-已替代")
	cardS := closureSubmit(t, env, leaderA, reqS, "替代前", "go test ./...", "feat/guard", []string{"PR #63"})
	if _, err := env.app.BossSupersedeAcceptance(ctx, cardS.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "不再验收"}); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	if _, err := env.callTool(leaderA, "acceptance_submit", map[string]any{"requirementId": reqS, "summary": "不该新建"}); err == nil {
		t.Fatalf("submit on superseded requirement succeeded")
	}
	if got := closureAcceptanceState(t, env, cardS.AcceptanceID).Status; got != shared.AcceptanceSuperseded {
		t.Fatalf("superseded card status = %q", got)
	}

	// A different requirement set is a new card; the rejected one stays as is.
	reqSet := closureRequirement(t, env, leaderA, projectID, "边界-需求集不同")
	peer := closureRequirement(t, env, leaderA, projectID, "边界-需求集同伴")
	cardSet := closureSubmit(t, env, leaderA, reqSet, "单需求", "go test ./...", "feat/guard", []string{"PR #64"})
	if _, err := env.app.BossRejectAcceptance(ctx, cardSet.AcceptanceID, shared.AcceptanceRejectInput{Reason: "再来"}); err != nil {
		t.Fatalf("reject set card: %v", err)
	}
	cardSetPeer := closureSubmitPeer(t, env, leaderA, reqSet, peer, "双需求")
	if cardSetPeer.AcceptanceID == cardSet.AcceptanceID {
		t.Fatalf("different requirement set reused the card: %+v", cardSetPeer)
	}
	if got := closureAcceptanceState(t, env, cardSet.AcceptanceID).Status; got != shared.AcceptanceRejected {
		t.Fatalf("rejected card changed by different-set submit: %q", got)
	}

	// Another leader/room does not reuse it either.
	reqRoom := closureRequirement(t, env, leaderA, projectID, "边界-房间不同")
	cardRoomA := closureSubmit(t, env, leaderA, reqRoom, "A 的卡", "go test ./...", "feat/guard", []string{"PR #65"})
	if _, err := env.app.BossRejectAcceptance(ctx, cardRoomA.AcceptanceID, shared.AcceptanceRejectInput{Reason: "换人重提"}); err != nil {
		t.Fatalf("reject room card: %v", err)
	}
	if _, err := env.callTool(leaderA, "requirement_owner", map[string]any{"requirementId": reqRoom, "action": "release"}); err != nil {
		t.Fatalf("release owner: %v", err)
	}
	cardRoomB := closureSubmit(t, env, leaderB, reqRoom, "B 的卡", "go test ./...", "feat/guard", []string{"PR #65"})
	if cardRoomB.AcceptanceID == cardRoomA.AcceptanceID || cardRoomB.RoomID == roomA || cardRoomB.RoomID != roomB {
		t.Fatalf("other room reused the card: A=%+v B=%+v", cardRoomA, cardRoomB)
	}
	if got := closureAcceptanceState(t, env, cardRoomA.AcceptanceID).Status; got != shared.AcceptanceRejected {
		t.Fatalf("rejected card changed by other-room submit: %q", got)
	}
}
