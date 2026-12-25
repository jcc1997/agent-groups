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

func t6ReadOneMessage(t *testing.T, e *m7Env, agentID string, args map[string]any) map[string]any {
	t.Helper()
	out, terr := e.callTool(agentID, "room_read", args)
	if terr != nil {
		t.Fatalf("room_read %s %v: %v", agentID, args, terr)
	}
	raw, ok := out["messages"].([]any)
	if !ok || len(raw) == 0 {
		t.Fatalf("room_read %s %v returned no inline messages (truncated=%v): %v", agentID, args, out["truncated"], out)
	}
	m, ok := raw[0].(map[string]any)
	if !ok {
		t.Fatalf("room_read message shape: %#v", raw[0])
	}
	return m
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

func t6DecisionActor(t *testing.T, msg map[string]any, field string) map[string]any {
	t.Helper()
	if msg == nil {
		t.Fatalf("missing message while reading %s decidedBy", field)
	}
	raw, ok := msg[field].([]any)
	if !ok || len(raw) == 0 {
		t.Fatalf("message missing %s projection: %v", field, msg)
	}
	entry, ok := raw[0].(map[string]any)
	if !ok {
		t.Fatalf("%s entry shape: %#v", field, raw[0])
	}
	actor, ok := entry["decidedBy"].(map[string]any)
	if !ok {
		t.Fatalf("%s entry missing decidedBy: %v", field, entry)
	}
	return actor
}

func t6AssertMaskedDecisionActor(t *testing.T, label string, actor map[string]any, cosID string) {
	t.Helper()
	if actor["id"] != cosID || actor["name"] != "Old Humpy" || actor["role"] != shared.RoleCoS {
		t.Fatalf("%s decidedBy = %v, want actual CoS identity %s/Old Humpy/cos", label, actor, cosID)
	}
	if _, has := actor["isBoss"]; has {
		t.Fatalf("%s decidedBy still carries isBoss: %v", label, actor)
	}
}

func TestT6DecisionProjectionsAndConflictMaskBossForAgents(t *testing.T) {
	e, leader, leaderRoom, niuma, office, cosID := t5Env(t)

	// Boss approves a final_rollup request in the Leader room (authored as CoS,
	// decidedBy Boss in storage).
	req := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "final body", "", "")
	reqID := messageID(t, req)
	dec, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText,
		Content: shared.Content{
			shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}),
			shared.TextPart("同意"),
		},
	})
	if err != nil {
		t.Fatalf("boss final_rollup decision: %v", err)
	}

	// Leader room_read sees CoS identity for both request and decision decidedBy
	// and no Boss marker/trace. Read one message at a time to stay under the
	// tool's 1KB inline limit.
	reqSeq := int64(req["seq"].(float64))
	leaderReq := t6ReadOneMessage(t, e, leader, map[string]any{"roomId": leaderRoom, "afterSeq": reqSeq - 1, "limit": 1})
	leaderDec := t6ReadOneMessage(t, e, leader, map[string]any{"roomId": leaderRoom, "afterSeq": dec.Seq - 1, "limit": 1})
	if leaderReq["id"] != reqID || leaderDec["id"] != dec.ID {
		t.Fatalf("leader room_read picked wrong messages: req=%v dec=%v, want %s/%s", leaderReq["id"], leaderDec["id"], reqID, dec.ID)
	}
	t6AssertMaskedDecisionActor(t, "leader request projection", t6DecisionActor(t, leaderReq, "requests"), cosID)
	t6AssertMaskedDecisionActor(t, "leader decision projection", t6DecisionActor(t, leaderDec, "decisions"), cosID)
	leaderRaw, _ := json.Marshal([]map[string]any{leaderReq, leaderDec})
	t6NoBossTrace(t, "leader request/decision views", string(leaderRaw))

	// CoS and Boss views keep the real Boss decidedBy identity.
	cosReq := t6ReadOneMessage(t, e, cosID, map[string]any{"roomId": leaderRoom, "afterSeq": reqSeq - 1, "limit": 1})
	cosDec := t6ReadOneMessage(t, e, cosID, map[string]any{"roomId": leaderRoom, "afterSeq": dec.Seq - 1, "limit": 1})
	for _, tc := range []struct {
		label string
		msg   map[string]any
		field string
	}{
		{"cos request projection", cosReq, "requests"},
		{"cos decision projection", cosDec, "decisions"},
	} {
		actor := t6DecisionActor(t, tc.msg, tc.field)
		if actor["id"] != shared.BossMemberID || actor["name"] != "Boss" || actor["role"] != shared.RoleBoss || actor["isBoss"] != true {
			t.Fatalf("%s decidedBy = %v, want Boss identity preserved", tc.label, actor)
		}
	}

	// Boss approves a Handback in the office; Niuma's thread read of the
	// decision must also mask decidedBy to CoS.
	hb := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "office handback", "", "")
	hbID := messageID(t, hb)
	hbDec, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText,
		Content: shared.Content{
			shared.DecisionPart(shared.DecisionContent{Request: hbID, Approve: true}),
			shared.TextPart("收到"),
		},
	})
	if err != nil {
		t.Fatalf("boss office handback decision: %v", err)
	}
	niumaDec := t6ReadOneMessage(t, e, niuma, map[string]any{
		"roomId": office, "threadRootId": hbID, "afterSeq": hbDec.Seq - 1, "limit": 1,
	})
	if niumaDec["id"] != hbDec.ID {
		t.Fatalf("niuma thread read picked %v, want boss decision %s", niumaDec["id"], hbDec.ID)
	}
	t6AssertMaskedDecisionActor(t, "niuma thread decision projection", t6DecisionActor(t, niumaDec, "decisions"), cosID)
	niumaRaw, _ := json.Marshal(niumaDec)
	t6NoBossTrace(t, "niuma thread decision view", string(niumaRaw))

	// Conflict error for Leader deciding an already Boss-decided Handback masks
	// details.actual.decidedBy to the CoS identity.
	_, conflictErr := t5SayDecision(t, e, leader, office, hbID, true, "我也同意", "", "")
	if conflictErr == nil || conflictErr.Code != shared.CodeConflict {
		t.Fatalf("leader re-decision error = %v, want CONFLICT", conflictErr)
	}
	conflictDetails := t5ErrorDetailsFor(t, conflictErr)
	actual, _ := conflictDetails["actual"].(map[string]any)
	conflictActor, _ := actual["decidedBy"].(map[string]any)
	t6AssertMaskedDecisionActor(t, "leader conflict error", conflictActor, cosID)
	conflictRaw, _ := json.Marshal(conflictErr)
	t6NoBossTrace(t, "leader conflict error", string(conflictRaw))

	// CoS conflict error keeps the Boss decidedBy identity.
	_, cosConflict := t5SayDecision(t, e, cosID, leaderRoom, reqID, true, "我也同意", "", "")
	if cosConflict == nil || cosConflict.Code != shared.CodeConflict {
		t.Fatalf("cos re-decision error = %v, want CONFLICT", cosConflict)
	}
	cosDetails := t5ErrorDetailsFor(t, cosConflict)
	cosActual, _ := cosDetails["actual"].(map[string]any)
	cosActor, _ := cosActual["decidedBy"].(map[string]any)
	if cosActor["id"] != shared.BossMemberID || cosActor["name"] != "Boss" || cosActor["isBoss"] != true {
		t.Fatalf("cos conflict decidedBy = %v, want Boss preserved", cosActor)
	}
}

