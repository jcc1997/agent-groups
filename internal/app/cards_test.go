package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func (e *m7Env) messagePage(roomID string) shared.MessagePage {
	e.t.Helper()
	page, err := e.app.ListMessagesPage(e.ctx, roomID, "", 0, 100)
	if err != nil {
		e.t.Fatalf("ListMessagesPage %s: %v", roomID, err)
	}
	return page
}

func (e *m7Env) postApproval(leaderID, roomID, action, summary, risk string, options []string) shared.Message {
	e.t.Helper()
	data := map[string]any{"action": action, "summary": summary, "risk": risk}
	if options != nil {
		data["options"] = options
	}
	out, serr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": shared.MessageApprovalRequest, "text": summary, "data": data}},
	})
	if serr != nil {
		e.t.Fatalf("leader room_say approval card: %v", serr)
	}
	msgs, _ := out["messages"].([]any)
	first, _ := msgs[0].(map[string]any)
	raw, _ := json.Marshal(first)
	var msg shared.Message
	_ = json.Unmarshal(raw, &msg)
	return msg
}

func TestM7ApprovalCardsMultiplePendingDerivedState(t *testing.T) {
	e := newM7Env(t)
	leaderID, roomID := e.createLeader("Leader A")

	card1 := e.postApproval(leaderID, roomID, "修改构建脚本", "需要修改 deploy.sh 的发布参数", "低：只影响 staging", []string{"allow", "deny"})
	if card1.Card == nil {
		t.Fatalf("room_say response missing card projection")
	}
	c := card1.Card
	if c.Kind != shared.CardApproval || c.ID != card1.ID || c.Status != shared.CardPending {
		t.Fatalf("approval card = %+v", c)
	}
	if c.Title != "修改构建脚本" || c.Why != "需要修改 deploy.sh 的发布参数" || c.Risk != "低：只影响 staging" || len(c.Options) != 2 {
		t.Fatalf("approval card fields = %+v", c)
	}

	// CR-004: multiple unresolved cards in the same room/leader are allowed
	// (no one-pending rule, no TODO_EXISTS).
	card2 := e.postApproval(leaderID, roomID, "只读访问导出目录", "对账需要读取工作区外目录", "低：只读", nil)
	if card2.Card == nil || card2.Card.ID != card2.ID {
		t.Fatalf("second approval card = %+v", card2.Card)
	}

	// Read path carries the same derived projection for both cards.
	page := e.messagePage(roomID)
	cardsByID := map[string]*shared.Card{}
	for i := range page.Messages {
		if page.Messages[i].Card != nil {
			cardsByID[page.Messages[i].ID] = page.Messages[i].Card
		}
	}
	if len(cardsByID) != 2 || cardsByID[card1.ID].Status != shared.CardPending || cardsByID[card2.ID].Status != shared.CardPending {
		t.Fatalf("room cards = %+v", cardsByID)
	}

	pending, err := e.app.PendingCards(e.ctx, leaderID)
	if err != nil {
		t.Fatalf("PendingCards: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("pending cards = %d, want 2 (%+v)", len(pending), pending)
	}

	// Decide only card1: its derived status becomes approved, card2 stays pending.
	before := e.app.Bus().LastID()
	e.bossDecide(roomID, card1.ID, shared.DecisionApproved)
	page = e.messagePage(roomID)
	cardsByID = map[string]*shared.Card{}
	for i := range page.Messages {
		if page.Messages[i].Card != nil {
			cardsByID[page.Messages[i].ID] = page.Messages[i].Card
		}
	}
	if cardsByID[card1.ID].Status != shared.CardApproved {
		t.Fatalf("card1 status = %s, want approved", cardsByID[card1.ID].Status)
	}
	if cardsByID[card2.ID].Status != shared.CardPending {
		t.Fatalf("card2 status = %s, want pending (only target card changes)", cardsByID[card2.ID].Status)
	}
	evs := e.eventTypesSince(before)
	if len(evs["message.updated"]) != 1 {
		t.Fatalf("message.updated events = %d, want 1", len(evs["message.updated"]))
	}
	var updated struct {
		RoomID  string         `json:"roomId"`
		Message shared.Message `json:"message"`
	}
	_ = json.Unmarshal(evs["message.updated"][0], &updated)
	if updated.RoomID != roomID || updated.Message.ID != card1.ID || updated.Message.Card == nil || updated.Message.Card.Status != shared.CardApproved {
		t.Fatalf("message.updated payload = %+v", updated)
	}
	if len(evs["todo.created"]) != 0 || len(evs["todo.updated"]) != 0 {
		t.Fatalf("decision emitted todo events: %v", evs)
	}

	// The canonical messages row is NOT mutated in place (card stays derived).
	stored, found, err := e.store.GetMessage(e.ctx, card1.ID)
	if err != nil || !found {
		t.Fatalf("get card message: %v", err)
	}
	if stored.Card != nil {
		t.Fatalf("messages row must not persist the card projection")
	}
	if strings.Contains(string(stored.Data), `"card"`) {
		t.Fatalf("messages data must not store a card field: %s", stored.Data)
	}

	// pending_cards now only contains card2.
	pending, _ = e.app.PendingCards(e.ctx, leaderID)
	if len(pending) != 1 || pending[0].ID != card2.ID {
		t.Fatalf("pending cards after decide = %+v", pending)
	}

	// Deciding the same card again is a conflict; card2 can still be rejected.
	if _, err := e.app.BossSendMessage(e.ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: json.RawMessage(`{"refMessageId":"` + card1.ID + `","decision":"approved"}`),
	}); err == nil {
		t.Fatalf("second decision on card1 should conflict")
	}
	e.bossDecide(roomID, card2.ID, shared.DecisionRejected)
	page = e.messagePage(roomID)
	for _, m := range page.Messages {
		if m.ID == card2.ID && (m.Card == nil || m.Card.Status != shared.CardRejected) {
			t.Fatalf("card2 status = %+v, want rejected", m.Card)
		}
	}
	pending, _ = e.app.PendingCards(e.ctx, leaderID)
	if len(pending) != 0 {
		t.Fatalf("pending cards after both decided = %+v", pending)
	}
}

