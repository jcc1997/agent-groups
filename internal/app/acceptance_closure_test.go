package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// ----- helpers for H1 acceptance closure tests -----

func closureProject(t *testing.T, env *appEnv, leaderID, name string) string {
	t.Helper()
	data, ioErr := env.callTool(leaderID, "project_create", map[string]any{"name": name})
	if ioErr != nil {
		t.Fatalf("project_create: %v", ioErr)
	}
	return data.(map[string]any)["id"].(string)
}

func closureRequirement(t *testing.T, env *appEnv, leaderID, projectID, title string) string {
	t.Helper()
	data, ioErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": title, "goal": "goal", "acceptance": "acceptance",
	})
	if ioErr != nil {
		t.Fatalf("requirement_create: %v", ioErr)
	}
	return data.(map[string]any)["id"].(string)
}

type closureSubmission struct {
	AcceptanceID string
	RoomID       string
	MessageID    string
	Round        int
}

func closureSubmit(t *testing.T, env *appEnv, leaderID, requirementID, summary, howVerified, branch string, evidence []string) closureSubmission {
	t.Helper()
	args := map[string]any{
		"requirementId": requirementID,
		"summary":       summary,
		"howVerified":   howVerified,
		"branch":        branch,
		"evidence":      evidence,
	}
	data, ioErr := env.callTool(leaderID, "acceptance_submit", args)
	if ioErr != nil {
		t.Fatalf("acceptance_submit: %v", ioErr)
	}
	m := data.(map[string]any)
	return closureSubmission{
		AcceptanceID: m["acceptanceId"].(string),
		RoomID:       m["roomId"].(string),
		MessageID:    m["messageId"].(string),
		Round:        int(m["round"].(float64)),
	}
}

// closureSubmitPeer creates a second pending card on reqID by linking it with
// peerReqID (n:1): the first card is not updated because the requirement set
// differs.
func closureSubmitPeer(t *testing.T, env *appEnv, leaderID, reqID, peerReqID, summary string) closureSubmission {
	t.Helper()
	out, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{reqID, peerReqID},
		"summary":        summary,
		"howVerified":    "go test ./...",
		"branch":         "feat/peer",
		"evidence":       []string{"PR #99"},
	})
	if toolErr != nil {
		t.Fatalf("acceptance_submit peer: %v", toolErr)
	}
	m := out.(map[string]any)
	return closureSubmission{
		AcceptanceID: m["acceptanceId"].(string),
		RoomID:       m["roomId"].(string),
		MessageID:    m["messageId"].(string),
		Round:        int(m["round"].(float64)),
	}
}

func closureAudits(t *testing.T, env *appEnv, acceptanceID string) []shared.AcceptanceAudit {
	t.Helper()
	list, err := env.app.BossAcceptanceAudits(context.Background(), acceptanceID, 50)
	if err != nil {
		t.Fatalf("BossAcceptanceAudits(%s): %v", acceptanceID, err)
	}
	return list.Audits
}

func closureAuditsByAction(t *testing.T, env *appEnv, acceptanceID, action string) []shared.AcceptanceAudit {
	t.Helper()
	out := []shared.AcceptanceAudit{}
	for _, audit := range closureAudits(t, env, acceptanceID) {
		if audit.Action == action {
			out = append(out, audit)
		}
	}
	return out
}

func closureDetail(t *testing.T, audit shared.AcceptanceAudit) map[string]any {
	t.Helper()
	var detail map[string]any
	if err := json.Unmarshal(audit.Detail, &detail); err != nil {
		t.Fatalf("decode audit detail %s: %v", audit.Detail, err)
	}
	return detail
}

func closureRequirementState(t *testing.T, env *appEnv, requirementID string) shared.Requirement {
	t.Helper()
	req, found, err := env.store.GetRequirement(context.Background(), requirementID)
	if err != nil || !found {
		t.Fatalf("GetRequirement(%s): found=%v err=%v", requirementID, found, err)
	}
	return req
}

func closureAcceptanceState(t *testing.T, env *appEnv, acceptanceID string) shared.Acceptance {
	t.Helper()
	acc, found, err := env.store.GetAcceptance(context.Background(), acceptanceID)
	if err != nil || !found {
		t.Fatalf("GetAcceptance(%s): found=%v err=%v", acceptanceID, found, err)
	}
	return acc
}

func closureRoomState(t *testing.T, env *appEnv, roomID string) shared.Room {
	t.Helper()
	room, found, err := env.store.GetRoom(context.Background(), roomID)
	if err != nil || !found {
		t.Fatalf("GetRoom(%s): found=%v err=%v", roomID, found, err)
	}
	return room
}

func closureCardStatus(t *testing.T, env *appEnv, roomID, cardID string) string {
	t.Helper()
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 100)
	if err != nil {
		t.Fatalf("ListMessagesPage(%s): %v", roomID, err)
	}
	for _, msg := range page.Messages {
		if msg.ID == cardID && msg.Card != nil {
			return msg.Card.Status
		}
	}
	t.Fatalf("card %s not found in room %s", cardID, roomID)
	return ""
}

func closureFlagSet(item shared.AcceptanceListItem) map[string]bool {
	out := map[string]bool{}
	for _, flag := range item.Flags {
		out[flag] = true
	}
	return out
}

func closureItemByID(t *testing.T, list shared.AcceptanceList, acceptanceID string) shared.AcceptanceListItem {
	t.Helper()
	for _, item := range list.Acceptances {
		if item.ID == acceptanceID {
			return item
		}
	}
	t.Fatalf("acceptance %s not in list (total=%d)", acceptanceID, list.Total)
	return shared.AcceptanceListItem{}
}

func closureContains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// ----- read model / flags / parsed evidence -----