func TestT6MissingCoSOfficeFallbackForbiddenAndNoNiumaDelivery(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	niuma, office := e.createNiuma(leader, "阿牛")
	if _, found, err := e.store.GetAgentByRole(e.ctx, shared.RoleCoS); err != nil || found {
		t.Fatalf("precondition CoS absent: found=%v err=%v", found, err)
	}

	// Before CoS exists, Boss is not an office member: the legacy membership
	// check must reject, with no stored message and no Niuma delivery.
	beforeSeq := t5Latest(t, e, office)
	beforeNiuma := len(e.rt.sendsFor(niuma))
	beforeLeader := len(e.rt.sendsFor(leader))
	if _, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("没有 CoS 的团队消息"),
	}); err == nil {
		t.Fatalf("office Boss message without CoS accepted")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden {
		t.Fatalf("office Boss message without CoS error = %v, want FORBIDDEN", err)
	}
	time.Sleep(80 * time.Millisecond)
	if got := t5Latest(t, e, office); got != beforeSeq {
		t.Fatalf("forbidden office Boss message inserted: seq %d -> %d", beforeSeq, got)
	}
	if len(e.rt.sendsFor(niuma)) != beforeNiuma || len(e.rt.sendsFor(leader)) != beforeLeader {
		t.Fatalf("forbidden office Boss message delivered: niuma %d->%d leader %d->%d",
			beforeNiuma, len(e.rt.sendsFor(niuma)), beforeLeader, len(e.rt.sendsFor(leader)))
	}

	// Leader room legacy Boss fallback (Boss is a member there) still works:
	// legacy Boss identity, no BossAuthored marker, no default CoS mention.
	legacy, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("legacy leader message"),
	})
	if err != nil {
		t.Fatalf("legacy leader-room Boss message without CoS: %v", err)
	}
	if legacy.AuthorID != shared.BossMemberID || legacy.AuthorKind != shared.AuthorBoss || legacy.BossAuthored {
		t.Fatalf("legacy leader-room message = author %s/%s marker=%v, want legacy Boss without marker", legacy.AuthorID, legacy.AuthorKind, legacy.BossAuthored)
	}
	if len(mentionsSet(legacy.Mentions)) != 0 {
		t.Fatalf("legacy leader-room mentions = %s, want none without CoS", legacy.Mentions)
	}
}

