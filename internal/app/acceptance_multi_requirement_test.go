package app

import (
	"context"
	"encoding/json"
	"testing"

	"agent-groups/internal/domain/shared"
)

// H6/n:1 (req_20261221T070639_b9538eaf): one acceptance card links several
// requirements. requirementIds is the ordered link list, requirementId stays
// the primary/first one for compatibility, and every linked requirement follows
// the same outcome (accepted/closed or back to continue).

func multiAcceptanceSubmit(t *testing.T, env *appEnv, leaderID string, args map[string]any) map[string]any {
	t.Helper()
	out, toolErr := env.callTool(leaderID, "acceptance_submit", args)
	if toolErr != nil {
		t.Fatalf("acceptance_submit(%v): %v", args, toolErr)
	}
	return out.(map[string]any)
}

func multiRequirementIDs(t *testing.T, value any) []string {
	t.Helper()
	raw, ok := value.([]any)
	if !ok {
		t.Fatalf("value = %#v, want JSON array", value)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		out = append(out, item.(string))
	}
	return out
}

func TestAcceptanceSubmitMultiRequirementCard(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("n:1 提交 leader")
	projectID := closureProject(t, env, leaderID, "n:1 提交项目")
	req1 := closureRequirement(t, env, leaderID, projectID, "需求一")
	req2 := closureRequirement(t, env, leaderID, projectID, "需求二")

	out := multiAcceptanceSubmit(t, env, leaderID, map[string]any{
		"requirementIds": []string{req1, req2},
		"summary":        "两个需求一起验收",
		"howVerified":    "go test ./...",
		"evidence":       []string{"commit:abc123"},
		"branch":         "feat/n1",
	})
	cardID := out["acceptanceId"].(string)
	if out["roomId"] != leaderRoomID {
		t.Fatalf("card room = %v, want leader room %s", out["roomId"], leaderRoomID)
	}
	if out["requirementId"] != req1 {
		t.Fatalf("primary requirementId = %v, want %s", out["requirementId"], req1)
	}
	if ids := multiRequirementIDs(t, out["requirementIds"]); len(ids) != 2 || ids[0] != req1 || ids[1] != req2 {
		t.Fatalf("response requirementIds = %v, want [%s %s]", ids, req1, req2)
	}

	// Acceptance row: primary stays requirement_id, the full list is persisted.
	acc := closureAcceptanceState(t, env, cardID)
	if acc.RequirementID != req1 {
		t.Fatalf("acceptance primary = %q, want %q", acc.RequirementID, req1)
	}
	if ids := acc.AllRequirementIDs(); len(ids) != 2 || ids[0] != req1 || ids[1] != req2 {
		t.Fatalf("acceptance links = %v, want [%s %s]", ids, req1, req2)
	}

	// Card in the leader room carries every linked requirement.
	card := acceptanceMessageByID(t, env, leaderRoomID, cardID)
	if card.Card == nil || card.Card.Kind != shared.CardAcceptance || card.Card.Status != shared.CardPending {
		t.Fatalf("card projection = %+v", card.Card)
	}
	if ids := card.Card.RequirementIDs; len(ids) != 2 || ids[0] != req1 || ids[1] != req2 {
		t.Fatalf("card requirementIds = %v, want both", ids)
	}

	// Every linked requirement is accepting in the same round.
	for _, rid := range []string{req1, req2} {
		req := closureRequirementState(t, env, rid)
		if req.Status != shared.RequirementAccepting || req.AcceptanceRound != 1 {
			t.Fatalf("requirement %s after multi submit = %+v, want accepting round 1", rid, req)
		}
	}

	// /acceptances inbox exposes the same n:1 links and filters by any of them.
	list, err := env.app.BossAcceptanceList(ctx, "submitted", "")
	if err != nil {
		t.Fatalf("BossAcceptanceList: %v", err)
	}
	item := closureItemByID(t, list, cardID)
	if len(item.RequirementIDs) != 2 || len(item.RequirementTitles) != 2 {
		t.Fatalf("queue item = %+v, want both requirement ids/titles", item)
	}
	filtered, err := env.app.BossAcceptanceList(ctx, "submitted", req2)
	if err != nil {
		t.Fatalf("BossAcceptanceList(%s): %v", req2, err)
	}
	foundSecondary := false
	for _, entry := range filtered.Acceptances {
		if entry.ID == cardID {
			foundSecondary = true
		}
	}
	if !foundSecondary {
		t.Fatalf("secondary requirement filter did not return the shared card: %+v", filtered.Acceptances)
	}
}