func TestBossAcceptanceListDerivesQueueSignalsAndFlags(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderA, _, _ := env.createLeader("验收 leader A")
	leaderB, _, _ := env.createLeader("验收 leader B")
	leaderC, _, _ := env.createLeader("归档 leader C")
	projectID := closureProject(t, env, leaderA, "验收闭环项目")

	// 1) Rich evidence + duplicate card (two submitted cards on one requirement).
	reqDup := closureRequirement(t, env, leaderA, projectID, "对账页改造")
	rich := []string{
		"PR #18 https://github.com/jcc1997/agent-groups/pull/18",
		"commit:0123456789abcdef0123456789abcdef01234567",
		"preview: https://preview.example.com/demo",
		"screenshot: https://cdn.example.com/shot.png",
		"make check passed: 12 passed, 0 failed",
	}
	reqDupPeer := closureRequirement(t, env, leaderA, projectID, "对账页改造同伴")
	card1 := closureSubmit(t, env, leaderA, reqDup, "完成对账页", "go test ./...\nmake check passed", "feat/reconcile", rich)
	card2 := closureSubmitPeer(t, env, leaderA, reqDup, reqDupPeer, "重复提交")

	// 2) Orphan card from an archived leader, older than the stale threshold.
	reqOrphan := closureRequirement(t, env, leaderC, projectID, "归档 leader 的需求")
	cardOrphan := closureSubmit(t, env, leaderC, reqOrphan, "归档前的提交", "go test ./...", "feat/orphan",
		[]string{"preview: https://preview.example.com/orphan"})
	if _, err := env.app.DeleteAgent(ctx, shared.BossMemberID, leaderC); err != nil {
		t.Fatalf("archive leader: %v", err)
	}
	oldAt := time.Now().UTC().Add(-30 * time.Hour).Format(time.RFC3339)
	if _, err := env.db.Exec(`UPDATE acceptances SET created_at = ? WHERE id = ?`, oldAt, cardOrphan.AcceptanceID); err != nil {
		t.Fatalf("age orphan acceptance: %v", err)
	}

	// 3) Superseded candidate via a newer, similarly titled requirement.
	reqOld := closureRequirement(t, env, leaderA, projectID, "图片池改造")
	cardOld := closureSubmit(t, env, leaderA, reqOld, "旧图片池提交", "go test ./...", "feat/image-pool-old",
		[]string{"commit:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	reqNew := closureRequirement(t, env, leaderA, projectID, "图片池改造 v2")
	newReqAt := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if _, err := env.db.Exec(`UPDATE requirements SET created_at = ? WHERE id = ?`, newReqAt, reqNew); err != nil {
		t.Fatalf("make replacement requirement newer: %v", err)
	}

	// 4) Evidence mismatch: same PR claimed by two different requirements.
	reqMisA := closureRequirement(t, env, leaderA, projectID, "导出修复 A")
	reqMisB := closureRequirement(t, env, leaderB, projectID, "导出修复 B")
	sharedEvidence := []string{"PR #19 https://github.com/jcc1997/agent-groups/pull/19"}
	cardMisA := closureSubmit(t, env, leaderA, reqMisA, "A 提交", "go test ./...", "feat/export-a", sharedEvidence)
	cardMisB := closureSubmit(t, env, leaderB, reqMisB, "B 提交", "go test ./...", "feat/export-b", sharedEvidence)

	// 5) Evidence missing.
	reqMissing := closureRequirement(t, env, leaderA, projectID, "无证据提交")
	cardMissing := closureSubmit(t, env, leaderA, reqMissing, "做完了但没写证据", "", "feat/no-evidence", nil)

	// 6) Stale because the requirement is already terminal. Boss cancel now
	// auto-supersedes pending cards (covered by
	// TestBossCancelRequirementFinalizesPendingAcceptances), so this legacy
	// submitted card is produced by placing the requirement in the terminal
	// state directly, like a pre-fix row.
	reqTerminal := closureRequirement(t, env, leaderA, projectID, "已取消需求")
	cardTerminal := closureSubmit(t, env, leaderA, reqTerminal, "取消后残留卡", "go test ./...", "feat/cancelled",
		[]string{"commit:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"})
	terminalAt := nowString()
	if err := env.store.SetRequirementStatus(ctx, reqTerminal, shared.RequirementCancelled, terminalAt, terminalAt); err != nil {
		t.Fatalf("fixture terminal requirement: %v", err)
	}

	// Listing is read-only: no state or audit rows change.
	var auditBefore, auditAfter int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditBefore); err != nil {
		t.Fatalf("audit count before: %v", err)
	}
	list, err := env.app.BossAcceptanceList(ctx, shared.AcceptanceSubmitted, "")
	if err != nil {
		t.Fatalf("BossAcceptanceList: %v", err)
	}
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditAfter); err != nil {
		t.Fatalf("audit count after: %v", err)
	}
	if auditAfter != auditBefore {
		t.Fatalf("listing wrote audit rows: %d -> %d", auditBefore, auditAfter)
	}
	if list.Total != 8 || len(list.Acceptances) != 8 {
		t.Fatalf("submitted list total=%d len=%d, want 8", list.Total, len(list.Acceptances))
	}
	if closureAcceptanceState(t, env, cardTerminal.AcceptanceID).Status != shared.AcceptanceSubmitted {
		t.Fatalf("terminal fixture auto-resolved the pending acceptance")
	}

	// Rich card: parsed URLs / images / PRs / SHAs / checks and display fields.
	item := closureItemByID(t, list, card1.AcceptanceID)
	if item.RequirementID != reqDup || item.RequirementTitle != "对账页改造" || item.ProjectID != projectID ||
		item.ProjectName != "验收闭环项目" || item.LeaderID != leaderA || item.LeaderName != "验收 leader A" ||
		item.Round != 1 || item.Status != shared.AcceptanceSubmitted || item.SubmittedAt == "" {
		t.Fatalf("rich item fields = %+v", item)
	}
	if item.RoomID != card1.RoomID || item.RoomStatus != shared.RoomOpen {
		t.Fatalf("rich item room = %q/%q", item.RoomID, item.RoomStatus)
	}
	if item.Summary != "完成对账页" || item.HowVerified != "go test ./...\nmake check passed" || item.Branch != "feat/reconcile" {
		t.Fatalf("rich item text = %+v", item)
	}
	if !closureContains(item.URLs, "https://github.com/jcc1997/agent-groups/pull/18") ||
		!closureContains(item.URLs, "https://preview.example.com/demo") ||
		!closureContains(item.URLs, "https://cdn.example.com/shot.png") {
		t.Fatalf("urls = %v", item.URLs)
	}
	if len(item.Images) != 1 || item.Images[0] != "https://cdn.example.com/shot.png" {
		t.Fatalf("images = %v", item.Images)
	}
	if !closureContains(item.PRs, "PR #18") || !closureContains(item.PRs, "https://github.com/jcc1997/agent-groups/pull/18") {
		t.Fatalf("prs = %v", item.PRs)
	}
	if !closureContains(item.SHAs, "0123456789abcdef0123456789abcdef01234567") {
		t.Fatalf("shas = %v", item.SHAs)
	}
	if !closureContains(item.Checks, "go test ./...") || !closureContains(item.Checks, "make check passed: 12 passed, 0 failed") {
		t.Fatalf("checks = %v", item.Checks)
	}
	flags := closureFlagSet(item)
	if !flags[shared.AcceptanceFlagDuplicate] || flags[shared.AcceptanceFlagEvidenceMissing] ||
		flags[shared.AcceptanceFlagLeaderArchived] || flags[shared.AcceptanceFlagStale] {
		t.Fatalf("rich flags = %v", item.Flags)
	}
	if len(item.SupersedeCandidates) != 0 || len(item.Evidence) != len(rich) {
		t.Fatalf("rich candidates/evidence = %v / %v", item.SupersedeCandidates, item.Evidence)
	}
	// Both cards on the same requirement are duplicate candidates.
	if !closureFlagSet(closureItemByID(t, list, card2.AcceptanceID))[shared.AcceptanceFlagDuplicate] {
		t.Fatalf("second duplicate card lacks duplicate flag")
	}

	// Orphan: leader archived, room still open, stale by age (>24h).
	orphan := closureItemByID(t, list, cardOrphan.AcceptanceID)
	orphanFlags := closureFlagSet(orphan)
	if !orphanFlags[shared.AcceptanceFlagLeaderArchived] || !orphanFlags[shared.AcceptanceFlagStale] ||
		orphanFlags[shared.AcceptanceFlagLeaderMissing] {
		t.Fatalf("orphan flags = %v", orphan.Flags)
	}
	if orphan.LeaderStatus != shared.AgentArchived || orphan.AgeHours < 29 || orphan.LeaderName != "归档 leader C" {
		t.Fatalf("orphan = %+v", orphan)
	}

	// Superseded candidate from the newer replacement title.
	oldItem := closureItemByID(t, list, cardOld.AcceptanceID)
	if !closureFlagSet(oldItem)[shared.AcceptanceFlagSupersededCandidate] ||
		!closureContains(oldItem.SupersedeCandidates, reqNew) {
		t.Fatalf("superseded candidate = flags %v candidates %v", oldItem.Flags, oldItem.SupersedeCandidates)
	}

	// Evidence mismatch across two requirements sharing PR #19.
	misA := closureItemByID(t, list, cardMisA.AcceptanceID)
	misB := closureItemByID(t, list, cardMisB.AcceptanceID)
	if !closureFlagSet(misA)[shared.AcceptanceFlagEvidenceMismatch] ||
		!closureFlagSet(misB)[shared.AcceptanceFlagEvidenceMismatch] {
		t.Fatalf("mismatch flags A=%v B=%v", misA.Flags, misB.Flags)
	}

	// Evidence missing.
	if missing := closureItemByID(t, list, cardMissing.AcceptanceID); !closureFlagSet(missing)[shared.AcceptanceFlagEvidenceMissing] {
		t.Fatalf("missing-evidence flags = %v", missing.Flags)
	}

	// Terminal requirement makes the still-submitted card stale.
	terminal := closureItemByID(t, list, cardTerminal.AcceptanceID)
	if terminal.RequirementStatus != shared.RequirementCancelled || !closureFlagSet(terminal)[shared.AcceptanceFlagStale] {
		t.Fatalf("terminal item = status %q flags %v", terminal.RequirementStatus, terminal.Flags)
	}

	// Filters: requirementId narrows to both duplicate cards; status filters
	// outcomes (none accepted yet); invalid status is rejected before reads.
	byReq, err := env.app.BossAcceptanceList(ctx, "", reqDup)
	if err != nil {
		t.Fatalf("list by requirement: %v", err)
	}
	if byReq.Total != 2 {
		t.Fatalf("list by requirement total = %d, want 2", byReq.Total)
	}
	accepted, err := env.app.BossAcceptanceList(ctx, shared.AcceptanceAccepted, "")
	if err != nil || accepted.Total != 0 || len(accepted.Acceptances) != 0 {
		t.Fatalf("accepted filter = total %d len %d err %v", accepted.Total, len(accepted.Acceptances), err)
	}
	if _, err := env.app.BossAcceptanceList(ctx, "bogus", ""); err == nil {
		t.Fatalf("invalid status filter accepted")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("invalid status error = %v", err)
	}
}

// ----- approve / reject / withdraw / supersede outcomes + audit + idempotency -----

