package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func t6ReadMessages(t *testing.T, e *m7Env, agentID string, args map[string]any) []map[string]any {
	t.Helper()
	out, terr := e.callTool(agentID, "room_read", args)
	if terr != nil {
		t.Fatalf("room_read %s %v: %v", agentID, args, terr)
	}
	raw, _ := out["messages"].([]any)
	msgs := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("room_read message shape: %#v", item)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func t6MessageIn(msgs []map[string]any, id string) map[string]any {
	for _, m := range msgs {
		if m["id"] == id {
			return m
		}
	}
	return nil
}

func t6WaitEnvelope(t *testing.T, e *m7Env, agentID, needle string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, s := range e.rt.sendsFor(agentID) {
			if strings.Contains(s.text, needle) {
				return s.text
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("agent %s did not receive envelope containing %q; sends=%+v", agentID, needle, e.rt.sendsFor(agentID))
	return ""
}

func t6NoBossTrace(t *testing.T, label string, raw string) {
	t.Helper()
	for _, needle := range []string{"Boss", "bossAuthored", "boss_authored", "Boss 说的", "delegatedByBoss"} {
		if strings.Contains(raw, needle) {
			t.Fatalf("%s leaked Boss trace %q: %s", label, needle, raw)
		}
	}
}

func TestT6BossAsCoSLeaderRoomViewsAndAudit(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	niuma, office := e.createNiuma(leader, "阿牛")
	cosID, bossRoom := e.seedCoS()
	_ = niuma
	_ = office

	before := e.app.Bus().LastID()
	msg, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("按钮放底部"),
	})
	if err != nil {
		t.Fatalf("boss send in leader room: %v", err)
	}
	if msg.AuthorID != cosID || msg.AuthorKind != shared.AuthorCoS || !msg.BossAuthored {
		t.Fatalf("boss leader-room message author=%s/%s marker=%v, want cos %s + marker", msg.AuthorID, msg.AuthorKind, msg.BossAuthored, cosID)
	}
	if !mentionsSet(msg.Mentions)[leader] {
		t.Fatalf("leader-room default mentions = %s, want leader %s", msg.Mentions, leader)
	}
	stored, found, serr := e.store.GetMessage(e.ctx, msg.ID)
	if serr != nil || !found || !stored.BossAuthored || stored.AuthorID != cosID || stored.AuthorKind != shared.AuthorCoS {
		t.Fatalf("stored boss-as-cos message = %+v found=%v err=%v", stored, found, serr)
	}
	if got := e.siteRow(cosID); got != bossRoom {
		t.Fatalf("cos site = %s, want CoS Chat %s", got, bossRoom)
	}
	if _, has, _ := e.store.GetSite(e.ctx, shared.BossMemberID); has {
		t.Fatalf("boss acquired a site row")
	}

	// Audit actor is Boss and carries room/message/marker details.
	var actor, detail string
	if err := e.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'message.send' AND target = ?`, msg.ID).Scan(&actor, &detail); err != nil {
		t.Fatalf("read message.send audit: %v", err)
	}
	if actor != shared.BossMemberID || !strings.Contains(detail, `"bossAuthored":true`) ||
		!strings.Contains(detail, msg.ID) || !strings.Contains(detail, leaderRoom) || !strings.Contains(detail, cosID) {
		t.Fatalf("message.send audit actor=%q detail=%s", actor, detail)
	}

	// Boss page: REST page and SSE event carry the marker; author resolves CoS.
	page, perr := e.app.ListMessagesPage(e.ctx, leaderRoom, "", 0, 50)
	if perr != nil {
		t.Fatalf("boss list messages: %v", perr)
	}
	var view *shared.Message
	for i := range page.Messages {
		if page.Messages[i].ID == msg.ID {
			view = &page.Messages[i]
		}
	}
	if view == nil || !view.BossAuthored || view.AuthorID != cosID || view.AuthorKind != shared.AuthorCoS {
		t.Fatalf("boss page view = %+v", view)
	}
	pageRaw, _ := json.Marshal(page.Messages)
	if !strings.Contains(string(pageRaw), `"bossAuthored":true`) {
		t.Fatalf("boss page JSON missing bossAuthored: %s", pageRaw)
	}
	foundCreated := false
	for _, ev := range e.eventsSince(before) {
		if ev.Type != "message.created" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) != nil {
			continue
		}
		m, _ := payload["message"].(map[string]any)
		if m["id"] == msg.ID {
			foundCreated = true
			if m["bossAuthored"] != true || m["authorId"] != cosID || m["authorKind"] != shared.AuthorCoS {
				t.Fatalf("boss SSE message.created = %v", m)
			}
		}
	}
	if !foundCreated {
		t.Fatalf("boss SSE missing message.created for %s", msg.ID)
	}
	summaries, lerr := e.app.ListRooms(e.ctx, "")
	if lerr != nil {
		t.Fatalf("ListRooms: %v", lerr)
	}
	var latest *shared.RoomLatestMessage
	for _, s := range summaries {
		if s.Room.ID == leaderRoom {
			latest = s.LatestMessage
		}
	}
	if latest == nil || latest.AuthorID != cosID || latest.AuthorName != "Old Humpy" || latest.AuthorRole != shared.RoleCoS || !latest.BossAuthored {
		t.Fatalf("leader room latestMessage = %+v, want CoS author + bossAuthored", latest)
	}

	// CoS notice shows this was said by Boss (qualifies and labels it).
	notice := t3bListNotice(t, e, cosID)
	rooms := t3bNoticeRooms(t, notice)
	foundNotice := false
	for _, r := range rooms {
		if r["room"] != leaderRoom {
			continue
		}
		foundNotice = true
		name, _ := r["name"].(string)
		if int(r["unread"].(float64)) != 1 || r["latest"] != "按钮放底部" || !strings.Contains(name, "Boss 说的") {
			t.Fatalf("CoS leader notice = %v, want unread 1, latest text, Boss 说的 name", r)
		}
	}
	if !foundNotice {
		t.Fatalf("CoS notice missing leader room %s: %v", leaderRoom, rooms)
	}

	// CoS room_read returns the message with the marker retained.
	cosMsgs := t6ReadMessages(t, e, cosID, map[string]any{"roomId": leaderRoom})
	cosView := t6MessageIn(cosMsgs, msg.ID)
	if cosView == nil || cosView["bossAuthored"] != true || cosView["authorId"] != cosID || cosView["authorKind"] != shared.AuthorCoS {
		t.Fatalf("CoS room_read view = %v, want bossAuthored true", cosView)
	}
	if rooms := t3bNoticeRooms(t, t3bListNotice(t, e, cosID)); len(rooms) != 0 {
		t.Fatalf("CoS notice rooms after room_read = %v, want empty", rooms)
	}

	// Leader delivery envelope: CoS author, zero Boss trace.
	envelope := t6WaitEnvelope(t, e, leader, "按钮放底部")
	if !strings.Contains(envelope, cosID) {
		t.Fatalf("leader envelope missing CoS author id %s:\n%s", cosID, envelope)
	}
	t6NoBossTrace(t, "leader delivery envelope", envelope)

	// Leader room_read view: CoS author and no marker/Boss trace.
	leaderMsgs := t6ReadMessages(t, e, leader, map[string]any{"roomId": leaderRoom, "afterSeq": 0})
	leaderView := t6MessageIn(leaderMsgs, msg.ID)
	if leaderView == nil || leaderView["authorId"] != cosID || leaderView["authorKind"] != shared.AuthorCoS {
		t.Fatalf("leader room_read view = %v", leaderView)
	}
	if _, has := leaderView["bossAuthored"]; has {
		t.Fatalf("leader room_read leaked bossAuthored: %v", leaderView)
	}
	leaderRaw, _ := json.Marshal(leaderView)
	t6NoBossTrace(t, "leader room_read", string(leaderRaw))

	// Boss in CoS Chat stays the Boss identity (legacy path).
	beforeBossRoom := len(e.rt.sendsFor(cosID))
	if _, berr := e.app.BossSendMessage(e.ctx, bossRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("跟 CoS 说"),
	}); berr != nil {
		t.Fatalf("boss send in CoS Chat: %v", berr)
	}
	bossRoomPage, _ := e.app.ListMessagesPage(e.ctx, bossRoom, "", 0, 50)
	if len(bossRoomPage.Messages) == 0 {
		t.Fatalf("boss room page empty")
	}
	bossRoomMsg := bossRoomPage.Messages[len(bossRoomPage.Messages)-1]
	if bossRoomMsg.AuthorID != shared.BossMemberID || bossRoomMsg.AuthorKind != shared.AuthorBoss || bossRoomMsg.BossAuthored {
		t.Fatalf("CoS Chat boss message = %+v, want legacy Boss author without marker", bossRoomMsg)
	}
	_ = beforeBossRoom
	cosChatEnv := t6WaitEnvelope(t, e, cosID, "跟 CoS 说")
	if strings.Contains(cosChatEnv, "Boss 说的") || strings.Contains(cosChatEnv, "bossAuthored") {
		t.Fatalf("CoS Chat legacy Boss envelope unexpectedly marked: %s", cosChatEnv)
	}
}

func TestT6BossAsCoSOfficeRoutingAndNotice(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	_ = leaderRoom
	n1, office := e.createNiuma(leader, "阿牛")
	n2, _ := e.createNiuma(leader, "阿花")
	cosID, bossRoom := e.seedCoS()

	// A) No mentions in team room -> defaults to @Leader only; no Niuma broadcast.
	beforeN1, beforeN2 := len(e.rt.sendsFor(n1)), len(e.rt.sendsFor(n2))
	msg, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("团队通知"),
	})
	if err != nil {
		t.Fatalf("boss office send: %v", err)
	}
	if msg.AuthorID != cosID || msg.AuthorKind != shared.AuthorCoS || !msg.BossAuthored {
		t.Fatalf("boss office message author=%s/%s marker=%v", msg.AuthorID, msg.AuthorKind, msg.BossAuthored)
	}
	if !mentionsSet(msg.Mentions)[leader] || mentionsSet(msg.Mentions)[n1] || mentionsSet(msg.Mentions)[n2] {
		t.Fatalf("office default mentions = %s, want only leader %s", msg.Mentions, leader)
	}
	if got := e.siteRow(leader); got != office {
		t.Fatalf("leader site after default @Leader = %s, want office %s", got, office)
	}
	if got := e.siteRow(cosID); got != bossRoom {
		t.Fatalf("cos site after office send = %s, want %s", got, bossRoom)
	}
	env := t6WaitEnvelope(t, e, leader, "团队通知")
	t6NoBossTrace(t, "leader team-room envelope", env)
	time.Sleep(80 * time.Millisecond)
	if len(e.rt.sendsFor(n1)) != beforeN1 || len(e.rt.sendsFor(n2)) != beforeN2 {
		t.Fatalf("office no-mention message broadcast to Niuma: n1 %d->%d n2 %d->%d",
			beforeN1, len(e.rt.sendsFor(n1)), beforeN2, len(e.rt.sendsFor(n2)))
	}

	// CoS notice for team room triggers on Boss-as-CoS and names Boss; CoS can
	// room_read the office room without being a member, then unread clears.
	notice := t3bListNotice(t, e, cosID)
	found := false
	for _, r := range t3bNoticeRooms(t, notice) {
		if r["room"] != office {
			continue
		}
		found = true
		name, _ := r["name"].(string)
		if int(r["unread"].(float64)) != 1 || r["latest"] != "团队通知" || !strings.Contains(name, "Boss 说的") {
			t.Fatalf("CoS office notice = %v", r)
		}
	}
	if !found {
		t.Fatalf("CoS notice missing office %s: %v", office, t3bNoticeRooms(t, notice))
	}
	cosMsgs := t6ReadMessages(t, e, cosID, map[string]any{"roomId": office})
	cosView := t6MessageIn(cosMsgs, msg.ID)
	if cosView == nil || cosView["bossAuthored"] != true {
		t.Fatalf("CoS office room_read = %v, want bossAuthored true", cosMsgs)
	}
	if rooms := t3bNoticeRooms(t, t3bListNotice(t, e, cosID)); len(rooms) != 0 {
		t.Fatalf("CoS notice after reading office = %v, want empty", rooms)
	}

	// B) Explicit @niuma reaches only that Niuma; Leader not delivered.
	leaderSendsBefore := len(e.rt.sendsFor(leader))
	n1SendsBefore := len(e.rt.sendsFor(n1))
	msg2, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("给阿花"), Mentions: []string{n2},
	})
	if err != nil {
		t.Fatalf("boss office explicit mention: %v", err)
	}
	if mentionsSet(msg2.Mentions)[leader] || mentionsSet(msg2.Mentions)[n1] || !mentionsSet(msg2.Mentions)[n2] {
		t.Fatalf("explicit office mentions = %s, want only n2 %s", msg2.Mentions, n2)
	}
	env2 := t6WaitEnvelope(t, e, n2, "给阿花")
	t6NoBossTrace(t, "niuma explicit-mention envelope", env2)
	time.Sleep(80 * time.Millisecond)
	if len(e.rt.sendsFor(leader)) != leaderSendsBefore || len(e.rt.sendsFor(n1)) != n1SendsBefore {
		t.Fatalf("explicit @niuma delivered beyond target: leader %d->%d n1 %d->%d",
			leaderSendsBefore, len(e.rt.sendsFor(leader)), n1SendsBefore, len(e.rt.sendsFor(n1)))
	}
	n2Msgs := t6ReadMessages(t, e, n2, map[string]any{"roomId": office, "afterSeq": 0})
	n2View := t6MessageIn(n2Msgs, msg2.ID)
	if n2View == nil || n2View["authorId"] != cosID || n2View["authorKind"] != shared.AuthorCoS {
		t.Fatalf("n2 room_read view = %v", n2View)
	}
	if _, has := n2View["bossAuthored"]; has {
		t.Fatalf("n2 room_read leaked bossAuthored: %v", n2View)
	}
	n2Raw, _ := json.Marshal(n2View)
	t6NoBossTrace(t, "niuma room_read", string(n2Raw))

	// Explicit history read as an unrelated Niuma also exposes no Boss trace.
	n1Msgs := t6ReadMessages(t, e, n1, map[string]any{"roomId": office, "afterSeq": 0})
	if m := t6MessageIn(n1Msgs, msg.ID); m != nil {
		raw, _ := json.Marshal(m)
		t6NoBossTrace(t, "unrelated niuma room_read", string(raw))
	}

	// C) Thread reply follows T2 participation: Leader + thread followers only.
	// Leader sees the explicit @n2 message via room_read before speaking again.
	_ = t6ReadMessages(t, e, leader, map[string]any{"roomId": office})
	root := sayInOffice(t, e, leader, office, "", []string{n1}, "thread root")
	rootID := messageID(t, root)
	e.waitCaughtUp(n1, office)
	t6WaitEnvelope(t, e, n1, "thread root")
	// Clear office notice from the previous Boss message.
	_, _ = e.callTool(cosID, "room_read", map[string]any{"roomId": office})
	leaderSendsBefore = len(e.rt.sendsFor(leader))
	n1SendsBefore = len(e.rt.sendsFor(n1))
	n2SendsBefore := len(e.rt.sendsFor(n2))
	reply, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("boss thread reply"), ThreadRootID: rootID,
	})
	if err != nil {
		t.Fatalf("boss office thread reply: %v", err)
	}
	if reply.ThreadRootID != rootID || reply.AuthorID != cosID || !reply.BossAuthored || !mentionsSet(reply.Mentions)[leader] {
		t.Fatalf("boss thread reply = %+v, want root/CoS/marker/default leader mention", reply)
	}
	leaderEnv := t6WaitEnvelope(t, e, leader, "boss thread reply")
	t6NoBossTrace(t, "leader thread envelope", leaderEnv)
	n1Env := t6WaitEnvelope(t, e, n1, "boss thread reply")
	t6NoBossTrace(t, "n1 thread envelope", n1Env)
	time.Sleep(80 * time.Millisecond)
	if len(e.rt.sendsFor(leader)) == leaderSendsBefore || len(e.rt.sendsFor(n1)) == n1SendsBefore {
		t.Fatalf("thread reply missing leader/n1 delivery")
	}
	if len(e.rt.sendsFor(n2)) != n2SendsBefore {
		t.Fatalf("thread reply delivered to non-participant n2: %d->%d", n2SendsBefore, len(e.rt.sendsFor(n2)))
	}
	// Explicit thread read by n2 still carries no Boss trace.
	n2Thread := t6ReadMessages(t, e, n2, map[string]any{"roomId": office, "threadRootId": rootID})
	threadView := t6MessageIn(n2Thread, reply.ID)
	if threadView == nil {
		t.Fatalf("n2 explicit thread read missing reply: %v", n2Thread)
	}
	threadRaw, _ := json.Marshal(threadView)
	t6NoBossTrace(t, "n2 explicit thread read", string(threadRaw))
}

func TestT6BossAsCoSValidationIdempotencyAndForge(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	niuma, office := e.createNiuma(leader, "阿牛")
	cosID, _ := e.seedCoS()

	// clientRequestId replay returns the same CoS+marker message and does not insert twice.
	seqBefore := t5Latest(t, e, leaderRoom)
	first, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("幂等"), ClientRequestID: "t6-idem",
	})
	if err != nil {
		t.Fatalf("first idempotent send: %v", err)
	}
	again, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("different"), ClientRequestID: "t6-idem",
	})
	if err != nil {
		t.Fatalf("replay idempotent send: %v", err)
	}
	if again.ID != first.ID || again.AuthorID != cosID || again.AuthorKind != shared.AuthorCoS || !again.BossAuthored || again.Content.PlainText() != "幂等" {
		t.Fatalf("idempotent replay = %+v, want first %+v", again, first)
	}
	if got := t5Latest(t, e, leaderRoom); got != seqBefore+1 {
		t.Fatalf("idempotent replay inserted message: seq %d -> %d", seqBefore, got)
	}

	// Validation: invalid kind, missing room, closed room.
	if _, verr := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: "bogus", Content: shared.TextContent("x"),
	}); verr == nil {
		t.Fatalf("invalid kind accepted")
	} else if se, ok := shared.AsError(verr); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("invalid kind error = %v, want BAD_ARG", verr)
	}
	if _, merr := e.app.BossSendMessage(e.ctx, "room_missing", shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("x"),
	}); merr == nil {
		t.Fatalf("missing room accepted")
	} else if se, ok := shared.AsError(merr); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("missing room error = %v, want NOT_FOUND", merr)
	}
	// Forging: Niuma/Leader room_say cannot set the Boss marker through data.
	e.waitCaughtUp(niuma, office)
	forgeOut, ferr := e.callTool(niuma, "room_say", map[string]any{
		"roomId": office,
		"messages": []map[string]any{{
			"kind": "text", "content": []any{"伪造标记"},
			"data": map[string]any{"bossAuthored": true, "boss_authored": true, "note": "ok"},
		}},
	})
	if ferr != nil {
		t.Fatalf("niuma forge probe room_say: %v", ferr)
	}
	forged := officeSentMessages(t, forgeOut)[0]
	forgedID := messageID(t, forged)
	if _, has := forged["bossAuthored"]; has {
		t.Fatalf("niuma room_say response leaked bossAuthored: %v", forged)
	}
	storedForged, found, gerr := e.store.GetMessage(e.ctx, forgedID)
	if gerr != nil || !found {
		t.Fatalf("stored forged message: found=%v err=%v", found, gerr)
	}
	if storedForged.BossAuthored || storedForged.AuthorID != niuma || storedForged.AuthorKind != shared.AuthorNiuma {
		t.Fatalf("forged stored message = %+v, want niuma without marker", storedForged)
	}
	if strings.Contains(string(storedForged.Data), "bossAuthored") || strings.Contains(string(storedForged.Data), "boss_authored") {
		t.Fatalf("forged marker survived data sanitization: %s", storedForged.Data)
	}
	if !strings.Contains(string(storedForged.Data), `"note":"ok"`) {
		t.Fatalf("data sanitization dropped non-reserved fields: %s", storedForged.Data)
	}

	// Leader-authored forge probe in a second leader room.
	otherLeader, otherRoom := e.createLeader("Other")
	e.waitCaughtUp(otherLeader, otherRoom)
	leaderForgeOut, lferr := e.callTool(otherLeader, "room_say", map[string]any{
		"roomId": otherRoom,
		"messages": []map[string]any{{
			"kind": "text", "content": []any{"Leader 伪造"},
			"data": map[string]any{"bossAuthored": true, "note": "leader"},
		}},
	})
	if lferr != nil {
		t.Fatalf("leader forge probe room_say: %v", lferr)
	}
	leaderForged := officeSentMessages(t, leaderForgeOut)[0]
	leaderForgedID := messageID(t, leaderForged)
	if _, has := leaderForged["bossAuthored"]; has {
		t.Fatalf("leader room_say response leaked bossAuthored: %v", leaderForged)
	}
	storedLeaderForged, lfound, lgerr := e.store.GetMessage(e.ctx, leaderForgedID)
	if lgerr != nil || !lfound || storedLeaderForged.BossAuthored || storedLeaderForged.AuthorID != otherLeader {
		t.Fatalf("leader forged stored message = %+v found=%v err=%v", storedLeaderForged, lfound, lgerr)
	}
	if strings.Contains(string(storedLeaderForged.Data), "bossAuthored") {
		t.Fatalf("leader forge marker survived sanitization: %s", storedLeaderForged.Data)
	}

	// Closed office rejects Boss posting.
	if err := e.store.CloseRoom(e.ctx, office, nowString()); err != nil {
		t.Fatalf("close office directly: %v", err)
	}
	if _, cerr := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("x"),
	}); cerr == nil {
		t.Fatalf("closed office accepted")
	} else if se, ok := shared.AsError(cerr); !ok || se.Code != shared.CodeRoomClosed {
		t.Fatalf("closed office error = %v, want ROOM_CLOSED", cerr)
	}

	// CoS reading the forged room must not see any Boss marker either.
	forgedView := t6MessageIn(t6ReadMessages(t, e, cosID, map[string]any{"roomId": office, "afterSeq": 0}), forgedID)
	if forgedView == nil {
		t.Fatalf("CoS room_read missing forged probe message")
	}
	if _, has := forgedView["bossAuthored"]; has {
		t.Fatalf("CoS view of forged message has bossAuthored: %v", forgedView)
	}
	if _, has := forgedView["authorId"]; !has || forgedView["authorId"] != niuma {
		t.Fatalf("forged view author = %v, want %s", forgedView["authorId"], niuma)
	}
}
