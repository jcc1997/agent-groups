package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

func t6InsertApprovalCard(t *testing.T, e *m7Env, roomID, authorID, title string) shared.Message {
	t.Helper()
	latest, err := e.store.LatestSeq(e.ctx, roomID, "")
	if err != nil {
		t.Fatalf("latest seq for approval card: %v", err)
	}
	card := shared.Message{
		ID: id.New("msg"), RoomID: roomID, Seq: latest + 1,
		AuthorID: authorID, AuthorKind: shared.AuthorLeader,
		Content: shared.TextContent(title), Kind: shared.MessageApprovalRequest,
		Data: json.RawMessage(`{}`), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
	}
	if err := e.store.InsertMessage(e.ctx, card); err != nil {
		t.Fatalf("insert approval card: %v", err)
	}
	return card
}

func t6AssertDecisionView(t *testing.T, label string, m map[string]any, cosID string, wantBossMarker bool) {
	t.Helper()
	if m == nil {
		t.Fatalf("%s: missing message", label)
	}
	if m["authorId"] != cosID || m["authorKind"] != shared.AuthorCoS {
		t.Fatalf("%s: author = %v/%v, want cos %s", label, m["authorId"], m["authorKind"], cosID)
	}
	_, hasMarker := m["bossAuthored"]
	if wantBossMarker {
		if m["bossAuthored"] != true {
			t.Fatalf("%s: bossAuthored = %v, want true", label, m["bossAuthored"])
		}
		return
	}
	if hasMarker {
		t.Fatalf("%s: leaked bossAuthored: %v", label, m)
	}
}