func TestAcceptanceOutcomesAuditRoundAndIdempotency(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderA, _, _ := env.createLeader("闭环 leader A")
	leaderB, _, _ := env.createLeader("闭环 leader B")
	secID, _ := env.seedSecretary()
	projectID := closureProject(t, env, leaderA, "闭环项目")

	// --- existing approve path: audit detail now carries requirement/round/reason ---
	reqApprove := closureRequirement(t, env, leaderA, projectID, "审批通过路径")
	accApprove := closureSubmit(t, env, leaderA, reqApprove, "已完成", "go test ./...", "feat/approve", []string{"commit:abcdef1"})
	// Card status projection while pending.
	if got := closureCardStatus(t, env, accApprove.RoomID, accApprove.AcceptanceID); got != shared.CardPending {
		t.Fatalf("pending card status = %q", got)
	}
	if _, err := env.app.BossSendMessage(ctx, accApprove.RoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + accApprove.AcceptanceID + `","decision":"approved","note":"验收通过"}`),
	}); err != nil {
		t.Fatalf("approve decision: %v", err)
	}
	req := closureRequirementState(t, env, reqApprove)
	if req.Status != shared.RequirementAccepted || req.ClosedAt == "" {
		t.Fatalf("requirement after approve = %+v", req)
	}
	if got := closureCardStatus(t, env, accApprove.RoomID, accApprove.AcceptanceID); got != shared.CardApproved {
		t.Fatalf("approved card status = %q", got)
	}
	approveAudits := closureAuditsByAction(t, env, accApprove.AcceptanceID, "decision")
	if len(approveAudits) != 1 {
		t.Fatalf("approve audit rows = %d, want 1", len(approveAudits))
	}
	approveAudit := approveAudits[0]
	if approveAudit.ActorID != shared.BossMemberID {
		t.Fatalf("approve audit actor = %q", approveAudit.ActorID)
	}
	approveDetail := closureDetail(t, approveAudit)
	if approveDetail["decision"] != "approved" || approveDetail["reason"] != "验收通过" ||
		approveDetail["acceptanceId"] != accApprove.AcceptanceID || approveDetail["requirementId"] != reqApprove ||
		approveDetail["round"] != float64(1) {
		t.Fatalf("approve audit detail = %+v", approveDetail)
	}

	// --- reject requires a reason; missing reason writes nothing ---
	reqReject := closureRequirement(t, env, leaderA, projectID, "打回路径")
	accReject := closureSubmit(t, env, leaderA, reqReject, "第一版", "go test ./...", "feat/reject", []string{"PR #20"})
	var auditCountBefore int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE target = ?`, accReject.AcceptanceID).Scan(&auditCountBefore); err != nil {
		t.Fatalf("audit count before reject: %v", err)
	}
	if _, err := env.app.BossSendMessage(ctx, accReject.RoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + accReject.AcceptanceID + `","decision":"rejected"}`),
	}); err == nil {
		t.Fatalf("reject without reason succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("reject without reason error = %v", err)
	}
	if _, err := env.app.BossRejectAcceptance(ctx, accReject.AcceptanceID, shared.AcceptanceRejectInput{Reason: "   "}); err == nil {
		t.Fatalf("BossRejectAcceptance without reason succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("BossRejectAcceptance without reason error = %v", err)
	}
	var auditCountMid int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE target = ?`, accReject.AcceptanceID).Scan(&auditCountMid); err != nil {
		t.Fatalf("audit count mid reject: %v", err)
	}
	if auditCountMid != auditCountBefore {
		t.Fatalf("rejected no-reason calls wrote audit rows: %d -> %d", auditCountBefore, auditCountMid)
	}
	if closureAcceptanceState(t, env, accReject.AcceptanceID).Status != shared.AcceptanceSubmitted {
		t.Fatalf("rejected no-reason call changed acceptance state")
	}

	rejected, err := env.app.BossRejectAcceptance(ctx, accReject.AcceptanceID, shared.AcceptanceRejectInput{Reason: "移动端溢出"})
	if err != nil {
		t.Fatalf("BossRejectAcceptance: %v", err)
	}
	if !rejected.Changed || rejected.Acceptance.Status != shared.AcceptanceRejected || rejected.Acceptance.ResolvedAt == "" ||
		rejected.Requirement.Status != shared.RequirementOpen || rejected.Room == nil || rejected.Room.Status != shared.RoomOpen ||
		rejected.Message == nil || rejected.Message.Kind != shared.MessageAcceptance || rejected.Message.ID != accReject.AcceptanceID {
		t.Fatalf("reject result = %+v", rejected)
	}
	rejectAudits := closureAuditsByAction(t, env, accReject.AcceptanceID, "decision")
	if len(rejectAudits) != 1 {
		t.Fatalf("reject audit rows = %d, want 1", len(rejectAudits))
	}
	rejectDetail := closureDetail(t, rejectAudits[0])
	if rejectAudits[0].ActorID != shared.BossMemberID || rejectDetail["decision"] != "rejected" ||
		rejectDetail["reason"] != "移动端溢出" || rejectDetail["acceptanceId"] != accReject.AcceptanceID ||
		rejectDetail["requirementId"] != reqReject || rejectDetail["round"] != float64(1) {
		t.Fatalf("reject audit = actor %q detail %+v", rejectAudits[0].ActorID, rejectDetail)
	}
	if got := closureCardStatus(t, env, accReject.RoomID, accReject.AcceptanceID); got != shared.CardRejected {
		t.Fatalf("rejected card status = %q", got)
	}
	// Idempotent replay: changed=false, no extra decision message or audit.
	replay, err := env.app.BossRejectAcceptance(ctx, accReject.AcceptanceID, shared.AcceptanceRejectInput{Reason: "移动端溢出"})
	if err != nil || replay.Changed || replay.Acceptance.Status != shared.AcceptanceRejected {
		t.Fatalf("reject replay = %+v err=%v", replay, err)
	}
	if got := len(closureAuditsByAction(t, env, accReject.AcceptanceID, "decision")); got != 1 {
		t.Fatalf("reject replay added audit rows: %d", got)
	}
	msgPage, err := env.app.ListMessagesPage(ctx, accReject.RoomID, "", 0, 100)
	if err != nil {
		t.Fatalf("list rejected room: %v", err)
	}
	decisions := 0
	cardNote := ""
	for _, m := range msgPage.Messages {
		if m.Kind == shared.MessageDecision && m.Reference == accReject.AcceptanceID {
			decisions++
		}
		if m.ID == accReject.AcceptanceID {
			cardNote = stringOf(cardDataMap(m.Data)["note"])
		}
	}
	if decisions != 0 {
		t.Fatalf("reject decision messages = %d, want 0 (the card is updated)", decisions)
	}
	if cardNote != "移动端溢出" {
		t.Fatalf("rejected card note = %q, want the reason", cardNote)
	}
	// Different outcome after rejection conflicts.
	if _, err := env.app.BossSupersedeAcceptance(ctx, accReject.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "already rejected"}); err == nil {
		t.Fatalf("supersede after reject succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("supersede after reject error = %v", err)
	}

	// --- duplicate cards: rejecting one keeps the requirement accepting; the
	// last pending card returns it to open, and the next submit increments round ---
	reqDup := closureRequirement(t, env, leaderA, projectID, "重复卡打回")
	reqDupPeer := closureRequirement(t, env, leaderA, projectID, "重复卡打回同伴")
	dup1 := closureSubmit(t, env, leaderA, reqDup, "第一次", "go test ./...", "feat/dup", []string{"commit:ccccccc"})
	dup2 := closureSubmitPeer(t, env, leaderA, reqDup, reqDupPeer, "第二次")
	if dup2.Round != 2 {
		t.Fatalf("second submit round = %d, want 2", dup2.Round)
	}
	if _, err := env.app.BossRejectAcceptance(ctx, dup1.AcceptanceID, shared.AcceptanceRejectInput{Reason: "重复提交"}); err != nil {
		t.Fatalf("reject first duplicate: %v", err)
	}
	if req := closureRequirementState(t, env, reqDup); req.Status != shared.RequirementAccepting {
		t.Fatalf("requirement while duplicate pending = %q, want accepting", req.Status)
	}
	if _, err := env.app.BossRejectAcceptance(ctx, dup2.AcceptanceID, shared.AcceptanceRejectInput{Reason: "仍需返工"}); err != nil {
		t.Fatalf("reject second duplicate: %v", err)
	}
	if req := closureRequirementState(t, env, reqDup); req.Status != shared.RequirementOpen || req.ClosedAt != "" || req.AcceptanceRound != 2 {
		t.Fatalf("requirement after rejecting all pending = %+v", req)
	}
	dup3 := closureSubmit(t, env, leaderA, reqDup, "第三轮", "go test ./...", "feat/dup", []string{"commit:ccccccc"})
	if dup3.Round != 3 {
		t.Fatalf("resubmit after reject round = %d, want 3", dup3.Round)
	}
	// The rejected card is reused for the next round: same message/acceptance id,
	// no second card in the room, and the card is pending again.
	if dup3.AcceptanceID != dup1.AcceptanceID || dup3.MessageID != dup1.MessageID {
		t.Fatalf("resubmit after reject = %+v, want the rejected card %s reused", dup3, dup1.AcceptanceID)
	}
	if got := closureCardStatus(t, env, dup1.RoomID, dup1.AcceptanceID); got != shared.CardPending {
		t.Fatalf("reused card status = %q, want pending", got)
	}

	// --- withdraw: leader-only, own card only, replay idempotent ---
	reqWithdraw := closureRequirement(t, env, leaderA, projectID, "撤回路径")
	accWithdraw := closureSubmit(t, env, leaderA, reqWithdraw, "先撤回", "go test ./...", "feat/withdraw", []string{"PR #21"})
	if _, err := env.callTool(leaderB, "acceptance_withdraw", map[string]any{"acceptanceId": accWithdraw.AcceptanceID}); err == nil {
		t.Fatalf("other leader withdrew someone else's acceptance")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeForbidden {
		t.Fatalf("other leader withdraw error = %v", err)
	}
	if _, err := env.callTool(secID, "acceptance_withdraw", map[string]any{"acceptanceId": accWithdraw.AcceptanceID}); err == nil {
		t.Fatalf("secretary withdrew leader acceptance")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeToolForbidden {
		t.Fatalf("secretary withdraw error = %v", err)
	}
	withdrawn, wErr := env.callTool(leaderA, "acceptance_withdraw", map[string]any{"acceptanceId": accWithdraw.AcceptanceID})
	if wErr != nil {
		t.Fatalf("acceptance_withdraw: %v", wErr)
	}
	wMap := withdrawn.(map[string]any)
	if wMap["changed"] != true {
		t.Fatalf("withdraw changed = %v", wMap["changed"])
	}
	accW := closureAcceptanceState(t, env, accWithdraw.AcceptanceID)
	if accW.Status != shared.AcceptanceWithdrawn || accW.ResolvedAt == "" {
		t.Fatalf("withdrawn acceptance = %+v", accW)
	}
	if req := closureRequirementState(t, env, reqWithdraw); req.Status != shared.RequirementOpen || req.ClosedAt != "" {
		t.Fatalf("requirement after withdraw = %+v", req)
	}
	if room := closureRoomState(t, env, accWithdraw.RoomID); room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
		t.Fatalf("leader room after withdraw = %+v, want open", room)
	}
	if got := closureCardStatus(t, env, accWithdraw.RoomID, accWithdraw.AcceptanceID); got != shared.CardWithdrawn {
		t.Fatalf("withdrawn card status = %q", got)
	}
	withdrawAudits := closureAuditsByAction(t, env, accWithdraw.AcceptanceID, "acceptance.withdraw")
	if len(withdrawAudits) != 1 {
		t.Fatalf("withdraw audit rows = %d, want 1", len(withdrawAudits))
	}
	withdrawDetail := closureDetail(t, withdrawAudits[0])
	if withdrawAudits[0].ActorID != leaderA || withdrawDetail["outcome"] != "withdrawn" ||
		withdrawDetail["acceptanceId"] != accWithdraw.AcceptanceID || withdrawDetail["requirementId"] != reqWithdraw ||
		withdrawDetail["round"] != float64(1) || withdrawDetail["reason"] != "" {
		t.Fatalf("withdraw audit = actor %q detail %+v", withdrawAudits[0].ActorID, withdrawDetail)
	}
	// Replay is idempotent (changed=false, one audit) and a later withdraw of a
	// resolved card conflicts.
	wReplay, wErr := env.callTool(leaderA, "acceptance_withdraw", map[string]any{"acceptanceId": accWithdraw.AcceptanceID})
	if wErr != nil || wReplay.(map[string]any)["changed"] != false {
		t.Fatalf("withdraw replay = %v err=%v", wReplay, wErr)
	}
	if got := len(closureAuditsByAction(t, env, accWithdraw.AcceptanceID, "acceptance.withdraw")); got != 1 {
		t.Fatalf("withdraw replay added audit rows: %d", got)
	}
	if _, err := env.callTool(leaderA, "acceptance_withdraw", map[string]any{"acceptanceId": accApprove.AcceptanceID}); err == nil {
		t.Fatalf("withdraw of accepted card succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("withdraw accepted card error = %v", err)
	}

	// --- supersede: Boss/secretary only, reason + optional replacement required ---
	reqSuper := closureRequirement(t, env, leaderA, projectID, "旧图片池")
	reqReplacement := closureRequirement(t, env, leaderA, projectID, "图片池第二版")
	accSuper := closureSubmit(t, env, leaderA, reqSuper, "旧图片池提交", "go test ./...", "feat/old-pool", []string{"PR #22"})
	// Leader tool forbidden; Boss method requires reason; missing target and
	// cross-project target fail before any write.
	if _, err := env.callTool(leaderA, "acceptance_supersede", map[string]any{"acceptanceId": accSuper.AcceptanceID, "reason": "x"}); err == nil {
		t.Fatalf("leader used acceptance_supersede")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeToolForbidden {
		t.Fatalf("leader supersede error = %v", err)
	}
	if _, err := env.app.BossSupersedeAcceptance(ctx, accSuper.AcceptanceID, shared.AcceptanceSupersedeInput{}); err == nil {
		t.Fatalf("supersede without reason succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("supersede without reason error = %v", err)
	}
	if _, err := env.app.BossSupersedeAcceptance(ctx, accSuper.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "有替代", SupersededBy: "req_missing"}); err == nil {
		t.Fatalf("supersede with missing target succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("supersede missing target error = %v", err)
	}
	otherProject := closureProject(t, env, leaderA, "另一个项目")
	otherReq := closureRequirement(t, env, leaderA, otherProject, "跨项目需求")
	if _, err := env.app.BossSupersedeAcceptance(ctx, accSuper.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "有替代", SupersededBy: otherReq}); err == nil {
		t.Fatalf("cross-project supersede succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("cross-project supersede error = %v", err)
	}
	if closureAcceptanceState(t, env, accSuper.AcceptanceID).Status != shared.AcceptanceSubmitted {
		t.Fatalf("failed supersede attempts changed acceptance state")
	}

	// Secretary supersedes via MCP; audit actor=secretary + delegatedBy=boss.
	res, sErr := env.callTool(secID, "acceptance_supersede", map[string]any{
		"acceptanceId": accSuper.AcceptanceID, "reason": "已由新图片池替代", "supersededBy": reqReplacement,
	})
	if sErr != nil {
		t.Fatalf("acceptance_supersede: %v", sErr)
	}
	if res.(map[string]any)["changed"] != true {
		t.Fatalf("supersede changed = %v", res.(map[string]any)["changed"])
	}
	if old := closureAcceptanceState(t, env, accSuper.AcceptanceID); old.Status != shared.AcceptanceSuperseded || old.ResolvedAt == "" {
		t.Fatalf("superseded acceptance = %+v", old)
	}
	oldReq := closureRequirementState(t, env, reqSuper)
	if oldReq.Status != shared.RequirementCancelled || oldReq.ClosedAt == "" {
		t.Fatalf("old requirement after supersede = %+v", oldReq)
	}
	if replacement := closureRequirementState(t, env, reqReplacement); replacement.Status != shared.RequirementDraft && replacement.Status != shared.RequirementOpen {
		t.Fatalf("replacement requirement mutated: %+v", replacement)
	}
	if room := closureRoomState(t, env, accSuper.RoomID); room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
		t.Fatalf("leader room after supersede = %+v, want open", room)
	}
	if got := closureCardStatus(t, env, accSuper.RoomID, accSuper.AcceptanceID); got != shared.CardSuperseded {
		t.Fatalf("superseded card status = %q", got)
	}
	superAudits := closureAuditsByAction(t, env, accSuper.AcceptanceID, "acceptance.supersede")
	if len(superAudits) != 1 {
		t.Fatalf("supersede audit rows = %d, want 1", len(superAudits))
	}
	superAudit := superAudits[0]
	superDetail := closureDetail(t, superAudit)
	if superAudit.ActorID != secID || superAudit.DelegatedBy != shared.BossMemberID ||
		superDetail["reason"] != "已由新图片池替代" || superDetail["supersededBy"] != reqReplacement ||
		superDetail["acceptanceId"] != accSuper.AcceptanceID || superDetail["requirementId"] != reqSuper ||
		superDetail["round"] != float64(1) || superDetail["outcome"] != "superseded" {
		t.Fatalf("supersede audit = actor %q delegatedBy %q detail %+v", superAudit.ActorID, superAudit.DelegatedBy, superDetail)
	}
	// Replay changed=false, no extra audit.
	replaySuper, sErr := env.callTool(secID, "acceptance_supersede", map[string]any{
		"acceptanceId": accSuper.AcceptanceID, "reason": "已由新图片池替代", "supersededBy": reqReplacement,
	})
	if sErr != nil || replaySuper.(map[string]any)["changed"] != false {
		t.Fatalf("supersede replay = %v err=%v", replaySuper, sErr)
	}
	if got := len(closureAuditsByAction(t, env, accSuper.AcceptanceID, "acceptance.supersede")); got != 1 {
		t.Fatalf("supersede replay added audit rows: %d", got)
	}

	// Boss supersede without a replacement resolves a duplicate: the old
	// requirement stays accepting while another submitted card remains, then
	// is cancelled once the last pending card is superseded.
	reqDupSuper := closureRequirement(t, env, leaderA, projectID, "重复卡替代")
	reqDupSuperPeer := closureRequirement(t, env, leaderA, projectID, "重复卡替代同伴")
	ds1 := closureSubmit(t, env, leaderA, reqDupSuper, "重复一", "go test ./...", "feat/ds", []string{"commit:ddddddd"})
	ds2 := closureSubmitPeer(t, env, leaderA, reqDupSuper, reqDupSuperPeer, "重复二")
	bossSuper, bErr := env.app.BossSupersedeAcceptance(ctx, ds1.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "重复卡收尾"})
	if bErr != nil {
		t.Fatalf("BossSupersedeAcceptance own-project duplicate: %v", bErr)
	}
	if bossSuper.Requirement.Status != shared.RequirementAccepting {
		t.Fatalf("requirement while duplicate remains = %q, want accepting", bossSuper.Requirement.Status)
	}
	if _, err := env.app.BossSupersedeAcceptance(ctx, ds2.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "重复卡收尾"}); err != nil {
		t.Fatalf("BossSupersedeAcceptance last duplicate: %v", err)
	}
	if req := closureRequirementState(t, env, reqDupSuper); req.Status != shared.RequirementCancelled || req.ClosedAt == "" {
		t.Fatalf("requirement after superseding all duplicates = %+v", req)
	}

	// --- closed-room reject fallback: resolves and records the reason on the card ---
	reqClosed := closureRequirement(t, env, leaderA, projectID, "已关闭房间残留卡")
	accClosed := closureSubmit(t, env, leaderA, reqClosed, "残留", "go test ./...", "feat/closed", []string{"PR #23"})
	legacyClosed := closureSeedLegacyRoom(t, env, leaderA, accClosed)
	closedAt := nowString()
	if err := env.store.CloseRoom(ctx, legacyClosed, closedAt); err != nil {
		t.Fatalf("force close acceptance room: %v", err)
	}
	closedRes, cErr := env.app.BossRejectAcceptance(ctx, accClosed.AcceptanceID, shared.AcceptanceRejectInput{Reason: "房间已关闭，打回重做"})
	if cErr != nil {
		t.Fatalf("closed-room reject fallback: %v", cErr)
	}
	if !closedRes.Changed || closedRes.Acceptance.Status != shared.AcceptanceRejected || closedRes.Requirement.Status != shared.RequirementOpen {
		t.Fatalf("closed-room reject result = %+v", closedRes)
	}
	closedAudits := closureAuditsByAction(t, env, accClosed.AcceptanceID, "decision")
	if len(closedAudits) != 1 {
		t.Fatalf("closed-room reject audit rows = %d, want 1", len(closedAudits))
	}
	closedDetail := closureDetail(t, closedAudits[0])
	if closedDetail["decision"] != "rejected" || closedDetail["reason"] != "房间已关闭，打回重做" ||
		closedDetail["round"] != float64(1) || closedAudits[0].ActorID != shared.BossMemberID {
		t.Fatalf("closed-room reject audit = actor %q detail %+v", closedAudits[0].ActorID, closedDetail)
	}
	closedMsgs, err := env.app.ListMessagesPage(ctx, legacyClosed, "", 0, 100)
	if err != nil {
		t.Fatalf("list closed room: %v", err)
	}
	// The reject reason is written on the card itself (no extra decision row);
	// the room stays closed and nothing is reopened.
	if len(closedMsgs.Messages) != 1 {
		t.Fatalf("closed-room reject messages = %d, want only the updated card", len(closedMsgs.Messages))
	}
	if note := stringOf(cardDataMap(closedMsgs.Messages[0].Data)["note"]); note != "房间已关闭，打回重做" {
		t.Fatalf("closed-room card note = %q, want the reason", note)
	}
	if room := closureRoomState(t, env, legacyClosed); room.Status != shared.RoomClosed {
		t.Fatalf("closed-room reject reopened the room: %+v", room)
	}
	if got := closureCardStatus(t, env, legacyClosed, accClosed.AcceptanceID); got != shared.CardRejected {
		t.Fatalf("closed-room rejected card status = %q", got)
	}

	// --- outcome filter + audit query reflect final outcomes ---
	outcomes, err := env.app.BossAcceptanceList(ctx, shared.AcceptanceSuperseded, "")
	if err != nil {
		t.Fatalf("list superseded: %v", err)
	}
	if outcomes.Total < 3 || len(outcomes.Acceptances) != outcomes.Total {
		t.Fatalf("superseded filter total=%d len=%d", outcomes.Total, len(outcomes.Acceptances))
	}
	for _, item := range outcomes.Acceptances {
		if item.Status != shared.AcceptanceSuperseded || item.ResolvedAt == "" || len(item.Flags) != 0 || len(item.SupersedeCandidates) != 0 {
			t.Fatalf("superseded list item = %+v", item)
		}
	}
	withdrawnList, err := env.app.BossAcceptanceList(ctx, shared.AcceptanceWithdrawn, "")
	if err != nil || withdrawnList.Total != 1 || withdrawnList.Acceptances[0].ID != accWithdraw.AcceptanceID {
		t.Fatalf("withdrawn filter = %+v err=%v", withdrawnList, err)
	}
	rejectedList, err := env.app.BossAcceptanceList(ctx, shared.AcceptanceRejected, "")
	if err != nil {
		t.Fatalf("list rejected: %v", err)
	}
	if rejectedList.Total < 3 {
		t.Fatalf("rejected filter total = %d, want >=3", rejectedList.Total)
	}
	// Audit rows for the superseded acceptance include the submit audit and
	// the supersede outcome, newest first.
	allAudits := closureAudits(t, env, accSuper.AcceptanceID)
	if len(allAudits) < 2 || allAudits[0].Action != "acceptance.supersede" {
		t.Fatalf("all audits = %+v", allAudits)
	}
	hasSubmit := false
	for _, audit := range allAudits {
		if audit.Action == "acceptance.submit" {
			hasSubmit = true
		}
	}
	if !hasSubmit {
		t.Fatalf("acceptance audits missing submit row: %+v", allAudits)
	}
	if _, err := env.app.BossAcceptanceAudits(ctx, "msg_missing", 20); err == nil {
		t.Fatalf("audits for missing acceptance succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("missing acceptance audit error = %v", err)
	}
	// Sanity: every outcome audit carries round as a positive integer.
	for _, audit := range append(append(append(approveAudits, rejectAudits...), withdrawAudits...), superAudits...) {
		detail := closureDetail(t, audit)
		if detail["round"] == nil || detail["round"].(float64) < 1 || !strings.Contains(audit.CreatedAt, "T") {
			t.Fatalf("audit missing round/timestamp: %+v detail=%+v", audit, detail)
		}
	}
}

// A closed (withdrawn) acceptance is final history: the next submission for the
// same requirement set opens a NEW card (new message/acceptance id, round+1)
// and never reopens the closed one (Boss 2026-12-21: 撤回 = 关闭).
func TestAcceptanceSubmitAfterWithdrawOpensNewCard(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("关闭后重开 leader")
	projectID := closureProject(t, env, leaderID, "关闭后重开项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "关闭后重开需求")

	first := closureSubmit(t, env, leaderID, reqID, "第一轮：先关闭", "go test ./...", "feat/reopen", []string{"commit:aaaaaaa"})
	if first.Round != 1 {
		t.Fatalf("first round = %d, want 1", first.Round)
	}
	if _, err := env.callTool(leaderID, "acceptance_withdraw", map[string]any{"acceptanceId": first.AcceptanceID}); err != nil {
		t.Fatalf("acceptance_withdraw: %v", err)
	}
	closed := closureAcceptanceState(t, env, first.AcceptanceID)
	if closed.Status != shared.AcceptanceWithdrawn || closed.ResolvedAt == "" {
		t.Fatalf("closed acceptance = %+v", closed)
	}
	if got := closureCardStatus(t, env, first.RoomID, first.AcceptanceID); got != shared.CardWithdrawn {
		t.Fatalf("closed card status = %q, want withdrawn", got)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementOpen {
		t.Fatalf("requirement after close = %+v, want open", req)
	}

	second := closureSubmit(t, env, leaderID, reqID, "第二轮：关闭后重开", "go test ./...", "feat/reopen", []string{"commit:bbbbbbb"})
	if second.AcceptanceID == first.AcceptanceID || second.MessageID == first.MessageID {
		t.Fatalf("resubmit after close reused the closed card: first=%+v second=%+v", first, second)
	}
	if second.Round != first.Round+1 {
		t.Fatalf("resubmit round = %d, want %d", second.Round, first.Round+1)
	}
	if got := closureAcceptanceState(t, env, second.AcceptanceID).Status; got != shared.AcceptanceSubmitted {
		t.Fatalf("new acceptance status = %q, want submitted", got)
	}
	if got := closureCardStatus(t, env, second.RoomID, second.AcceptanceID); got != shared.CardPending {
		t.Fatalf("new card status = %q, want pending", got)
	}
	// The closed card stays closed history: its row and its message projection
	// are not rewritten by the new submission.
	if got := closureAcceptanceState(t, env, first.AcceptanceID).Status; got != shared.AcceptanceWithdrawn {
		t.Fatalf("old card after resubmit = %q, want withdrawn", got)
	}
	if got := closureCardStatus(t, env, first.RoomID, first.AcceptanceID); got != shared.CardWithdrawn {
		t.Fatalf("old card projection after resubmit = %q, want withdrawn", got)
	}
	page, err := env.app.ListMessagesPage(ctx, first.RoomID, "", 0, 100)
	if err != nil {
		t.Fatalf("ListMessagesPage: %v", err)
	}
	cards := map[string]bool{}
	for _, msg := range page.Messages {
		if msg.Kind == shared.MessageAcceptance {
			cards[msg.ID] = true
		}
	}
	if !cards[first.AcceptanceID] || !cards[second.AcceptanceID] || len(cards) != 2 {
		t.Fatalf("acceptance messages = %v, want both cards", cards)
	}
	// Each card carries its own submit audit: the closed card was not updated
	// in place for round 2.
	if got := len(closureAuditsByAction(t, env, first.AcceptanceID, "acceptance.submit")); got != 1 {
		t.Fatalf("old card submit audits = %d, want 1", got)
	}
	if got := len(closureAuditsByAction(t, env, second.AcceptanceID, "acceptance.submit")); got != 1 {
		t.Fatalf("new card submit audits = %d, want 1", got)
	}
	req := closureRequirementState(t, env, reqID)
	if req.Status != shared.RequirementAccepting || req.AcceptanceRound != second.Round {
		t.Fatalf("requirement after reopen = %+v, want accepting round %d", req, second.Round)
	}
}

// ----- B1/B2 regressions: terminal requirements are never resurrected and a
// pending peer card keeps a non-terminal requirement accepting even when
// supersede names a replacement requirement. -----

func TestAcceptanceNextRequirementStatusTerminalAndPeerGuards(t *testing.T) {
	closedAt := "2026-12-19T10:00:00Z"
	now := "2026-12-19T12:00:00Z"
	// Terminal requirements (accepted / closed / cancelled) are preserved
	// exactly for every outcome, with or without another submitted card.
	for _, status := range []string{shared.RequirementAccepted, shared.RequirementClosed, shared.RequirementCancelled} {
		for _, outcome := range []string{shared.AcceptanceRejected, shared.AcceptanceWithdrawn, shared.AcceptanceSuperseded} {
			for _, other := range []int{0, 1} {
				req := shared.Requirement{ID: "req_term", Status: status, ClosedAt: closedAt}
				gotStatus, gotClosedAt, update := acceptanceNextRequirementStatus(req, outcome, other, now)
				if gotStatus != status || gotClosedAt != closedAt || update {
					t.Fatalf("terminal %s/%s other=%d => (%q,%q,%v), want (%q,%q,false)",
						status, outcome, other, gotStatus, gotClosedAt, update, status, closedAt)
				}
			}
		}
	}

	// Reject/withdraw on non-terminal requirements: last pending card → open;
	// another pending peer keeps it accepting.
	openReq := shared.Requirement{ID: "req_open", Status: shared.RequirementOpen}
	if status, closed, update := acceptanceNextRequirementStatus(openReq, shared.AcceptanceRejected, 0, now); status != shared.RequirementOpen || closed != "" || update {
		t.Fatalf("reject on open/0 => (%q,%q,%v)", status, closed, update)
	}
	acceptingReq := shared.Requirement{ID: "req_acc", Status: shared.RequirementAccepting}
	if status, closed, update := acceptanceNextRequirementStatus(acceptingReq, shared.AcceptanceWithdrawn, 0, now); status != shared.RequirementOpen || closed != "" || !update {
		t.Fatalf("withdraw on accepting/0 => (%q,%q,%v), want open", status, closed, update)
	}
	if status, closed, update := acceptanceNextRequirementStatus(acceptingReq, shared.AcceptanceRejected, 1, now); status != shared.RequirementAccepting || closed != "" || update {
		t.Fatalf("reject on accepting/1 => (%q,%q,%v), want accepting", status, closed, update)
	}

	// Supersede on non-terminal requirements: a pending peer always keeps the
	// requirement accepting; the last pending card cancels it.
	if status, closed, update := acceptanceNextRequirementStatus(acceptingReq, shared.AcceptanceSuperseded, 1, now); status != shared.RequirementAccepting || closed != "" || update {
		t.Fatalf("supersede on accepting/1 => (%q,%q,%v), want accepting", status, closed, update)
	}
	if status, closed, update := acceptanceNextRequirementStatus(openReq, shared.AcceptanceSuperseded, 1, now); status != shared.RequirementAccepting || closed != "" || !update {
		t.Fatalf("supersede on open/1 => (%q,%q,%v), want accepting", status, closed, update)
	}
	if status, closed, update := acceptanceNextRequirementStatus(acceptingReq, shared.AcceptanceSuperseded, 0, now); status != shared.RequirementCancelled || closed != now || !update {
		t.Fatalf("supersede on accepting/0 => (%q,%q,%v), want cancelled/now", status, closed, update)
	}
}

func TestAcceptanceOutcomeTerminalGuardsAndSupersedePeer(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderA, _, _ := env.createLeader("终态回归 leader")
	projectID := closureProject(t, env, leaderA, "B1B2 回归项目")

	approve := func(roomID, acceptanceID, note string) {
		t.Helper()
		data, _ := json.Marshal(shared.DecisionData{
			RefMessageID: acceptanceID, Decision: shared.DecisionApproved, Note: note,
		})
		if _, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
			Kind: shared.MessageDecision, Data: data,
		}); err != nil {
			t.Fatalf("approve %s: %v", acceptanceID, err)
		}
	}
	rejectInRoom := func(roomID, acceptanceID, reason string) error {
		t.Helper()
		data, _ := json.Marshal(shared.DecisionData{
			RefMessageID: acceptanceID, Decision: shared.DecisionRejected, Note: reason,
		})
		_, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
			Kind: shared.MessageDecision, Data: data,
		})
		return err
	}

	// B1 (room decision path): approve card1 → terminal accepted; rejecting a
	// leftover duplicate card2 must resolve the card but keep accepted/closedAt.
	reqDecision := closureRequirement(t, env, leaderA, projectID, "终态-房间裁决打回")
	reqDecisionPeer := closureRequirement(t, env, leaderA, projectID, "终态-同卡另一需求")
	dec1 := closureSubmit(t, env, leaderA, reqDecision, "第一张", "go test ./...", "feat/b1", []string{"PR #41"})
	dec2Out, toolErr := env.callTool(leaderA, "acceptance_submit", map[string]any{
		"requirementIds": []string{reqDecision, reqDecisionPeer},
		"summary":        "残留第二张", "howVerified": "go test ./...", "branch": "feat/b1", "evidence": []string{"PR #41"},
	})
	if toolErr != nil {
		t.Fatalf("second acceptance_submit: %v", toolErr)
	}
	dec2Map := dec2Out.(map[string]any)
	dec2 := closureSubmission{
		AcceptanceID: dec2Map["acceptanceId"].(string),
		RoomID:       dec2Map["roomId"].(string),
		MessageID:    dec2Map["messageId"].(string),
		Round:        int(dec2Map["round"].(float64)),
	}
	approve(dec1.RoomID, dec1.AcceptanceID, "通过第一张")
	terminal := closureRequirementState(t, env, reqDecision)
	if terminal.Status != shared.RequirementAccepted || terminal.ClosedAt == "" {
		t.Fatalf("requirement after approve = %+v", terminal)
	}
	if err := rejectInRoom(dec2.RoomID, dec2.AcceptanceID, "残留卡不再验收"); err != nil {
		t.Fatalf("room reject on terminal requirement: %v", err)
	}
	afterRoomReject := closureRequirementState(t, env, reqDecision)
	if afterRoomReject.Status != shared.RequirementAccepted || afterRoomReject.ClosedAt != terminal.ClosedAt {
		t.Fatalf("room reject resurrected terminal requirement: %+v, want accepted closedAt=%q", afterRoomReject, terminal.ClosedAt)
	}
	if acc := closureAcceptanceState(t, env, dec2.AcceptanceID); acc.Status != shared.AcceptanceRejected {
		t.Fatalf("leftover card after room reject = %+v", acc)
	}
	if got := closureCardStatus(t, env, dec2.RoomID, dec2.AcceptanceID); got != shared.CardRejected {
		t.Fatalf("leftover card projection after room reject = %q", got)
	}
	roomRejectAudits := closureAuditsByAction(t, env, dec2.AcceptanceID, "decision")
	if len(roomRejectAudits) != 1 || closureDetail(t, roomRejectAudits[0])["reason"] != "残留卡不再验收" {
		t.Fatalf("room reject audit = %+v", roomRejectAudits)
	}

	// B1 (list/API reject + leader withdraw) on a cancelled requirement with two
	// pending cards: the cancel now finalizes both cards as superseded (LEAD-08),
	// so later actions are refused and none may reopen or clear closedAt.
	reqCancel := closureRequirement(t, env, leaderA, projectID, "终态-已取消需求")
	can1 := closureSubmit(t, env, leaderA, reqCancel, "取消前提交一", "go test ./...", "feat/b1", []string{"PR #42"})
	can2 := closureSubmit(t, env, leaderA, reqCancel, "取消前提交二", "go test ./...", "feat/b1", []string{"PR #42"})
	cancelled, err := env.app.BossCancelRequirement(ctx, reqCancel, "取消需求")
	if err != nil || cancelled.Status != shared.RequirementCancelled || cancelled.ClosedAt == "" {
		t.Fatalf("cancel requirement = %+v err=%v", cancelled, err)
	}
	cancelledAt := cancelled.ClosedAt
	for _, sub := range []closureSubmission{can1, can2} {
		if acc := closureAcceptanceState(t, env, sub.AcceptanceID); acc.Status != shared.AcceptanceSuperseded {
			t.Fatalf("card after cancel = %+v, want superseded", acc)
		}
	}
	if _, err := env.app.BossRejectAcceptance(ctx, can1.AcceptanceID, shared.AcceptanceRejectInput{Reason: "已取消，旧卡收尾"}); err == nil {
		t.Fatalf("reject on auto-superseded card succeeded")
	}
	if after := closureRequirementState(t, env, reqCancel); after.Status != shared.RequirementCancelled || after.ClosedAt != cancelledAt {
		t.Fatalf("API reject resurrected cancelled requirement: %+v, want cancelled closedAt=%q", after, cancelledAt)
	}
	if _, wErr := env.callTool(leaderA, "acceptance_withdraw", map[string]any{"acceptanceId": can2.AcceptanceID}); wErr == nil {
		t.Fatalf("withdraw on auto-superseded card succeeded")
	}
	if after := closureRequirementState(t, env, reqCancel); after.Status != shared.RequirementCancelled || after.ClosedAt != cancelledAt {
		t.Fatalf("withdraw resurrected cancelled requirement: %+v, want cancelled closedAt=%q", after, cancelledAt)
	}
	if acc := closureAcceptanceState(t, env, can2.AcceptanceID); acc.Status != shared.AcceptanceSuperseded {
		t.Fatalf("card after refused withdraw = %+v, want superseded", acc)
	}

	// B1 (withdraw): duplicate-after-approve withdraw must preserve accepted.
	reqWithdrawTerm := closureRequirement(t, env, leaderA, projectID, "终态-通过后撤回")
	reqWithdrawPeer := closureRequirement(t, env, leaderA, projectID, "终态-撤回同伴")
	wd1 := closureSubmit(t, env, leaderA, reqWithdrawTerm, "通过卡", "go test ./...", "feat/b1", []string{"PR #43"})
	wd2Out, toolErr := env.callTool(leaderA, "acceptance_submit", map[string]any{
		"requirementIds": []string{reqWithdrawTerm, reqWithdrawPeer},
		"summary":        "待撤回卡", "howVerified": "go test ./...", "branch": "feat/b1", "evidence": []string{"PR #43"},
	})
	if toolErr != nil {
		t.Fatalf("second acceptance_submit: %v", toolErr)
	}
	wd2Map := wd2Out.(map[string]any)
	wd2 := closureSubmission{
		AcceptanceID: wd2Map["acceptanceId"].(string),
		RoomID:       wd2Map["roomId"].(string),
		MessageID:    wd2Map["messageId"].(string),
		Round:        int(wd2Map["round"].(float64)),
	}
	approve(wd1.RoomID, wd1.AcceptanceID, "通过")
	wdTerminal := closureRequirementState(t, env, reqWithdrawTerm)
	if wdTerminal.Status != shared.RequirementAccepted || wdTerminal.ClosedAt == "" {
		t.Fatalf("requirement after approve (withdraw case) = %+v", wdTerminal)
	}
	if _, wErr := env.callTool(leaderA, "acceptance_withdraw", map[string]any{"acceptanceId": wd2.AcceptanceID}); wErr != nil {
		t.Fatalf("withdraw leftover card on terminal requirement: %v", wErr)
	}
	if after := closureRequirementState(t, env, reqWithdrawTerm); after.Status != shared.RequirementAccepted || after.ClosedAt != wdTerminal.ClosedAt {
		t.Fatalf("withdraw resurrected terminal requirement: %+v, want accepted closedAt=%q", after, wdTerminal.ClosedAt)
	}
	if acc := closureAcceptanceState(t, env, wd2.AcceptanceID); acc.Status != shared.AcceptanceWithdrawn {
		t.Fatalf("withdraw leftover card = %+v", acc)
	}
	if got := closureCardStatus(t, env, wd2.RoomID, wd2.AcceptanceID); got != shared.CardWithdrawn {
		t.Fatalf("withdraw leftover card projection = %q", got)
	}

	// B2: duplicate + replacement target. While the peer card is pending the old
	// requirement stays accepting even though supersededBy names a different
	// requirement; the last pending card then cancels the old requirement. The
	// replacement requirement is untouched throughout.
	reqPeer := closureRequirement(t, env, leaderA, projectID, "B2-重复替代旧需求")
	reqRepl := closureRequirement(t, env, leaderA, projectID, "B2-替代新需求")
	replBefore := closureRequirementState(t, env, reqRepl)
	reqPeer2 := closureRequirement(t, env, leaderA, projectID, "B2-重复替代旧需求二")
	p1 := closureSubmit(t, env, leaderA, reqPeer, "重复一", "go test ./...", "feat/b2", []string{"PR #44"})
	p2 := closureSubmitPeer(t, env, leaderA, reqPeer, reqPeer2, "重复二")
	first, err := env.app.BossSupersedeAcceptance(ctx, p1.AcceptanceID, shared.AcceptanceSupersedeInput{
		Reason: "由新需求替代（先收一张）", SupersededBy: reqRepl,
	})
	if err != nil {
		t.Fatalf("supersede p1 with replacement: %v", err)
	}
	if first.Requirement.Status != shared.RequirementAccepting || first.Requirement.ClosedAt != "" {
		t.Fatalf("old requirement after superseding one of two cards with replacement = %+v, want accepting", first.Requirement)
	}
	if acc := closureAcceptanceState(t, env, p1.AcceptanceID); acc.Status != shared.AcceptanceSuperseded {
		t.Fatalf("p1 acceptance = %+v", acc)
	}
	second, err := env.app.BossSupersedeAcceptance(ctx, p2.AcceptanceID, shared.AcceptanceSupersedeInput{
		Reason: "由新需求替代（收最后一张）", SupersededBy: reqRepl,
	})
	if err != nil {
		t.Fatalf("supersede p2 with replacement: %v", err)
	}
	if second.Requirement.Status != shared.RequirementCancelled || second.Requirement.ClosedAt == "" {
		t.Fatalf("old requirement after superseding last pending card = %+v, want cancelled", second.Requirement)
	}
	replAfter := closureRequirementState(t, env, reqRepl)
	if replAfter.Status != replBefore.Status || replAfter.ClosedAt != replBefore.ClosedAt {
		t.Fatalf("replacement requirement mutated: before=%+v after=%+v", replBefore, replAfter)
	}

	// B2 same-requirement target (duplicate card pointing at its own requirement)
	// behaves identically: stays accepting while peer pending, cancels last.
	reqSelf := closureRequirement(t, env, leaderA, projectID, "B2-同需求重复替代")
	reqSelfPeer := closureRequirement(t, env, leaderA, projectID, "B2-同需求重复替代同伴")
	self1 := closureSubmit(t, env, leaderA, reqSelf, "自身重复一", "go test ./...", "feat/b2-self", []string{"PR #45"})
	self2 := closureSubmitPeer(t, env, leaderA, reqSelf, reqSelfPeer, "自身重复二")
	selfFirst, err := env.app.BossSupersedeAcceptance(ctx, self1.AcceptanceID, shared.AcceptanceSupersedeInput{
		Reason: "同需求重复收尾", SupersededBy: reqSelf,
	})
	if err != nil || selfFirst.Requirement.Status != shared.RequirementAccepting {
		t.Fatalf("self-target supersede first = %+v err=%v, want accepting", selfFirst.Requirement, err)
	}
	selfSecond, err := env.app.BossSupersedeAcceptance(ctx, self2.AcceptanceID, shared.AcceptanceSupersedeInput{
		Reason: "同需求重复收尾", SupersededBy: reqSelf,
	})
	if err != nil || selfSecond.Requirement.Status != shared.RequirementCancelled || selfSecond.Requirement.ClosedAt == "" {
		t.Fatalf("self-target supersede last = %+v err=%v, want cancelled", selfSecond.Requirement, err)
	}

	// B1+B2 terminal + peer + replacement: an accepted requirement stays
	// terminal even while superseding one card with a replacement target and
	// another submitted peer still remains.
	reqTermPeer := closureRequirement(t, env, leaderA, projectID, "终态-通过后替代")
	tp1 := closureSubmit(t, env, leaderA, reqTermPeer, "通过卡", "go test ./...", "feat/b2t", []string{"PR #46"})
	tpPeerA := closureRequirement(t, env, leaderA, projectID, "终态-残留同伴A")
	tpPeerB := closureRequirement(t, env, leaderA, projectID, "终态-残留同伴B")
	tp2 := closureSubmitPeer(t, env, leaderA, reqTermPeer, tpPeerA, "残留一")
	tp3 := closureSubmitPeer(t, env, leaderA, reqTermPeer, tpPeerB, "残留二")
	approve(tp1.RoomID, tp1.AcceptanceID, "通过")
	termPeer := closureRequirementState(t, env, reqTermPeer)
	if termPeer.Status != shared.RequirementAccepted || termPeer.ClosedAt == "" {
		t.Fatalf("requirement after approve (terminal+peer) = %+v", termPeer)
	}
	for _, accID := range []string{tp2.AcceptanceID, tp3.AcceptanceID} {
		sup, sErr := env.app.BossSupersedeAcceptance(ctx, accID, shared.AcceptanceSupersedeInput{
			Reason: "已通过，残留卡由新需求替代", SupersededBy: reqRepl,
		})
		if sErr != nil {
			t.Fatalf("supersede leftover %s on terminal requirement: %v", accID, sErr)
		}
		if sup.Requirement.Status != shared.RequirementAccepted || sup.Requirement.ClosedAt != termPeer.ClosedAt {
			t.Fatalf("supersede resurrected terminal requirement with peer+replacement: %+v, want accepted closedAt=%q", sup.Requirement, termPeer.ClosedAt)
		}
	}
}

// ----- B3 regression: H1 supersede must uphold H2's task-truth invariant -----

func TestSupersedeConvergesLinkedTasks(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("B3 收敛 leader")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	newTask := func(reqID, title string) string {
		t.Helper()
		out, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": title})
		if toolErr != nil {
			t.Fatalf("task_create %s: %v", title, toolErr)
		}
		return truthMap(t, out)["id"].(string)
	}
	setTaskStatus := func(taskID, status string) {
		t.Helper()
		if _, toolErr := env.callTool(leaderID, "task_update", map[string]any{"taskId": taskID, "status": status}); toolErr != nil {
			t.Fatalf("task_update %s %s: %v", taskID, status, toolErr)
		}
	}
	assertTask := func(taskID, wantStatus string) {
		t.Helper()
		task, found, err := env.store.GetTask(ctx, taskID)
		if err != nil || !found {
			t.Fatalf("GetTask(%s): found=%v err=%v", taskID, found, err)
		}
		if task.Status != wantStatus {
			t.Fatalf("task %s status = %q, want %q", taskID, task.Status, wantStatus)
		}
	}
	// One converged task: exactly one task.status audit with H2's auto/source
	// fields and the H1 outcome's actor.
	assertTaskAudit := func(reqID, taskID, wantFrom, wantActor string) {
		t.Helper()
		audits := truthAuditDetails(t, env, "task.status", taskID)
		if len(audits) != 1 {
			t.Fatalf("task %s task.status audits = %d, want 1: %#v", taskID, len(audits), audits)
		}
		a := audits[0]
		if a["_actor"] != wantActor || a["status"] != shared.TaskCancelled || a["fromStatus"] != wantFrom ||
			a["auto"] != true || a["source"] != "acceptance" || a["requirementId"] != reqID ||
			a["requirementStatus"] != shared.RequirementCancelled {
			t.Fatalf("task %s converge audit = %#v (want actor=%s from=%s cancelled/acceptance)", taskID, a, wantActor, wantFrom)
		}
	}
	assertConvergedSummary := func(reqID, wantActor string, wantCount int) {
		t.Helper()
		rows := truthAuditDetails(t, env, "requirement.tasks.converged", reqID)
		if len(rows) != 1 {
			t.Fatalf("requirement.tasks.converged for %s = %d, want 1: %#v", reqID, len(rows), rows)
		}
		row := rows[0]
		if row["_actor"] != wantActor || row["auto"] != true || row["source"] != "acceptance" ||
			row["requirementStatus"] != shared.RequirementCancelled || row["changedCount"] != float64(wantCount) {
			t.Fatalf("converged summary for %s = %#v, want actor=%s count=%d", reqID, row, wantActor, wantCount)
		}
	}
	assertNoTaskAudits := func(reqID string, taskIDs ...string) {
		t.Helper()
		for _, taskID := range taskIDs {
			if audits := truthAuditDetails(t, env, "task.status", taskID); len(audits) != 0 {
				t.Fatalf("task %s unexpectedly converged: %#v", taskID, audits)
			}
		}
		if rows := truthAuditDetails(t, env, "requirement.tasks.converged", reqID); len(rows) != 0 {
			t.Fatalf("requirement %s unexpectedly has converged summary: %#v", reqID, rows)
		}
	}

	// 1) Single-card supersede (no replacement): old requirement cancelled;
	// open linked tasks converge to cancelled (backlog/in_progress/blocked), an
	// already-terminal done task is untouched.
	_, reqSingle := truthSetupProjectReq(t, env, leaderID, "b3-single-supersede")
	tBacklog := newTask(reqSingle, "backlog")
	tProgress := newTask(reqSingle, "in-progress")
	setTaskStatus(tProgress, shared.TaskInProgress)
	tBlocked := newTask(reqSingle, "blocked")
	setTaskStatus(tBlocked, shared.TaskBlocked)
	tDone := newTask(reqSingle, "already-done")
	setTaskStatus(tDone, shared.TaskDone)
	singleAcc := closureSubmit(t, env, leaderID, reqSingle, "单卡替代前提交", "go test ./...", "feat/b3-single", []string{"PR #51"})
	singleRes, err := env.app.BossSupersedeAcceptance(ctx, singleAcc.AcceptanceID, shared.AcceptanceSupersedeInput{Reason: "不再验收，取消并收尾任务"})
	if err != nil {
		t.Fatalf("BossSupersedeAcceptance single: %v", err)
	}
	if singleRes.Requirement.Status != shared.RequirementCancelled || singleRes.Requirement.ClosedAt == "" {
		t.Fatalf("single supersede requirement = %+v, want cancelled+closed", singleRes.Requirement)
	}
	assertTask(tBacklog, shared.TaskCancelled)
	assertTask(tProgress, shared.TaskCancelled)
	assertTask(tBlocked, shared.TaskCancelled)
	assertTask(tDone, shared.TaskDone)
	assertTaskAudit(reqSingle, tBacklog, shared.TaskBacklog, shared.BossMemberID)
	assertTaskAudit(reqSingle, tProgress, shared.TaskInProgress, shared.BossMemberID)
	assertTaskAudit(reqSingle, tBlocked, shared.TaskBlocked, shared.BossMemberID)
	if audits := truthAuditDetails(t, env, "task.status", tDone); len(audits) != 0 {
		t.Fatalf("terminal done task got converged audit: %#v", audits)
	}
	assertConvergedSummary(reqSingle, shared.BossMemberID, 3)
	// The H1 outcome audit is still written alongside task convergence.
	if audits := closureAuditsByAction(t, env, singleAcc.AcceptanceID, "acceptance.supersede"); len(audits) != 1 {
		t.Fatalf("supersede outcome audits = %d, want 1", len(audits))
	}

	// 2) Duplicate peer + replacement target via secretary MCP: first supersede
	// keeps the old requirement accepting and must NOT converge tasks; the last
	// pending card cancels it and converges the task with actor=secretary and
	// source=acceptance. Replacement requirement/task are untouched.
	projectDup, reqDup := truthSetupProjectReq(t, env, leaderID, "b3-dup-supersede")
	reqRepl := closureRequirement(t, env, leaderID, projectDup, "b3-replacement")
	dupTask := newTask(reqDup, "dup-open-task")
	replTask := newTask(reqRepl, "replacement-task")
	replBefore := closureRequirementState(t, env, reqRepl)
	secID, _ := env.seedSecretary()
	reqDupExtra := closureRequirement(t, env, leaderID, projectDup, "b3-dup-extra")
	dup1 := closureSubmit(t, env, leaderID, reqDup, "重复一", "go test ./...", "feat/b3-dup", []string{"PR #52"})
	dup2Out, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{reqDup, reqDupExtra},
		"summary":        "重复二", "howVerified": "go test ./...", "branch": "feat/b3-dup", "evidence": []string{"PR #52"},
	})
	if toolErr != nil {
		t.Fatalf("second acceptance_submit: %v", toolErr)
	}
	dup2Map := dup2Out.(map[string]any)
	dup2 := closureSubmission{
		AcceptanceID: dup2Map["acceptanceId"].(string),
		RoomID:       dup2Map["roomId"].(string),
		MessageID:    dup2Map["messageId"].(string),
		Round:        int(dup2Map["round"].(float64)),
	}
	if _, sErr := env.callTool(secID, "acceptance_supersede", map[string]any{
		"acceptanceId": dup1.AcceptanceID, "reason": "由新需求替代（第一张）", "supersededBy": reqRepl,
	}); sErr != nil {
		t.Fatalf("secretary supersede first duplicate: %v", sErr)
	}
	if req := closureRequirementState(t, env, reqDup); req.Status != shared.RequirementAccepting || req.ClosedAt != "" {
		t.Fatalf("requirement after superseding first duplicate = %+v, want accepting", req)
	}
	assertTask(dupTask, shared.TaskBacklog)
	assertNoTaskAudits(reqDup, dupTask)

	if _, sErr := env.callTool(secID, "acceptance_supersede", map[string]any{
		"acceptanceId": dup2.AcceptanceID, "reason": "由新需求替代（最后一张）", "supersededBy": reqRepl,
	}); sErr != nil {
		t.Fatalf("secretary supersede last duplicate: %v", sErr)
	}
	if req := closureRequirementState(t, env, reqDup); req.Status != shared.RequirementCancelled || req.ClosedAt == "" {
		t.Fatalf("requirement after superseding last duplicate = %+v, want cancelled+closed", req)
	}
	assertTask(dupTask, shared.TaskCancelled)
	assertTaskAudit(reqDup, dupTask, shared.TaskBacklog, secID)
	assertConvergedSummary(reqDup, secID, 1)
	// Replacement requirement and its task are not mutated or converged.
	assertTask(replTask, shared.TaskBacklog)
	if audits := truthAuditDetails(t, env, "task.status", replTask); len(audits) != 0 {
		t.Fatalf("replacement task got converged audit: %#v", audits)
	}
	if replAfter := closureRequirementState(t, env, reqRepl); replAfter.Status != replBefore.Status || replAfter.ClosedAt != replBefore.ClosedAt {
		t.Fatalf("replacement requirement mutated: before=%+v after=%+v", replBefore, replAfter)
	}

	// 3) Reject / withdraw to non-terminal open|accepting do not converge tasks.
	_, reqReject := truthSetupProjectReq(t, env, leaderID, "b3-reject-no-converge")
	rejectTask := newTask(reqReject, "reject-open-task")
	rejAcc := closureSubmit(t, env, leaderID, reqReject, "待打回", "go test ./...", "feat/b3-rej", []string{"PR #53"})
	if _, err := env.app.BossRejectAcceptance(ctx, rejAcc.AcceptanceID, shared.AcceptanceRejectInput{Reason: "返工"}); err != nil {
		t.Fatalf("BossRejectAcceptance non-terminal: %v", err)
	}
	if req := closureRequirementState(t, env, reqReject); req.Status != shared.RequirementOpen {
		t.Fatalf("requirement after reject = %+v, want open", req)
	}
	assertTask(rejectTask, shared.TaskBacklog)
	assertNoTaskAudits(reqReject, rejectTask)

	projectWd, reqWithdraw := truthSetupProjectReq(t, env, leaderID, "b3-withdraw-no-converge")
	reqWithdrawPeer := closureRequirement(t, env, leaderID, projectWd, "b3-withdraw-peer")
	withdrawTask := newTask(reqWithdraw, "withdraw-open-task")
	wd1 := closureSubmit(t, env, leaderID, reqWithdraw, "撤回一", "go test ./...", "feat/b3-wd", []string{"PR #54"})
	wd2Out, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementIds": []string{reqWithdraw, reqWithdrawPeer},
		"summary":        "撤回二", "howVerified": "go test ./...", "branch": "feat/b3-wd", "evidence": []string{"PR #54"},
	})
	if toolErr != nil {
		t.Fatalf("second acceptance_submit: %v", toolErr)
	}
	wd2Map := wd2Out.(map[string]any)
	wd2 := closureSubmission{
		AcceptanceID: wd2Map["acceptanceId"].(string),
		RoomID:       wd2Map["roomId"].(string),
		MessageID:    wd2Map["messageId"].(string),
		Round:        int(wd2Map["round"].(float64)),
	}
	if _, wErr := env.callTool(leaderID, "acceptance_withdraw", map[string]any{"acceptanceId": wd1.AcceptanceID}); wErr != nil {
		t.Fatalf("withdraw first: %v", wErr)
	}
	if req := closureRequirementState(t, env, reqWithdraw); req.Status != shared.RequirementAccepting {
		t.Fatalf("requirement after first withdraw = %+v, want accepting", req)
	}
	assertTask(withdrawTask, shared.TaskBacklog)
	assertNoTaskAudits(reqWithdraw, withdrawTask)
	if _, wErr := env.callTool(leaderID, "acceptance_withdraw", map[string]any{"acceptanceId": wd2.AcceptanceID}); wErr != nil {
		t.Fatalf("withdraw last: %v", wErr)
	}
	if req := closureRequirementState(t, env, reqWithdraw); req.Status != shared.RequirementOpen {
		t.Fatalf("requirement after last withdraw = %+v, want open", req)
	}
	assertTask(withdrawTask, shared.TaskBacklog)
	assertNoTaskAudits(reqWithdraw, withdrawTask)
}

// ----- LEAD-08: acceptance cards are subordinate to the requirement state machine -----

// A requirement that becomes terminal owns no pending acceptance card: Boss
// cancel resolves every submitted card as superseded (the existing "no longer
// applicable" outcome) in the same transaction, preserving the requirement's
// terminal status/closedAt, while already-resolved cards stay untouched.
func TestBossCancelRequirementFinalizesPendingAcceptances(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("取消收尾 leader")
	projectID := closureProject(t, env, leaderID, "取消收尾项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "取消收尾需求")

	already := closureSubmit(t, env, leaderID, reqID, "已打回卡", "go test ./...", "feat/cancel", []string{"commit:dddddddddddddddddddddddddddddddddddddddd"})
	if _, err := env.app.BossRejectAcceptance(ctx, already.AcceptanceID, shared.AcceptanceRejectInput{Reason: "先打回"}); err != nil {
		t.Fatalf("reject before cancel: %v", err)
	}
	// A pending peer card: resubmitting the same requirement set would reuse the
	// rejected card above, so link a second requirement to keep a separate
	// pending card (and the rejected card resolved) for the cancel.
	reqPeer := closureRequirement(t, env, leaderID, projectID, "取消收尾同伴")
	pending := closureSubmitPeer(t, env, leaderID, reqID, reqPeer, "待收尾卡")

	cancelled, err := env.app.BossCancelRequirement(ctx, reqID, "需求作废")
	if err != nil {
		t.Fatalf("BossCancelRequirement: %v", err)
	}
	if cancelled.Status != shared.RequirementCancelled || cancelled.ClosedAt == "" {
		t.Fatalf("cancel result = %+v", cancelled)
	}
	cancelledAt := cancelled.ClosedAt

	for _, sub := range []closureSubmission{pending} {
		card := closureAcceptanceState(t, env, sub.AcceptanceID)
		if card.Status != shared.AcceptanceSuperseded || card.ResolvedAt == "" {
			t.Fatalf("card %s after cancel = %+v, want superseded", sub.AcceptanceID, card)
		}
		if room := closureRoomState(t, env, sub.RoomID); room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
			t.Fatalf("leader room %s after cancel = %+v, want open", sub.RoomID, room)
		}
		audits := closureAuditsByAction(t, env, sub.AcceptanceID, "acceptance.supersede")
		if len(audits) != 1 {
			t.Fatalf("card %s supersede audits = %d, want 1", sub.AcceptanceID, len(audits))
		}
		detail := closureDetail(t, audits[0])
		if detail["auto"] != true || detail["source"] != "requirement.cancel" ||
			detail["requirementStatus"] != shared.RequirementCancelled || detail["reason"] != "requirement cancelled" {
			t.Fatalf("card %s supersede detail = %#v", sub.AcceptanceID, detail)
		}
	}
	if card := closureAcceptanceState(t, env, already.AcceptanceID); card.Status != shared.AcceptanceRejected {
		t.Fatalf("already rejected card changed by cancel: %+v", card)
	}

	// Idempotent cancel: no further card/requirement writes or audits.
	supersedeCount := func() int {
		var n int
		if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, "acceptance.supersede").Scan(&n); err != nil {
			t.Fatalf("count supersede audits: %v", err)
		}
		return n
	}
	before := supersedeCount()
	if _, err := env.app.BossCancelRequirement(ctx, reqID, "再取消一次"); err != nil {
		t.Fatalf("second cancel: %v", err)
	}
	if after := supersedeCount(); after != before {
		t.Fatalf("second cancel wrote supersede audits: %d -> %d", before, after)
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementCancelled || req.ClosedAt != cancelledAt {
		t.Fatalf("second cancel changed requirement: %+v", req)
	}

	// Approving one of the auto-superseded cards is refused without writes.
	if _, err := env.app.BossApproveAcceptance(ctx, pending.AcceptanceID, shared.AcceptanceApproveInput{}); err == nil {
		t.Fatalf("approve on auto-superseded card succeeded")
	}
	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementCancelled || req.ClosedAt != cancelledAt {
		t.Fatalf("approve after cancel changed requirement: %+v", req)
	}
}

// The legacy acceptance-room decision path applies the same terminal guard:
// an approve on a terminal requirement is refused, preserves the requirement
// and closes the card as superseded instead of resurrecting the requirement.
func TestAcceptanceRoomApproveTerminalRequirementRefused(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("旧房终态守卫 leader")
	projectID := closureProject(t, env, leaderID, "旧房终态守卫项目")
	reqID := closureRequirement(t, env, leaderID, projectID, "旧房终态守卫需求")
	acc := closureSubmit(t, env, leaderID, reqID, "旧房残留卡", "go test ./...", "feat/room-terminal",
		[]string{"commit:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	closedAt := "2026-12-19T08:00:00Z"
	if err := env.store.SetRequirementStatus(ctx, reqID, shared.RequirementCancelled, closedAt, nowString()); err != nil {
		t.Fatalf("fixture set requirement cancelled: %v", err)
	}

	data, _ := json.Marshal(shared.DecisionData{RefMessageID: acc.AcceptanceID, Decision: shared.DecisionApproved, Note: "不该通过"})
	if _, err := env.app.BossSendMessage(ctx, acc.RoomID, shared.BossMessageInput{Kind: shared.MessageDecision, Data: data}); err == nil {
		t.Fatalf("room approve on terminal requirement succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict ||
		e.Message != "requirement is already closed or accepted" || e.Hint == "" {
		t.Fatalf("room approve terminal error = %v", err)
	}

	if req := closureRequirementState(t, env, reqID); req.Status != shared.RequirementCancelled || req.ClosedAt != closedAt {
		t.Fatalf("room approve changed terminal requirement: %+v", req)
	}
	if card := closureAcceptanceState(t, env, acc.AcceptanceID); card.Status != shared.AcceptanceSuperseded {
		t.Fatalf("room approve leftover card = %+v, want superseded", card)
	}
	if room := closureRoomState(t, env, acc.RoomID); room.Kind != shared.RoomLeader || room.Status != shared.RoomOpen {
		t.Fatalf("room approve leader room = %+v, want open", room)
	}
	var messages int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE room_id = ?`, acc.RoomID).Scan(&messages); err != nil {
		t.Fatalf("count room messages: %v", err)
	}
	if messages != 1 {
		t.Fatalf("room messages after refused approve = %d, want only the acceptance card", messages)
	}
}
