package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/id"
)

type deliveryRowLister interface {
	ListDeliveriesByStatus(ctx context.Context, status string, limit int) ([]shared.Delivery, error)
}

func officeRowsFor(t *testing.T, store deliveryRowLister, agentID, status string) []shared.Delivery {
	t.Helper()
	rows, err := store.ListDeliveriesByStatus(context.Background(), status, 200)
	if err != nil {
		t.Fatalf("list %s deliveries: %v", status, err)
	}
	out := make([]shared.Delivery, 0, len(rows))
	for _, r := range rows {
		if r.AgentID == agentID {
			out = append(out, r)
		}
	}
	return out
}

func officeSentMessages(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["messages"].([]any)
	if !ok || len(raw) == 0 {
		t.Fatalf("room_say messages = %#v", out)
	}
	msgs := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("message shape = %#v", item)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func officeCurrentSite(t *testing.T, ctx context.Context, app *App, agentID string) string {
	t.Helper()
	site, err := app.CurrentSite(ctx, agentID)
	if err != nil {
		t.Fatalf("current site %s: %v", agentID, err)
	}
	return site.CurrentRoomID
}

func officeStartFramesFor(t *testing.T, conn *fakeNodeConn, agentID string) []nodewire.Frame {
	t.Helper()
	var out []nodewire.Frame
	for _, f := range conn.framesOfType(nodewire.TypeAgentStart) {
		var start nodewire.AgentStart
		if err := json.Unmarshal(f.Payload, &start); err != nil {
			t.Fatalf("decode start frame: %v", err)
		}
		if start.AgentID == agentID {
			out = append(out, f)
		}
	}
	return out
}

// officeNodeSetup builds a node-mode office team: leader in its leader room,
// niuma sited in the leader's shared office, both placed on the local node.
func officeNodeSetup(t *testing.T, env *appEnv, nodeName string) (leaderID, leaderRoom, niumaID, officeRoom string, node shared.Node, conn *fakeNodeConn) {
	t.Helper()
	ctx := context.Background()
	conn = &fakeNodeConn{}
	node = addTestNode(t, env, nodeName, `{"runtimes":[{"id":"fake","version":"in-process"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, leaderRoom = m64CreateLeader(t, env)
	created, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "Swift Iris", Runtime: shared.RuntimeFake, Prompt: "do the work",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID, officeRoom = created.Agent.ID, created.RoomID
	if officeRoom == "" || officeRoom == leaderRoom {
		t.Fatalf("officeRoom=%q leaderRoom=%q", officeRoom, leaderRoom)
	}
	if got := officeCurrentSite(t, ctx, env.app, leaderID); got != leaderRoom {
		t.Fatalf("leader site = %s, want leader room %s", got, leaderRoom)
	}
	if got := officeCurrentSite(t, ctx, env.app, niumaID); got != officeRoom {
		t.Fatalf("niuma site = %s, want office %s", got, officeRoom)
	}
	return leaderID, leaderRoom, niumaID, officeRoom, node, conn
}

// createSharedRoom seeds a generic shared non-leader room (acceptance kind,
// no acceptance row) with Boss, the CoS (when present) and the given agents.
func (e *appEnv) createSharedRoom(t *testing.T, title string, agentIDs ...string) string {
	t.Helper()
	ctx := context.Background()
	now := nowString()
	roomID := id.New("room")
	members := []shared.RoomMember{{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now}}
	seen := map[string]bool{}
	add := func(ag shared.Agent) {
		if ag.ID == "" || seen[ag.ID] {
			return
		}
		seen[ag.ID] = true
		members = append(members, shared.RoomMember{ID: id.New("mbr"), RoomID: roomID, AgentID: ag.ID, Role: ag.Role, DisplayName: ag.Name, JoinedAt: now})
	}
	for _, aid := range agentIDs {
		ag, found, err := e.store.GetAgent(ctx, aid)
		if err != nil || !found {
			t.Fatalf("createSharedRoom get agent %s: found=%v err=%v", aid, found, err)
		}
		add(ag)
	}
	if sec, found, err := e.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found {
		add(sec)
	}
	room := shared.Room{ID: roomID, Kind: shared.RoomAcceptance, Title: title, Status: shared.RoomOpen, CreatedAt: now}
	if err := e.store.CreateRoom(ctx, room, members); err != nil {
		t.Fatalf("create shared room: %v", err)
	}
	return roomID
}

// TestOfficeNiumaHandbackNotifiesLeaderSitedElsewhere reproduces the observed
// 2026-12-18 Handback silence: the leader is sited in its leader room (then
// another room), the niuma posts a Handback in its office with mentions=[].
func TestOfficeNiumaHandbackNotifiesLeaderSitedElsewhere(t *testing.T) {
	e := newM7EnvWindow(t, 80*time.Millisecond)
	leaderA, roomA := e.createLeader("Smart Peter")
	niumaA, officeA := e.createNiuma(leaderA, "Swift Iris")
	leaderB, roomB := e.createLeader("Other Leader")
	niumaB, _ := e.createNiuma(leaderB, "Other Niuma")
	if officeA == roomA || roomA == roomB {
		t.Fatalf("unexpected room setup: leaderRoom=%s office=%s otherLeaderRoom=%s", roomA, officeA, roomB)
	}
	_ = e.store.UpdateAgentStatus(e.ctx, leaderA, shared.AgentIdle, "sess-office-a", nowString())
	_ = e.store.UpdateAgentStatus(e.ctx, leaderB, shared.AgentIdle, "sess-office-b", nowString())
	if e.siteRow(leaderA) != roomA {
		t.Fatalf("precondition: leader A site = %s, want %s", e.siteRow(leaderA), roomA)
	}
	if e.siteRow(niumaA) != officeA {
		t.Fatalf("precondition: niuma site = %s, want %s", e.siteRow(niumaA), officeA)
	}

	handback := "Handback: PR #10 ready at 38152a3; 26 tests pass; evidence attached"
	out, toolErr := e.callTool(niumaA, "room_say", map[string]any{
		"roomId":   officeA,
		"mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{handback}}},
	})
	if toolErr != nil {
		t.Fatalf("niuma handback room_say: %v", toolErr)
	}
	msg := officeSentMessages(t, out)[0]
	msgID := msg["id"].(string)
	if stored, found, err := e.store.GetMessage(e.ctx, msgID); err != nil || !found {
		t.Fatalf("stored handback message: found=%v err=%v", found, err)
	} else if got := strings.TrimSpace(string(stored.Mentions)); got != "[]" && got != "null" {
		t.Fatalf("stored mentions = %s, want none", got)
	}

	sends := e.waitSends(leaderA, 1)
	if len(sends) != 1 {
		t.Fatalf("leader A live sends = %d, want 1:\n%+v", len(sends), sends)
	}
	for _, want := range []string{handback, officeA, niumaA} {
		if !strings.Contains(sends[0].text, want) {
			t.Fatalf("leader delivery missing %q:\n%s", want, sends[0].text)
		}
	}
	// Let another coalescing window pass: the office-leader path must not
	// double-queue/duplicate the delivery or wake other agents.
	time.Sleep(200 * time.Millisecond)
	if got := len(e.rt.sendsFor(leaderA)); got != 1 {
		t.Fatalf("leader A sends after window = %d, want 1:\n%+v", got, e.rt.sendsFor(leaderA))
	}
	for label, id := range map[string]string{"author niuma": niumaA, "other leader": leaderB, "other niuma": niumaB} {
		if got := len(e.rt.sendsFor(id)); got != 0 {
			t.Fatalf("%s received %d unexpected sends:\n%+v", label, got, e.rt.sendsFor(id))
		}
	}
	// The leader's site is not moved by receiving the office message.
	if e.siteRow(leaderA) != roomA {
		t.Fatalf("leader A site = %s, want unchanged %s", e.siteRow(leaderA), roomA)
	}
	if e.siteRow(leaderB) != roomB {
		t.Fatalf("leader B site = %s, want unchanged %s", e.siteRow(leaderB), roomB)
	}
	members, err := e.store.RoomAgentMembers(e.ctx, officeA)
	if err != nil || len(members) != 2 {
		t.Fatalf("office members after handback = %+v err=%v, want leader+niuma", members, err)
	}
	for _, m := range members {
		if m.AgentID != leaderA && m.AgentID != niumaA {
			t.Fatalf("unexpected office member %+v", m)
		}
	}
	rows := officeRowsFor(t, e.store, leaderA, "applied")
	if len(rows) != 1 || rows[0].RoomID != officeA || rows[0].Seq != 1 {
		t.Fatalf("leader applied deliveries = %+v, want one office row seq1", rows)
	}
	if ids := parseDeliveryMessageIDs(rows[0].MessageIDs); len(ids) != 1 || ids[0] != msgID {
		t.Fatalf("delivery message ids = %v, want [%s]", ids, msgID)
	}
	if pending := officeRowsFor(t, e.store, leaderA, "pending"); len(pending) != 0 {
		t.Fatalf("pending deliveries after flush = %+v", pending)
	}
	if failed := officeRowsFor(t, e.store, leaderA, "failed"); len(failed) != 0 {
		t.Fatalf("failed deliveries = %+v", failed)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderA, rooms.RoomScope(officeA)); cursor < rows[0].Seq {
		t.Fatalf("leader office cursor = %d, want >= message seq/row seq %d", cursor, rows[0].Seq)
	}

	// Leader moves to another room; another niuma office message must still wake
	// / deliver without moving the leader's site.
	sharedRoom := e.createSharedRoom(t, "Handback review", leaderA)
	if _, err := e.app.RoomEnter(e.ctx, leaderA, sharedRoom); err != nil {
		t.Fatalf("leader room_enter shared room: %v", err)
	}
	if e.siteRow(leaderA) != sharedRoom {
		t.Fatalf("leader site after room enter = %s, want %s", e.siteRow(leaderA), sharedRoom)
	}
	secondHandback := "Second handback: review comments addressed at 38152a3"
	if _, toolErr := e.callTool(niumaA, "room_say", map[string]any{
		"roomId":   officeA,
		"mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{secondHandback}}},
	}); toolErr != nil {
		t.Fatalf("second niuma handback room_say: %v", toolErr)
	}
	sends = e.waitSends(leaderA, 2)
	if len(sends) != 2 || !strings.Contains(sends[1].text, secondHandback) || !strings.Contains(sends[1].text, officeA) {
		t.Fatalf("leader off-site delivery missing:\n%+v", sends)
	}
	time.Sleep(200 * time.Millisecond)
	if got := len(e.rt.sendsFor(leaderA)); got != 2 {
		t.Fatalf("leader sends after off-site delivery = %d, want 2", got)
	}
	if e.siteRow(leaderA) != sharedRoom {
		t.Fatalf("leader site after second delivery = %s, want %s", e.siteRow(leaderA), sharedRoom)
	}
	rows = officeRowsFor(t, e.store, leaderA, "applied")
	if len(rows) != 2 || rows[0].Seq != 1 || rows[1].Seq != 2 || rows[1].RoomID != officeA {
		t.Fatalf("applied deliveries after off-site handback = %+v", rows)
	}
	if failed := officeRowsFor(t, e.store, leaderA, "failed"); len(failed) != 0 {
		t.Fatalf("failed deliveries after off-site handback = %+v", failed)
	}
}

// TestOfficeNiumaMessagesWhenLeaderAlreadyInOfficeCoalesceOnce: when the
// leader is already sited in the office, the normal fanout and the office-
// leader path must queue each message once; a multi-message niuma batch still
// coalesces into one delivery row/wake, and later messages get the next seq.
func TestOfficeNiumaMessagesWhenLeaderAlreadyInOfficeCoalesceOnce(t *testing.T) {
	e := newM7EnvWindow(t, 110*time.Millisecond)
	leaderID, _ := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")
	if _, err := e.app.RoomEnter(e.ctx, leaderID, officeRoom); err != nil {
		t.Fatalf("leader room_enter office: %v", err)
	}
	if e.siteRow(leaderID) != officeRoom {
		t.Fatalf("leader site = %s, want office %s", e.siteRow(leaderID), officeRoom)
	}

	texts := []string{"handback one", "handback two", "handback three"}
	msgsPayload := make([]map[string]any, 0, len(texts))
	for _, text := range texts {
		msgsPayload = append(msgsPayload, map[string]any{"kind": "text", "content": []any{text}})
	}
	out, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{}, "messages": msgsPayload,
	})
	if toolErr != nil {
		t.Fatalf("niuma room_say batch: %v", toolErr)
	}
	sent := officeSentMessages(t, out)
	ids := make([]string, 0, len(sent))
	for _, m := range sent {
		ids = append(ids, m["id"].(string))
	}

	sends := e.waitSends(leaderID, 1)
	if len(sends) != 1 {
		t.Fatalf("leader sends = %d, want 1 coalesced batch:\n%+v", len(sends), sends)
	}
	time.Sleep(260 * time.Millisecond)
	sends = e.rt.sendsFor(leaderID)
	if len(sends) != 1 {
		t.Fatalf("leader sends after window = %d, want 1 (not one per raw message):\n%+v", len(sends), sends)
	}
	for _, want := range append(append([]string{}, texts...), officeRoom) {
		if !strings.Contains(sends[0].text, want) {
			t.Fatalf("coalesced envelope missing %q:\n%s", want, sends[0].text)
		}
	}
	if got := strings.Count(sends[0].text, "[text] "+niumaID); got != len(texts) {
		t.Fatalf("envelope contains %d niuma messages, want %d:\n%s", got, len(texts), sends[0].text)
	}
	rows := officeRowsFor(t, e.store, leaderID, "applied")
	if len(rows) != 1 || rows[0].Seq != 1 || rows[0].RoomID != officeRoom {
		t.Fatalf("applied rows after batch = %+v, want one office row seq1", rows)
	}
	rowIDs := parseDeliveryMessageIDs(rows[0].MessageIDs)
	if len(rowIDs) != len(ids) {
		t.Fatalf("delivery message ids = %v, want %v", rowIDs, ids)
	}
	for i := range ids {
		if rowIDs[i] != ids[i] {
			t.Fatalf("delivery message ids = %v, want %v", rowIDs, ids)
		}
	}
	latest, err := e.store.LatestSeq(e.ctx, officeRoom, "")
	if err != nil {
		t.Fatalf("latest office seq: %v", err)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(officeRoom)); cursor != latest {
		t.Fatalf("leader office cursor = %d, want %d (message seq, not row seq %d)", cursor, latest, rows[0].Seq)
	}

	// A later niuma message after the batch is caught up becomes seq 2.
	if _, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{"handback four"}}},
	}); toolErr != nil {
		t.Fatalf("later niuma room_say: %v", toolErr)
	}
	sends = e.waitSends(leaderID, 2)
	if len(sends) != 2 || !strings.Contains(sends[1].text, "handback four") {
		t.Fatalf("second delivery missing:\n%+v", sends)
	}
	time.Sleep(200 * time.Millisecond)
	if got := len(e.rt.sendsFor(leaderID)); got != 2 {
		t.Fatalf("leader sends after second message = %d, want 2", got)
	}
	rows = officeRowsFor(t, e.store, leaderID, "applied")
	if len(rows) != 2 || rows[0].Seq != 1 || rows[1].Seq != 2 || rows[1].RoomID != officeRoom {
		t.Fatalf("applied deliveries after second message = %+v", rows)
	}
	if ids := parseDeliveryMessageIDs(rows[1].MessageIDs); len(ids) != 1 {
		t.Fatalf("second delivery message ids = %v, want 1", ids)
	}
	if e.siteRow(leaderID) != officeRoom {
		t.Fatalf("leader site = %s, want unchanged office %s", e.siteRow(leaderID), officeRoom)
	}
}

// TestOfficeLeaderMixedRoomWindowDeliversBothRooms: a leader window that
// coalesces its own-site room message plus a niuma-authored office message
// must not lose either, must keep rows single-room, and must leave the site
// unchanged.
func TestOfficeLeaderMixedRoomWindowDeliversBothRooms(t *testing.T) {
	e := newM7EnvWindow(t, 300*time.Millisecond)
	leaderID, leaderRoom := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")
	if e.siteRow(leaderID) != leaderRoom {
		t.Fatalf("precondition: leader site = %s, want %s", e.siteRow(leaderID), leaderRoom)
	}
	bossMsg := e.bossSend(leaderRoom, "direct boss message in leader room")
	out, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{"handback in office"}}},
	})
	if toolErr != nil {
		t.Fatalf("niuma room_say: %v", toolErr)
	}
	niumaMsg := officeSentMessages(t, out)[0]
	niumaMsgID := niumaMsg["id"].(string)

	sends := e.waitSends(leaderID, 2)
	if len(sends) != 2 {
		t.Fatalf("leader sends = %d, want 2 (one row per room):\n%+v", len(sends), sends)
	}
	time.Sleep(350 * time.Millisecond)
	sends = e.rt.sendsFor(leaderID)
	if len(sends) != 2 {
		t.Fatalf("leader sends after window = %d, want 2:\n%+v", len(sends), sends)
	}
	joined := sends[0].text + "\n" + sends[1].text
	for _, want := range []string{"direct boss message in leader room", "handback in office", leaderRoom, officeRoom, niumaID} {
		if !strings.Contains(joined, want) {
			t.Fatalf("delivered envelopes missing %q:\n%s", want, joined)
		}
	}
	for _, text := range []string{"direct boss message in leader room", "handback in office"} {
		if got := strings.Count(joined, text); got != 1 {
			t.Fatalf("message %q delivered %d times, want once:\n%s", text, got, joined)
		}
	}
	rows := officeRowsFor(t, e.store, leaderID, "applied")
	if len(rows) != 2 {
		t.Fatalf("applied rows = %+v, want 2 single-room rows", rows)
	}
	byRoom := map[string]shared.Delivery{}
	for _, row := range rows {
		if _, dup := byRoom[row.RoomID]; dup {
			t.Fatalf("duplicate delivery row for room %s: %+v", row.RoomID, rows)
		}
		byRoom[row.RoomID] = row
	}
	leaderRow, ok := byRoom[leaderRoom]
	if !ok {
		t.Fatalf("no delivery row for leader room %s: %+v", leaderRoom, rows)
	}
	if ids := parseDeliveryMessageIDs(leaderRow.MessageIDs); len(ids) != 1 || ids[0] != bossMsg.ID {
		t.Fatalf("leader-room row ids = %v, want [%s]", ids, bossMsg.ID)
	}
	officeRow, ok := byRoom[officeRoom]
	if !ok {
		t.Fatalf("no delivery row for office %s: %+v", officeRoom, rows)
	}
	if ids := parseDeliveryMessageIDs(officeRow.MessageIDs); len(ids) != 1 || ids[0] != niumaMsgID {
		t.Fatalf("office row ids = %v, want [%s]", ids, niumaMsgID)
	}
	if leaderRow.Seq == officeRow.Seq {
		t.Fatalf("rows share seq %d: %+v", leaderRow.Seq, rows)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(leaderRoom)); cursor < bossMsg.Seq {
		t.Fatalf("leader-room cursor = %d, want >= %d", cursor, bossMsg.Seq)
	}
	storedNiumaMsg, found, err := e.store.GetMessage(e.ctx, niumaMsgID)
	if err != nil || !found {
		t.Fatalf("stored niuma message: found=%v err=%v", found, err)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(officeRoom)); cursor < storedNiumaMsg.Seq {
		t.Fatalf("office cursor = %d, want >= message seq %d", cursor, storedNiumaMsg.Seq)
	}
	if e.siteRow(leaderID) != leaderRoom {
		t.Fatalf("leader site = %s, want unchanged %s", e.siteRow(leaderID), leaderRoom)
	}
	if failed := officeRowsFor(t, e.store, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("failed rows = %+v", failed)
	}
}

// TestOfficeLeaderDeliveryWakesIdleLeaderOnNode: an idle leader whose node
// reports a sleeping runtime is woken by a niuma office Handback and receives
// the office room context, while its site stays in the leader room.
func TestOfficeLeaderDeliveryWakesIdleLeaderOnNode(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	leaderID, leaderRoom, niumaID, officeRoom, node, conn := officeNodeSetup(t, env, "node-office-wake")
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "sess-office", nowString()); err != nil {
		t.Fatalf("set leader idle: %v", err)
	}
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(leaderID, nodewire.ProcessStateSleeping, "sess-office"),
	}})

	handback := "Handback: ready for review in office"
	out, toolErr := env.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{handback}}},
	})
	if toolErr != nil {
		t.Fatalf("niuma handback room_say: %v", toolErr)
	}
	outMap, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("room_say result shape = %#v", out)
	}
	msgID := officeSentMessages(t, outMap)[0]["id"].(string)

	applied := m64WaitDeliveries(t, env, leaderID, "applied", 1)
	if len(applied) != 1 || applied[0].RoomID != officeRoom || applied[0].Seq != 1 {
		t.Fatalf("applied rows = %+v, want one office row seq1", applied)
	}
	if ids := parseDeliveryMessageIDs(applied[0].MessageIDs); len(ids) != 1 || ids[0] != msgID {
		t.Fatalf("delivery message ids = %v, want [%s]", ids, msgID)
	}
	starts := officeStartFramesFor(t, conn, leaderID)
	if len(starts) != 1 {
		t.Fatalf("leader hub.agent.start frames = %d, want 1 implicit wake", len(starts))
	}
	var start nodewire.AgentStart
	if err := json.Unmarshal(starts[0].Payload, &start); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if start.AgentID != leaderID || start.Spec.SessionID != "sess-office" {
		t.Fatalf("wake start = agent:%q session:%q, want %q/sess-office", start.AgentID, start.Spec.SessionID, leaderID)
	}
	delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
	if len(delivers) != 1 {
		t.Fatalf("deliver frames = %d, want 1", len(delivers))
	}
	var deliver nodewire.AgentDeliver
	if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil {
		t.Fatalf("decode deliver: %v", err)
	}
	if deliver.Seq != applied[0].Seq || deliver.DeliveryID != applied[0].ID {
		t.Fatalf("deliver wire = seq %d id %s, want seq %d id %s", deliver.Seq, deliver.DeliveryID, applied[0].Seq, applied[0].ID)
	}
	for _, want := range []string{handback, officeRoom, niumaID} {
		if !strings.Contains(deliver.Text, want) {
			t.Fatalf("wake deliver missing %q:\n%s", want, deliver.Text)
		}
	}
	if got := officeCurrentSite(t, ctx, env.app, leaderID); got != leaderRoom {
		t.Fatalf("leader site = %s, want unchanged %s", got, leaderRoom)
	}
	if got := officeCurrentSite(t, ctx, env.app, niumaID); got != officeRoom {
		t.Fatalf("niuma site = %s, want unchanged %s", got, officeRoom)
	}
	if failed := officeRowsFor(t, env.store, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("failed rows = %+v", failed)
	}
}

// TestOfficeLeaderPendingDeliveryReplaysAfterSiteChangeAndReconnect: an
// office Handback persisted pending while the node is offline must survive the
// leader's site moving to another room, then wake/replay on node.hello without
// moving the leader's site.
func TestOfficeLeaderPendingDeliveryReplaysAfterSiteChangeAndReconnect(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	leaderID, leaderRoom, niumaID, officeRoom, node, conn := officeNodeSetup(t, env, "node-office-replay")
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "sess-office", nowString()); err != nil {
		t.Fatalf("set leader idle: %v", err)
	}
	env.app.UnregisterNodeConnection(node.ID, conn)

	handback := "Handback: pending offline replay"
	out, toolErr := env.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{handback}}},
	})
	if toolErr != nil {
		t.Fatalf("niuma handback room_say: %v", toolErr)
	}
	outMap, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("room_say result shape = %#v", out)
	}
	sent := officeSentMessages(t, outMap)[0]
	msgID := sent["id"].(string)
	stored, found, err := env.store.GetMessage(ctx, msgID)
	if err != nil || !found {
		t.Fatalf("stored handback message: found=%v err=%v", found, err)
	}

	pending := m64WaitDeliveries(t, env, leaderID, "pending", 1)
	if len(pending) != 1 || pending[0].RoomID != officeRoom {
		t.Fatalf("pending rows = %+v, want one office row", pending)
	}
	if ids := parseDeliveryMessageIDs(pending[0].MessageIDs); len(ids) != 1 || ids[0] != msgID {
		t.Fatalf("pending message ids = %v, want [%s]", ids, msgID)
	}
	pendingID, pendingSeq := pending[0].ID, pending[0].Seq
	if cursor, _ := env.store.CursorGet(ctx, leaderID, rooms.RoomScope(officeRoom)); cursor != 0 {
		t.Fatalf("cursor advanced to %d while node offline", cursor)
	}
	if got := officeCurrentSite(t, ctx, env.app, leaderID); got != leaderRoom {
		t.Fatalf("leader site = %s, want %s", got, leaderRoom)
	}

	// Move the leader to another room while the delivery is still pending: the
	// site change must preserve this office-leader row (not cancel it stale).
	sharedRoom := env.createSharedRoom(t, "Handback sync", leaderID)
	if _, err := env.app.RoomEnter(ctx, leaderID, sharedRoom); err != nil {
		t.Fatalf("leader room_enter shared room: %v", err)
	}
	if got := officeCurrentSite(t, ctx, env.app, leaderID); got != sharedRoom {
		t.Fatalf("leader site after room enter = %s, want %s", got, sharedRoom)
	}
	time.Sleep(100 * time.Millisecond)
	if failed := m65RowsOf(env, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("office row was cancelled by site change: %+v", failed)
	}
	stillPending := m65RowsOf(env, leaderID, "pending")
	if len(stillPending) != 1 || stillPending[0].ID != pendingID || stillPending[0].Seq != pendingSeq {
		t.Fatalf("pending rows after site change = %+v, want original %s seq %d", stillPending, pendingID, pendingSeq)
	}
	if got := officeCurrentSite(t, ctx, env.app, leaderID); got != sharedRoom {
		t.Fatalf("leader site before reconnect = %s, want %s", got, sharedRoom)
	}

	// Reconnect: node.hello reports the runtime stopped with the DB session;
	// replay must wake it and deliver the pending office row in seq order.
	env.app.RegisterNodeConnection(node.ID, conn)
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{{
		AgentID: leaderID, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-office", LastAppliedSeq: 0,
	}}})
	applied := m64WaitDeliveries(t, env, leaderID, "applied", 1)
	if len(applied) != 1 || applied[0].ID != pendingID || applied[0].Seq != pendingSeq || applied[0].RoomID != officeRoom {
		t.Fatalf("applied rows after replay = %+v, want original %s seq %d", applied, pendingID, pendingSeq)
	}
	if failed := m65RowsOf(env, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("failed rows after replay = %+v", failed)
	}
	starts := officeStartFramesFor(t, conn, leaderID)
	if len(starts) != 1 {
		t.Fatalf("leader hub.agent.start frames = %d, want 1 wake on replay", len(starts))
	}
	var start nodewire.AgentStart
	if err := json.Unmarshal(starts[0].Payload, &start); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if start.AgentID != leaderID || start.Spec.SessionID != "sess-office" {
		t.Fatalf("replay wake start = agent:%q session:%q, want %q/sess-office", start.AgentID, start.Spec.SessionID, leaderID)
	}
	delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
	if len(delivers) != 1 {
		t.Fatalf("deliver frames after replay = %d, want 1", len(delivers))
	}
	var deliver nodewire.AgentDeliver
	if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil {
		t.Fatalf("decode deliver: %v", err)
	}
	if deliver.Seq != pendingSeq || deliver.DeliveryID != pendingID {
		t.Fatalf("replay deliver = seq %d id %s, want seq %d id %s", deliver.Seq, deliver.DeliveryID, pendingSeq, pendingID)
	}
	for _, want := range []string{handback, officeRoom, niumaID} {
		if !strings.Contains(deliver.Text, want) {
			t.Fatalf("replay deliver missing %q:\n%s", want, deliver.Text)
		}
	}
	waitUntil(t, "leader office cursor after replay", func() bool {
		cursor, _ := env.store.CursorGet(ctx, leaderID, rooms.RoomScope(officeRoom))
		return cursor >= stored.Seq
	})
	if got := officeCurrentSite(t, ctx, env.app, leaderID); got != sharedRoom {
		t.Fatalf("leader site after replay = %s, want unchanged %s", got, sharedRoom)
	}
}

// TestOfficeLeaderGuaranteeNotBroadened pins the narrow scope: a niuma message
// in a non-office room does not push to a leader sited elsewhere, and only
// niuma-authored office messages qualify (not leader-authored messages).
func TestOfficeLeaderGuaranteeNotBroadened(t *testing.T) {
	e := newM7EnvWindow(t, 80*time.Millisecond)
	leaderID, leaderRoom := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")
	sharedRoom := e.createSharedRoom(t, "Non-office", leaderID, niumaID)
	if _, err := e.app.RoomEnter(e.ctx, leaderID, sharedRoom); err != nil {
		t.Fatalf("leader room_enter shared room: %v", err)
	}
	if e.siteRow(leaderID) != sharedRoom {
		t.Fatalf("leader shared room site = %s, want %s", e.siteRow(leaderID), sharedRoom)
	}
	if e.siteRow(niumaID) != officeRoom {
		t.Fatalf("niuma shared room site = %s, want fixed office %s", e.siteRow(niumaID), officeRoom)
	}
	if _, err := e.app.RoomEnter(e.ctx, leaderID, leaderRoom); err != nil {
		t.Fatalf("leader leave shared room to leader room: %v", err)
	}
	if e.siteRow(leaderID) != leaderRoom {
		t.Fatalf("leader site = %s, want %s", e.siteRow(leaderID), leaderRoom)
	}

	// niuma posts in the shared room (non-office) with mentions=[]: the leader
	// is sited elsewhere, so no delivery/wakeup is generated.
	if _, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": sharedRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{"shared-room note, not an office handback"}}},
	}); toolErr != nil {
		t.Fatalf("niuma shared room room_say: %v", toolErr)
	}
	time.Sleep(180 * time.Millisecond)
	if got := len(e.rt.sendsFor(leaderID)); got != 0 {
		t.Fatalf("non-office niuma message pushed to leader sited elsewhere: %d sends\n%+v", got, e.rt.sendsFor(leaderID))
	}
	if e.siteRow(leaderID) != leaderRoom {
		t.Fatalf("leader site = %s, want %s", e.siteRow(leaderID), leaderRoom)
	}

	// Structural helper rejects leader-authored and non-office messages.
	leaderAuthored := shared.Message{ID: "msg_office_leader_author", RoomID: officeRoom, AuthorID: leaderID, AuthorKind: shared.RoleLeader, Content: shared.TextContent("leader note")}
	if lid, ok, err := e.app.officeLeaderForNiumaMessage(e.ctx, e.store, leaderAuthored); err != nil || ok || lid != "" {
		t.Fatalf("leader-authored office message routed: leader=%q ok=%v err=%v", lid, ok, err)
	}
	sharedNiuma := shared.Message{ID: "msg_shared_niuma_author", RoomID: sharedRoom, AuthorID: niumaID, AuthorKind: shared.RoleNiuma, Content: shared.TextContent("shared-room note")}
	if lid, ok, err := e.app.officeLeaderForNiumaMessage(e.ctx, e.store, sharedNiuma); err != nil || ok || lid != "" {
		t.Fatalf("non-office niuma message routed: leader=%q ok=%v err=%v", lid, ok, err)
	}
	officeNiuma := shared.Message{ID: "msg_office_niuma_author", RoomID: officeRoom, AuthorID: niumaID, AuthorKind: shared.RoleNiuma, Content: shared.TextContent("office note")}
	if lid, ok, err := e.app.officeLeaderForNiumaMessage(e.ctx, e.store, officeNiuma); err != nil || !ok || lid != leaderID {
		t.Fatalf("niuma office message route = leader:%q ok=%v err=%v, want %s/true", lid, ok, err, leaderID)
	}
}

// TestOfficeLeaderQueuedHandbackSurvivesRoomEnterBeforeFlush covers the
// unflushed-batch variant of the site-change hazard: a handback is queued in
// the coalescing window (no delivery row yet), then the leader room_enters
// another room before the window fires. Only stale old-site messages may be
// dropped; the handback must be retained and delivered once with office
// context, and the leader's site must remain the newly entered room.
func TestOfficeLeaderQueuedHandbackSurvivesRoomEnterBeforeFlush(t *testing.T) {
	e := newM7EnvWindow(t, 400*time.Millisecond)
	leaderID, leaderRoom := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")
	sharedRoom := e.createSharedRoom(t, "Sync", leaderID)
	if _, err := e.app.RoomEnter(e.ctx, leaderID, sharedRoom); err != nil {
		t.Fatalf("leader room_enter shared room: %v", err)
	}
	if e.siteRow(leaderID) != sharedRoom {
		t.Fatalf("leader site = %s, want shared room %s", e.siteRow(leaderID), sharedRoom)
	}
	// Old-site message queued in the same unflushed window as the handback.
	staleMsg := e.bossSend(sharedRoom, "stale old-site message")

	handback := "Handback: queued before room_enter flush"
	out, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{handback}}},
	})
	if toolErr != nil {
		t.Fatalf("niuma handback room_say: %v", toolErr)
	}
	msgID := officeSentMessages(t, out)[0]["id"].(string)
	stored, found, err := e.store.GetMessage(e.ctx, msgID)
	if err != nil || !found {
		t.Fatalf("stored handback message: found=%v err=%v", found, err)
	}
	if got := len(e.rt.sendsFor(leaderID)); got != 0 {
		t.Fatalf("precondition: handback should still be queued unflushed, got %d sends", got)
	}

	// Site changes before the window fires: old-site queue must drop the stale
	// message but retain the niuma-authored office handback.
	if _, err := e.app.RoomEnter(e.ctx, leaderID, leaderRoom); err != nil {
		t.Fatalf("leader room_enter leader room: %v", err)
	}
	if e.siteRow(leaderID) != leaderRoom {
		t.Fatalf("leader site = %s, want new room %s", e.siteRow(leaderID), leaderRoom)
	}
	sends := e.waitSends(leaderID, 1)
	if len(sends) != 1 {
		t.Fatalf("leader sends = %d, want 1 retained handback:\n%+v", len(sends), sends)
	}
	time.Sleep(480 * time.Millisecond)
	sends = e.rt.sendsFor(leaderID)
	if len(sends) != 1 {
		t.Fatalf("leader sends after window = %d, want 1 (no duplicate):\n%+v", len(sends), sends)
	}
	for _, want := range []string{handback, officeRoom, niumaID} {
		if !strings.Contains(sends[0].text, want) {
			t.Fatalf("retained handback delivery missing %q:\n%s", want, sends[0].text)
		}
	}
	if strings.Contains(sends[0].text, "stale old-site message") {
		t.Fatalf("stale old-site message leaked into retained delivery:\n%s", sends[0].text)
	}
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("leader site = %s, want unchanged new room %s", got, leaderRoom)
	}
	rows := officeRowsFor(t, e.store, leaderID, "applied")
	if len(rows) != 1 || rows[0].RoomID != officeRoom || rows[0].Seq != 1 {
		t.Fatalf("applied rows = %+v, want one office row seq1", rows)
	}
	if ids := parseDeliveryMessageIDs(rows[0].MessageIDs); len(ids) != 1 || ids[0] != msgID {
		t.Fatalf("delivery ids = %v, want [%s]", ids, msgID)
	}
	if pending := officeRowsFor(t, e.store, leaderID, "pending"); len(pending) != 0 {
		t.Fatalf("pending rows after retained delivery = %+v", pending)
	}
	if failed := officeRowsFor(t, e.store, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("failed rows after retained delivery = %+v", failed)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(officeRoom)); cursor < stored.Seq {
		t.Fatalf("office cursor = %d, want >= %d", cursor, stored.Seq)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(sharedRoom)); cursor >= staleMsg.Seq {
		t.Fatalf("dropped old-site cursor advanced to %d (message seq %d)", cursor, staleMsg.Seq)
	}
}

// TestOfficeLeaderQueuedHandbackSurvivesBossForceRecallBeforeFlush covers the
// reviewer's force-recall variant: while the handback is still in the
// coalescing window, Boss posts in the leader room and force-recalls the
// leader. The handback and Boss ping must both be delivered exactly once (the
// handback with office context), without duplicating the Boss message queued
// by both force-recall backlog and normal fanout, and the site must remain the
// leader room.
func TestOfficeLeaderQueuedHandbackSurvivesBossForceRecallBeforeFlush(t *testing.T) {
	e := newM7EnvWindow(t, 400*time.Millisecond)
	leaderID, leaderRoom := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")
	sharedRoom := e.createSharedRoom(t, "Sync", leaderID)
	if _, err := e.app.RoomEnter(e.ctx, leaderID, sharedRoom); err != nil {
		t.Fatalf("leader room_enter shared room: %v", err)
	}
	if e.siteRow(leaderID) != sharedRoom {
		t.Fatalf("leader site = %s, want shared room %s", e.siteRow(leaderID), sharedRoom)
	}
	handback := "Handback: queued before boss force recall"
	out, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{},
		"messages": []map[string]any{{"kind": "text", "content": []any{handback}}},
	})
	if toolErr != nil {
		t.Fatalf("niuma handback room_say: %v", toolErr)
	}
	msgID := officeSentMessages(t, out)[0]["id"].(string)
	stored, found, err := e.store.GetMessage(e.ctx, msgID)
	if err != nil || !found {
		t.Fatalf("stored handback message: found=%v err=%v", found, err)
	}
	if got := len(e.rt.sendsFor(leaderID)); got != 0 {
		t.Fatalf("precondition: handback should still be queued unflushed, got %d sends", got)
	}

	// Boss posts in the leader room within the window: this force-recalls the
	// leader (site change) and inserts a new leader-room message for backlog +
	// fanout.
	bossMsg := e.bossSend(leaderRoom, "boss ping force recall")
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("leader site after force recall = %s, want %s", got, leaderRoom)
	}
	sends := e.waitSends(leaderID, 2)
	if len(sends) != 2 {
		t.Fatalf("leader sends = %d, want 2 (retained handback + boss ping):\n%+v", len(sends), sends)
	}
	time.Sleep(480 * time.Millisecond)
	sends = e.rt.sendsFor(leaderID)
	if len(sends) != 2 {
		t.Fatalf("leader sends after window = %d, want 2:\n%+v", len(sends), sends)
	}
	joined := sends[0].text + "\n" + sends[1].text
	for _, want := range []string{handback, "boss ping force recall", officeRoom, leaderRoom, niumaID} {
		if !strings.Contains(joined, want) {
			t.Fatalf("delivered envelopes missing %q:\n%s", want, joined)
		}
	}
	for _, text := range []string{handback, "boss ping force recall"} {
		if got := strings.Count(joined, text); got != 1 {
			t.Fatalf("message %q delivered %d times, want once:\n%s", text, got, joined)
		}
	}
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("leader site = %s, want unchanged %s", got, leaderRoom)
	}
	rows := officeRowsFor(t, e.store, leaderID, "applied")
	if len(rows) != 2 {
		t.Fatalf("applied rows = %+v, want 2 (office + leader room)", rows)
	}
	byRoom := map[string]shared.Delivery{}
	for _, row := range rows {
		if _, dup := byRoom[row.RoomID]; dup {
			t.Fatalf("duplicate delivery row for room %s: %+v", row.RoomID, rows)
		}
		byRoom[row.RoomID] = row
	}
	officeRow, ok := byRoom[officeRoom]
	if !ok {
		t.Fatalf("missing office delivery row: %+v", rows)
	}
	if ids := parseDeliveryMessageIDs(officeRow.MessageIDs); len(ids) != 1 || ids[0] != msgID {
		t.Fatalf("office row ids = %v, want [%s]", ids, msgID)
	}
	leaderRow, ok := byRoom[leaderRoom]
	if !ok {
		t.Fatalf("missing leader-room delivery row: %+v", rows)
	}
	if ids := parseDeliveryMessageIDs(leaderRow.MessageIDs); len(ids) != 1 || ids[0] != bossMsg.ID {
		t.Fatalf("leader-room row ids = %v, want [%s]", ids, bossMsg.ID)
	}
	if officeRow.Seq == leaderRow.Seq {
		t.Fatalf("rows share seq %d: %+v", officeRow.Seq, rows)
	}
	if pending := officeRowsFor(t, e.store, leaderID, "pending"); len(pending) != 0 {
		t.Fatalf("pending rows = %+v", pending)
	}
	if failed := officeRowsFor(t, e.store, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("failed rows = %+v", failed)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(officeRoom)); cursor < stored.Seq {
		t.Fatalf("office cursor = %d, want >= %d", cursor, stored.Seq)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(leaderRoom)); cursor < bossMsg.Seq {
		t.Fatalf("leader-room cursor = %d, want >= %d", cursor, bossMsg.Seq)
	}
}

// TestOfficeLeaderQueuedHandbacksDedupeWhenReturningToOfficeBeforeFlush: the
// leader returns to the office (the retained messages' own room) before flush;
// the office backlog and retained batch contain the same two niuma messages, so
// they must be delivered once each, in order, in one coalesced row.
func TestOfficeLeaderQueuedHandbacksDedupeWhenReturningToOfficeBeforeFlush(t *testing.T) {
	e := newM7EnvWindow(t, 400*time.Millisecond)
	leaderID, _ := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")
	sharedRoom := e.createSharedRoom(t, "Sync", leaderID)
	if _, err := e.app.RoomEnter(e.ctx, leaderID, sharedRoom); err != nil {
		t.Fatalf("leader room_enter shared room: %v", err)
	}
	if e.siteRow(leaderID) != sharedRoom {
		t.Fatalf("leader site = %s, want shared room %s", e.siteRow(leaderID), sharedRoom)
	}
	texts := []string{"handback one queued before return", "handback two queued before return"}
	payload := make([]map[string]any, 0, len(texts))
	for _, text := range texts {
		payload = append(payload, map[string]any{"kind": "text", "content": []any{text}})
	}
	out, toolErr := e.callTool(niumaID, "room_say", map[string]any{
		"roomId": officeRoom, "mentions": []string{}, "messages": payload,
	})
	if toolErr != nil {
		t.Fatalf("niuma handbacks room_say: %v", toolErr)
	}
	sent := officeSentMessages(t, out)
	ids := make([]string, 0, len(sent))
	for _, m := range sent {
		ids = append(ids, m["id"].(string))
	}
	if got := len(e.rt.sendsFor(leaderID)); got != 0 {
		t.Fatalf("precondition: handbacks should still be queued unflushed, got %d sends", got)
	}

	if _, err := e.app.RoomEnter(e.ctx, leaderID, officeRoom); err != nil {
		t.Fatalf("leader room_enter office: %v", err)
	}
	if got := e.siteRow(leaderID); got != officeRoom {
		t.Fatalf("leader site = %s, want office %s", got, officeRoom)
	}
	sends := e.waitSends(leaderID, 1)
	if len(sends) != 1 {
		t.Fatalf("leader sends = %d, want 1 coalesced retained batch:\n%+v", len(sends), sends)
	}
	time.Sleep(480 * time.Millisecond)
	sends = e.rt.sendsFor(leaderID)
	if len(sends) != 1 {
		t.Fatalf("leader sends after window = %d, want 1 (no duplicate):\n%+v", len(sends), sends)
	}
	firstIdx := strings.Index(sends[0].text, texts[0])
	secondIdx := strings.Index(sends[0].text, texts[1])
	if firstIdx < 0 || secondIdx < 0 || firstIdx >= secondIdx {
		t.Fatalf("retained handbacks missing/out of order:\n%s", sends[0].text)
	}
	for _, text := range texts {
		if got := strings.Count(sends[0].text, text); got != 1 {
			t.Fatalf("handback %q delivered %d times, want once:\n%s", text, got, sends[0].text)
		}
	}
	rows := officeRowsFor(t, e.store, leaderID, "applied")
	if len(rows) != 1 || rows[0].RoomID != officeRoom || rows[0].Seq != 1 {
		t.Fatalf("applied rows = %+v, want one office row seq1", rows)
	}
	rowIDs := parseDeliveryMessageIDs(rows[0].MessageIDs)
	if len(rowIDs) != len(ids) {
		t.Fatalf("delivery ids = %v, want %v", rowIDs, ids)
	}
	for i := range ids {
		if rowIDs[i] != ids[i] {
			t.Fatalf("delivery ids = %v, want %v", rowIDs, ids)
		}
	}
	latest, err := e.store.LatestSeq(e.ctx, officeRoom, "")
	if err != nil {
		t.Fatalf("latest office seq: %v", err)
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(officeRoom)); cursor != latest {
		t.Fatalf("office cursor = %d, want %d", cursor, latest)
	}
	if got := e.siteRow(leaderID); got != officeRoom {
		t.Fatalf("leader site = %s, want unchanged office %s", got, officeRoom)
	}
	if pending := officeRowsFor(t, e.store, leaderID, "pending"); len(pending) != 0 {
		t.Fatalf("pending rows = %+v", pending)
	}
	if failed := officeRowsFor(t, e.store, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("failed rows = %+v", failed)
	}
}