func TestT6BossDecisionAsCoSInTeamRooms(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	niuma, office := e.createNiuma(leader, "阿牛")
	cosID, _ := e.seedCoS()

	// Leader-room approval card: Boss HTTP decision stores a CoS-authored
	// decision message with durable bossAuthored and Boss audit actor.
	leaderCard := t6InsertApprovalCard(t, e, leaderRoom, leader, "审批卡")
	leaderData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: leaderCard.ID, Decision: shared.DecisionApproved, Note: "领导室同意",
	})
	dec, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: leaderData, ClientRequestID: "t6-dec-leader-idem",
	})
	if err != nil {
		t.Fatalf("boss leader-room decision: %v", err)
	}
	if dec.AuthorID != cosID || dec.AuthorKind != shared.AuthorCoS || !dec.BossAuthored {
		t.Fatalf("leader decision returned = author %s/%s marker=%v, want cos %s/true",
			dec.AuthorID, dec.AuthorKind, dec.BossAuthored, cosID)
	}
	stored, found, serr := e.store.GetMessage(e.ctx, dec.ID)
	if serr != nil || !found || stored.AuthorID != cosID || stored.AuthorKind != shared.AuthorCoS || !stored.BossAuthored {
		t.Fatalf("stored leader decision = %+v found=%v err=%v", stored, found, serr)
	}
	// Idempotent replay scoped to the original Boss clientRequestId returns the
	// same CoS-authored decision without inserting another message or audit.
	replay, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: leaderData, ClientRequestID: "t6-dec-leader-idem",
	})
	if err != nil || replay.ID != dec.ID || replay.AuthorID != cosID || replay.AuthorKind != shared.AuthorCoS || !replay.BossAuthored {
		t.Fatalf("idempotent leader decision = %+v err=%v, want same %s", replay, err, dec.ID)
	}
	var auditActor, auditDetail string
	if err := e.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'decision' AND target = ? ORDER BY id DESC LIMIT 1`, leaderCard.ID).Scan(&auditActor, &auditDetail); err != nil {
		t.Fatalf("read leader decision audit: %v", err)
	}
	if auditActor != shared.BossMemberID || !strings.Contains(auditDetail, `"bossAuthored":true`) ||
		!strings.Contains(auditDetail, cosID) || !strings.Contains(auditDetail, dec.ID) {
		t.Fatalf("leader decision audit actor=%q detail=%s", auditActor, auditDetail)
	}
	var decisionCount int
	if err := e.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'decision' AND target = ?`, leaderCard.ID).Scan(&decisionCount); err != nil || decisionCount != 1 {
		t.Fatalf("leader decision audits = %d err=%v, want 1", decisionCount, err)
	}

	// Boss and CoS views retain the marker; Leader view strips it completely.
	bossPage, perr := e.app.ListMessagesPage(e.ctx, leaderRoom, "", 0, 100)
	if perr != nil {
		t.Fatalf("boss page leader decision: %v", perr)
	}
	foundBoss := false
	for _, m := range bossPage.Messages {
		if m.ID == dec.ID {
			foundBoss = true
			if m.AuthorID != cosID || m.AuthorKind != shared.AuthorCoS || !m.BossAuthored {
				t.Fatalf("boss page leader decision = %+v", m)
			}
		}
	}
	if !foundBoss {
		t.Fatalf("boss page missing leader decision %s", dec.ID)
	}
	cosView := t6MessageIn(t6ReadMessages(t, e, cosID, map[string]any{"roomId": leaderRoom}), dec.ID)
	t6AssertDecisionView(t, "cos leader decision view", cosView, cosID, true)
	leaderView := t6MessageIn(t6ReadMessages(t, e, leader, map[string]any{"roomId": leaderRoom}), dec.ID)
	t6AssertDecisionView(t, "leader decision view", leaderView, cosID, false)
	leaderRaw, _ := json.Marshal(leaderView)
	t6NoBossTrace(t, "leader decision view", string(leaderRaw))
	env := t6WaitEnvelope(t, e, leader, "领导室同意")
	if !strings.Contains(env, cosID) {
		t.Fatalf("leader decision envelope missing cos author %s:\n%s", cosID, env)
	}
	t6NoBossTrace(t, "leader decision envelope", env)

	// Office-room approval card: Boss decision is not blocked by missing Boss
	// membership, is authored as CoS, and Niuma's room_read sees no Boss trace.
	officeCard := t6InsertApprovalCard(t, e, office, leader, "办公室审批卡")
	officeData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: officeCard.ID, Decision: shared.DecisionApproved, Note: "办公室同意",
	})
	officeDec, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: officeData, Mentions: []string{niuma},
	})
	if err != nil {
		t.Fatalf("boss office decision: %v", err)
	}
	if officeDec.AuthorID != cosID || officeDec.AuthorKind != shared.AuthorCoS || !officeDec.BossAuthored {
		t.Fatalf("office decision returned = author %s/%s marker=%v, want cos %s/true",
			officeDec.AuthorID, officeDec.AuthorKind, officeDec.BossAuthored, cosID)
	}
	officeStored, found, serr := e.store.GetMessage(e.ctx, officeDec.ID)
	if serr != nil || !found || officeStored.AuthorID != cosID || officeStored.AuthorKind != shared.AuthorCoS || !officeStored.BossAuthored {
		t.Fatalf("stored office decision = %+v found=%v err=%v", officeStored, found, serr)
	}
	niumaView := t6MessageIn(t6ReadMessages(t, e, niuma, map[string]any{"roomId": office, "afterSeq": 0}), officeDec.ID)
	t6AssertDecisionView(t, "niuma office decision view", niumaView, cosID, false)
	niumaRaw, _ := json.Marshal(niumaView)
	t6NoBossTrace(t, "niuma office decision view", string(niumaRaw))
	leaderOfficeView := t6MessageIn(t6ReadMessages(t, e, leader, map[string]any{"roomId": office, "afterSeq": 0}), officeDec.ID)
	t6AssertDecisionView(t, "leader office decision view", leaderOfficeView, cosID, false)
	leaderOfficeRaw, _ := json.Marshal(leaderOfficeView)
	t6NoBossTrace(t, "leader office decision view", string(leaderOfficeRaw))
	officeEnv := t6WaitEnvelope(t, e, niuma, "办公室同意")
	if !strings.Contains(officeEnv, cosID) {
		t.Fatalf("niuma office decision envelope missing cos author %s:\n%s", cosID, officeEnv)
	}
	t6NoBossTrace(t, "niuma office decision envelope", officeEnv)
	cosOfficeView := t6MessageIn(t6ReadMessages(t, e, cosID, map[string]any{"roomId": office}), officeDec.ID)
	t6AssertDecisionView(t, "cos office decision view", cosOfficeView, cosID, true)

}