func TestT6MessageVisibleIgnoringSiteCoSBossAuthored(t *testing.T) {
	e := newM7Env(t)
	e.createLeader("Leader")
	cosID, bossRoom := e.seedCoS()
	msg := shared.Message{
		ID: "msg_t6_cos_boss_decision", RoomID: bossRoom, Seq: 1,
		AuthorID: cosID, AuthorKind: shared.AuthorCoS, BossAuthored: true,
		Kind: shared.MessageText, Content: shared.TextContent("boss-auth decision"),
		Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
	}

	// CoS's own BossAuthored message is visible to CoS in backlog/resolved-walk
	// checks, matching the CoS own-BossAuthored unread exception.
	visible, err := e.app.messageVisibleIgnoringSite(e.ctx, e.store, cosID, msg)
	if err != nil || !visible {
		t.Fatalf("messageVisibleIgnoringSite(CoS own BossAuthored) = %v, %v; want true", visible, err)
	}
	unread, uerr := e.app.messageUnreadIgnoringSite(e.ctx, e.store, cosID, msg, nil, 0)
	if uerr != nil || !unread {
		t.Fatalf("messageUnreadIgnoringSite(CoS own BossAuthored) = %v, %v; want true", unread, uerr)
	}

	// An ordinary own CoS message stays invisible/read.
	msg.BossAuthored = false
	if visible, err := e.app.messageVisibleIgnoringSite(e.ctx, e.store, cosID, msg); err != nil || visible {
		t.Fatalf("messageVisibleIgnoringSite(CoS own normal) = %v, %v; want false", visible, err)
	}
	if unread, err := e.app.messageUnreadIgnoringSite(e.ctx, e.store, cosID, msg, nil, 0); err != nil || unread {
		t.Fatalf("messageUnreadIgnoringSite(CoS own normal) = %v, %v; want false", unread, err)
	}
}