func TestAcceptanceApproveMultiRequirementConvergesAll(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("n:1 通过 leader")
	projectID := closureProject(t, env, leaderID, "n:1 通过项目")
	req1 := closureRequirement(t, env, leaderID, projectID, "通过需求一")
	req2 := closureRequirement(t, env, leaderID, projectID, "通过需求二")

	taskIDs := map[string]string{}
	for _, rid := range []string{req1, req2} {
		out, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": rid, "title": "实现 " + rid})
		if toolErr != nil {
			t.Fatalf("task_create %s: %v", rid, toolErr)
		}
		taskIDs[rid] = truthMap(t, out)["id"].(string)
	}

	out := multiAcceptanceSubmit(t, env, leaderID, map[string]any{
		"requirementIds": []string{req1, req2},
		"summary":        "一起通过",
	})
	cardID := out["acceptanceId"].(string)

	res, err := env.app.BossApproveAcceptance(ctx, cardID, shared.AcceptanceApproveInput{Note: "两个都通过"})
	if err != nil || !res.Changed {
		t.Fatalf("BossApproveAcceptance multi = %+v err=%v", res, err)
	}
	for _, rid := range []string{req1, req2} {
		req := closureRequirementState(t, env, rid)
		if req.Status != shared.RequirementAccepted || req.ClosedAt == "" {
			t.Fatalf("requirement %s after multi approve = %+v, want accepted/closed", rid, req)
		}
		task, found, terr := env.store.GetTask(ctx, taskIDs[rid])
		if terr != nil || !found || task.Status != shared.TaskDone {
			t.Fatalf("task %s after multi approve = %+v found=%v err=%v, want done", taskIDs[rid], task, found, terr)
		}
	}
	card := acceptanceMessageByID(t, env, leaderRoomID, cardID)
	if card.Card == nil || card.Card.Status != shared.CardApproved || card.Card.Note != "两个都通过" {
		t.Fatalf("approved card projection = %+v", card.Card)
	}

	// Replay is idempotent: one card, one decision record.
	replay, err := env.app.BossApproveAcceptance(ctx, cardID, shared.AcceptanceApproveInput{})
	if err != nil || replay.Changed {
		t.Fatalf("multi approve replay = %+v err=%v", replay, err)
	}
	if got := bossDecisionMessagesInRoom(t, env, leaderRoomID); got != 0 {
		t.Fatalf("Boss decision lines after multi approve = %d, want 0", got)
	}
	if got := len(acceptanceMessagesInRoom(t, env, leaderRoomID)); got != 1 {
		t.Fatalf("acceptance cards after multi approve = %d, want 1", got)
	}
}

func TestAcceptanceRejectMultiRequirementReopensAll(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("n:1 打回 leader")
	projectID := closureProject(t, env, leaderID, "n:1 打回项目")
	req1 := closureRequirement(t, env, leaderID, projectID, "打回需求一")
	req2 := closureRequirement(t, env, leaderID, projectID, "打回需求二")

	out := multiAcceptanceSubmit(t, env, leaderID, map[string]any{
		"requirementIds": []string{req1, req2},
		"summary":        "一起打回",
	})
	cardID := out["acceptanceId"].(string)

	decisionData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: cardID, Decision: shared.DecisionRejected, Note: "两个都需返工",
	})
	if _, err := env.app.BossSendMessage(ctx, leaderRoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: decisionData,
	}); err != nil {
		t.Fatalf("boss reject multi: %v", err)
	}
	for _, rid := range []string{req1, req2} {
		req := closureRequirementState(t, env, rid)
		if req.Status != shared.RequirementOpen || req.ClosedAt != "" {
			t.Fatalf("requirement %s after multi reject = %+v, want open", rid, req)
		}
	}
	card := acceptanceMessageByID(t, env, leaderRoomID, cardID)
	if card.Card == nil || card.Card.Status != shared.CardRejected || card.Card.Note != "两个都需返工" {
		t.Fatalf("rejected card projection = %+v", card.Card)
	}
	if room := closureRoomState(t, env, leaderRoomID); room.Status != shared.RoomOpen {
		t.Fatalf("leader room after multi reject = %+v, want open", room)
	}
}