func TestT6BossAcceptanceDecisionInLeaderRoomUsesCoSIdentity(t *testing.T) {
	env := newAppEnvWindow(t, 80*time.Millisecond)
	ctx := context.Background()
	leaderID, _, leaderRoomID := env.createLeader("Leader")
	cosID, _ := env.seedCoS()
	projectID := closureProject(t, env, leaderID, "T6 验收身份项目")
	reqID := closureIssue(t, env, leaderID, projectID, "T6 验收身份 issue")
	acc := closureSubmit(t, env, leaderID, reqID, "验收通过", "go test ./...", "feat/t6-decision", []string{"commit:1234567"})
	if acc.RoomID != leaderRoomID {
		t.Fatalf("acceptance room = %s, want leader room %s", acc.RoomID, leaderRoomID)
	}
	decisionData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: acc.AcceptanceID, Decision: shared.DecisionApproved, Note: "验收通过，CoS 身份",
	})
	msg, err := env.app.BossSendMessage(ctx, leaderRoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: decisionData,
	})
	if err != nil {
		t.Fatalf("boss acceptance decision in leader room: %v", err)
	}
	if msg.ID != acc.AcceptanceID {
		t.Fatalf("acceptance decision returned message %s, want updated card %s", msg.ID, acc.AcceptanceID)
	}
	card, found, serr := env.store.GetMessage(ctx, acc.AcceptanceID)
	if serr != nil || !found {
		t.Fatalf("read updated acceptance card: found=%v err=%v", found, serr)
	}
	data := cardDataMap(card.Data)
	if data["decision"] != shared.DecisionApproved || data["note"] != "验收通过，CoS 身份" || data["decidedBy"] != cosID {
		t.Fatalf("updated acceptance card data = %#v, want decidedBy CoS %s", data, cosID)
	}
	decorated := acceptanceMessageByID(t, env, leaderRoomID, acc.AcceptanceID)
	if decorated.Card == nil || decorated.Card.Status != shared.CardApproved || decorated.Card.Note != "验收通过，CoS 身份" {
		t.Fatalf("updated acceptance card projection = %+v", decorated.Card)
	}
	// Audit actor remains Boss; detail records the Boss-authored CoS identity.
	var auditActor, auditDetail string
	if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'decision' AND target = ? ORDER BY id DESC LIMIT 1`, acc.AcceptanceID).Scan(&auditActor, &auditDetail); err != nil {
		t.Fatalf("read acceptance decision audit: %v", err)
	}
	if auditActor != shared.BossMemberID || !strings.Contains(auditDetail, `"bossAuthored":true`) || !strings.Contains(auditDetail, cosID) {
		t.Fatalf("acceptance decision audit actor=%q detail=%s", auditActor, auditDetail)
	}
	// Leader room_read sees no Boss marker/trace on the updated card.
	roomRead, toolErr := env.callToolFull(leaderID, "room_read", map[string]any{"roomId": leaderRoomID, "afterSeq": 0})
	if toolErr != nil {
		t.Fatalf("leader room_read updated acceptance card: %v", toolErr)
	}
	readMap, _ := roomRead.(map[string]any)
	readMsgs, _ := readMap["messages"].([]any)
	var cardView map[string]any
	for _, item := range readMsgs {
		m, _ := item.(map[string]any)
		if m["id"] == acc.AcceptanceID {
			cardView = m
			break
		}
	}
	if cardView == nil {
		t.Fatalf("leader room_read missing acceptance card: %v", roomRead)
	}
	rawCard, _ := json.Marshal(cardView)
	t6NoBossTrace(t, "leader room_read acceptance card", string(rawCard))
	if strings.Contains(string(rawCard), shared.BossMemberID) {
		t.Fatalf("leader room_read leaked Boss id decidedBy: %s", rawCard)
	}
	cardViewData, _ := cardView["data"].(map[string]any)
	if cardViewData["decidedBy"] != cosID {
		t.Fatalf("leader room_read acceptance decidedBy = %v, want CoS %s", cardViewData["decidedBy"], cosID)
	}
}