func TestM7NoticeAndAcceptanceCardProjection(t *testing.T) {
	e := newM7Env(t)
	leaderID, roomID := e.createLeader("Leader A")

	// notice card: no status, text/title from message text.
	out, serr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": shared.MessageNotice, "text": "本周五封版"}},
	})
	if serr != nil {
		t.Fatalf("notice room_say: %v", serr)
	}
	msgs, _ := out["messages"].([]any)
	noticeJSON, _ := json.Marshal(msgs[0])
	var noticeMsg shared.Message
	_ = json.Unmarshal(noticeJSON, &noticeMsg)
	if noticeMsg.Card == nil || noticeMsg.Card.Kind != shared.CardNotice || noticeMsg.Card.Status != "" || noticeMsg.Card.Text != "本周五封版" || noticeMsg.Card.ID != noticeMsg.ID {
		t.Fatalf("notice card = %+v", noticeMsg.Card)
	}

	// acceptance card: pending -> approved, fields from acceptance + requirement title.
	now := nowString()
	proj := shared.Project{ID: "proj-c", Name: "P", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	_ = e.store.CreateProject(e.ctx, proj)
	req := shared.Requirement{ID: "req-c", ProjectID: proj.ID, Title: "支付对账", OwnerAgentID: leaderID, Status: shared.RequirementOpen, CreatedAt: now, UpdatedAt: now}
	_ = e.store.CreateRequirement(e.ctx, req)
	accOut, serr := e.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": req.ID, "summary": "已完成", "howVerified": "单测", "evidence": []string{"cmd:go test"},
		"knownLimits": "仅内网", "branch": "feat/acc",
	})
	if serr != nil {
		t.Fatalf("acceptance_submit: %v", serr)
	}
	accRoom := accOut["roomId"].(string)
	cardID := accOut["acceptanceId"].(string)

	page := e.messagePage(accRoom)
	var c *shared.Card
	for _, m := range page.Messages {
		if m.ID == cardID && m.Card != nil {
			c = m.Card
		}
	}
	if c == nil {
		t.Fatalf("acceptance card %s not projected in leader room messages = %+v", cardID, page.Messages)
	}
	if c.Kind != shared.CardAcceptance || c.Status != shared.CardPending || c.ID != cardID {
		t.Fatalf("acceptance card = %+v", c)
	}
	if c.RequirementID != req.ID || c.Summary != "已完成" || c.HowVerified != "单测" || c.KnownLimits != "仅内网" || c.Branch != "feat/acc" || c.Round != 1 {
		t.Fatalf("acceptance card fields = %+v", c)
	}
	if c.Title != "验收：支付对账" {
		t.Fatalf("acceptance card title = %q", c.Title)
	}
	if len(c.Evidence) != 1 || c.Evidence[0] != "cmd:go test" {
		t.Fatalf("acceptance evidence = %+v", c.Evidence)
	}

	// PendingCards includes the submitted acceptance card.
	pending, _ := e.app.PendingCards(e.ctx, leaderID)
	hasAcc := false
	for _, p := range pending {
		if p.Kind == shared.CardAcceptance && p.ID == cardID && p.Status == shared.CardPending {
			hasAcc = true
		}
	}
	if !hasAcc {
		t.Fatalf("acceptance card missing from pending cards: %+v", pending)
	}

	before := e.app.Bus().LastID()
	rejectData, _ := json.Marshal(shared.DecisionData{
		RefMessageID: cardID, Decision: shared.DecisionRejected, Note: "请补充边界用例",
	})
	if _, err := e.app.BossSendMessage(e.ctx, accRoom, shared.BossMessageInput{
		Kind: shared.MessageDecision, Data: rejectData,
	}); err != nil {
		t.Fatalf("boss decide reject acceptance: %v", err)
	}
	page = e.messagePage(accRoom)
	var rejected *shared.Card
	for _, m := range page.Messages {
		if m.ID == cardID && m.Card != nil {
			rejected = m.Card
		}
	}
	if rejected == nil || rejected.Status != shared.CardRejected || rejected.Note != "请补充边界用例" {
		t.Fatalf("acceptance card after reject = %+v", rejected)
	}
	evs := e.eventTypesSince(before)
	if len(evs["message.updated"]) != 1 {
		t.Fatalf("acceptance reject message.updated = %d", len(evs["message.updated"]))
	}
}