func TestAcceptanceWithdrawMultiRequirementReopensAll(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("n:1 撤回 leader")
	projectID := closureProject(t, env, leaderID, "n:1 撤回项目")
	req1 := closureRequirement(t, env, leaderID, projectID, "撤回需求一")
	req2 := closureRequirement(t, env, leaderID, projectID, "撤回需求二")

	out := multiAcceptanceSubmit(t, env, leaderID, map[string]any{
		"requirementIds": []string{req1, req2},
		"summary":        "撤回",
	})
	cardID := out["acceptanceId"].(string)
	if _, toolErr := env.callTool(leaderID, "acceptance_withdraw", map[string]any{"acceptanceId": cardID}); toolErr != nil {
		t.Fatalf("acceptance_withdraw multi: %v", toolErr)
	}
	for _, rid := range []string{req1, req2} {
		req := closureRequirementState(t, env, rid)
		if req.Status != shared.RequirementOpen || req.ClosedAt != "" {
			t.Fatalf("requirement %s after multi withdraw = %+v, want open", rid, req)
		}
	}
	if got := closureAcceptanceState(t, env, cardID).Status; got != shared.AcceptanceWithdrawn {
		t.Fatalf("acceptance after withdraw = %q, want withdrawn", got)
	}
}

func TestAcceptanceSubmitMultiRequirementValidation(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("n:1 校验 leader")
	otherLeaderID, _, _ := env.createLeader("n:1 校验 other leader")
	projectID := closureProject(t, env, leaderID, "n:1 校验项目")
	otherProjectID := closureProject(t, env, leaderID, "n:1 另一个项目")
	req1 := closureRequirement(t, env, leaderID, projectID, "校验需求一")
	otherProjectReq := closureRequirement(t, env, leaderID, otherProjectID, "别的项目需求")
	ownedByOther := closureRequirement(t, env, otherLeaderID, projectID, "别人拥有的需求")

	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{req1, otherProjectReq}, "summary": "跨项目",
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg || toolErr.Message != "requirements must belong to the same project" {
		t.Fatalf("cross-project submit error = %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{req1, ownedByOther}, "summary": "别人的需求",
	}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("other owner submit error = %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{req1, "req_missing_n1"}, "summary": "不存在",
	}); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("missing requirement submit error = %v", toolErr)
	}
	if err := env.store.SetRequirementStatus(context.Background(), otherProjectReq, shared.RequirementAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("terminal fixture: %v", err)
	}
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{req1, otherProjectReq}, "summary": "含终态需求",
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("terminal requirement submit error = %v", toolErr)
	}

	// A single requirementId still works (legacy callers).
	out := multiAcceptanceSubmit(t, env, leaderID, map[string]any{"requirementId": req1, "summary": "单需求兼容"})
	if ids := multiRequirementIDs(t, out["requirementIds"]); len(ids) != 1 || ids[0] != req1 {
		t.Fatalf("single requirement fallback = %v, want [%s]", ids, req1)
	}
	if got := closureAcceptanceState(t, env, out["acceptanceId"].(string)).AllRequirementIDs(); len(got) != 1 || got[0] != req1 {
		t.Fatalf("single acceptance links = %v, want [%s]", got, req1)
	}
}