func TestM7MeetingRequestCardStatusFlow(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, _ := e.createLeader("Leader B")
	_, _ = e.seedSecretary()

	res, serr := e.callTool(leaderA, "meeting_request", map[string]any{
		"title": "Q4 发布对齐", "agenda": "1) 范围 2) 时间", "participantIds": []string{leaderB},
	})
	if serr != nil {
		t.Fatalf("meeting_request: %v", serr)
	}
	meetingID := res["meetingId"].(string)
	if res["status"] != shared.MeetingRequested {
		t.Fatalf("meeting_request status = %v", res["status"])
	}

	// Request card exists in the leader room; no room created, no site change.
	page := e.messagePage(roomA)
	var cardMsg *shared.Message
	for i := range page.Messages {
		if page.Messages[i].Kind == shared.MessageMeetingRequest {
			cardMsg = &page.Messages[i]
		}
	}
	if cardMsg == nil || cardMsg.Card == nil {
		t.Fatalf("meeting_request card missing from leader room: %+v", page.Messages)
	}
	mc := cardMsg.Card
	if mc.Kind != shared.CardMeetingRequest || mc.Status != shared.CardPending || mc.MeetingID != meetingID || mc.Title != "Q4 发布对齐" || mc.Agenda != "1) 范围 2) 时间" {
		t.Fatalf("meeting_request card = %+v", mc)
	}
	if len(mc.ParticipantIDs) != 2 || mc.ParticipantIDs[0] != leaderA || mc.ParticipantIDs[1] != leaderB {
		t.Fatalf("meeting_request card participantIds = %+v", mc.ParticipantIDs)
	}
	mtg, _, _ := e.store.GetMeeting(e.ctx, meetingID)
	if mtg.RoomID != "" || mtg.Status != shared.MeetingRequested {
		t.Fatalf("requested meeting after request = %+v", mtg)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("meeting_request changed site to %s", got)
	}

	// Confirm -> card status confirmed, room + participants enter.
	before := e.app.Bus().LastID()
	confirmed, err := e.app.ConfirmMeeting(e.ctx, shared.BossMemberID, meetingID)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	meetingRoom := confirmed["roomId"].(string)
	updatedCard := e.findCard(t, roomA, cardMsg.ID)
	if updatedCard == nil || updatedCard.Status != shared.CardConfirmed {
		t.Fatalf("meeting_request card after confirm = %+v", updatedCard)
	}
	evs := e.eventTypesSince(before)
	if len(evs["message.updated"]) != 1 || len(evs["meeting.updated"]) == 0 {
		t.Fatalf("confirm events message.updated=%d meeting.updated=%d", len(evs["message.updated"]), len(evs["meeting.updated"]))
	}

	// Confirm is idempotent: same roomId, no duplicate room.
	again, err := e.app.ConfirmMeeting(e.ctx, shared.BossMemberID, meetingID)
	if err != nil || again["roomId"] != meetingRoom {
		t.Fatalf("idempotent confirm = %v err=%v, want room %s", again, err, meetingRoom)
	}

	// Close: closed still derives confirmed (per CR-004 mapping closed->confirmed).
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID); err != nil {
		t.Fatalf("close: %v", err)
	}
	updatedCard = e.findCard(t, roomA, cardMsg.ID)
	if updatedCard == nil || updatedCard.Status != shared.CardConfirmed {
		t.Fatalf("meeting_request card after close = %+v, want confirmed", updatedCard)
	}

	// Cancelled request (requested -> cancelled) derives declined.
	res2, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "暂缓的会"})
	if serr != nil {
		t.Fatalf("second meeting_request: %v", serr)
	}
	mtg2 := res2["meetingId"].(string)
	// Find the second card message id.
	page2 := e.messagePage(roomA)
	card2ID := ""
	for _, m := range page2.Messages {
		if m.Kind == shared.MessageMeetingRequest && m.Card != nil && m.Card.MeetingID == mtg2 {
			card2ID = m.ID
		}
	}
	if card2ID == "" {
		t.Fatalf("second meeting_request card not found")
	}
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, mtg2); err != nil {
		t.Fatalf("cancel second meeting: %v", err)
	}
	updated2 := e.findCard(t, roomA, card2ID)
	if updated2 == nil || updated2.Status != shared.CardDeclined {
		t.Fatalf("cancelled meeting card = %+v, want declined", updated2)
	}
}

func (e *m7Env) findCard(t *testing.T, roomID, messageID string) *shared.Card {
	t.Helper()
	page := e.messagePage(roomID)
	for i := range page.Messages {
		if page.Messages[i].ID == messageID {
			return page.Messages[i].Card
		}
	}
	return nil
}

func TestM7DeliveryEnvelopeUsesPendingCards(t *testing.T) {
	e := newM7Env(t)
	leaderID, roomID := e.createLeader("Leader A")

	card := e.postApproval(leaderID, roomID, "申请只读权限", "需要读取对账目录", "低", nil)
	e.bossSend(roomID, "补充说明：只读即可")
	sends := e.waitSends(leaderID, 1)
	if len(sends) == 0 {
		t.Fatalf("leader got no delivery")
	}
	text := sends[0].text
	if !strings.Contains(text, "pending_cards: 1") {
		t.Fatalf("delivery envelope missing pending_cards:\n%s", text)
	}
	if !strings.Contains(text, "id="+card.ID) || !strings.Contains(text, "申请只读权限") {
		t.Fatalf("delivery envelope pending card summary missing:\n%s", text)
	}
	if strings.Contains(text, "pending_todo") {
		t.Fatalf("delivery envelope still has pending_todo:\n%s", text)
	}
}
