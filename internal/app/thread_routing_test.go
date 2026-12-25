package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

func newOfficeWithNiuma(t *testing.T, names ...string) (e *m7Env, leaderID, leaderRoom, office string, niumaIDs []string) {
	t.Helper()
	e = newM7EnvWindow(t, 20*time.Millisecond)
	leaderID, leaderRoom = e.createLeader("Leader")
	for i, name := range names {
		id, roomID := e.createNiuma(leaderID, name)
		if i == 0 {
			office = roomID
		} else if roomID != office {
			t.Fatalf("niuma %s room = %s, want shared office %s", name, roomID, office)
		}
		niumaIDs = append(niumaIDs, id)
	}
	return e, leaderID, leaderRoom, office, niumaIDs
}

func sayInOffice(t *testing.T, e *m7Env, agentID, roomID, threadRootID string, mentions []string, text string) map[string]any {
	t.Helper()
	args := map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{text}}},
	}
	if threadRootID != "" {
		args["threadRootId"] = threadRootID
	}
	if mentions != nil {
		args["mentions"] = mentions
	}
	out, terr := e.callTool(agentID, "room_say", args)
	if terr != nil {
		t.Fatalf("room_say %s in %s: %v", agentID, roomID, terr)
	}
	return officeSentMessages(t, out)[0]
}

func messageSeq(t *testing.T, m map[string]any) int64 {
	t.Helper()
	seq, ok := m["seq"].(float64)
	if !ok {
		t.Fatalf("message seq missing in %#v", m)
	}
	return int64(seq)
}

func messageID(t *testing.T, m map[string]any) string {
	t.Helper()
	id, _ := m["id"].(string)
	if id == "" {
		t.Fatalf("message id missing in %#v", m)
	}
	return id
}

func roomReadSeqs(t *testing.T, e *m7Env, agentID string, args map[string]any) []int64 {
	t.Helper()
	out, terr := e.callTool(agentID, "room_read", args)
	if terr != nil {
		t.Fatalf("room_read %s: %v", agentID, terr)
	}
	if out["truncated"] == true {
		if dir, _ := out["tmpDir"].(string); dir != "" {
			if raw, rerr := os.ReadFile(filepath.Join(dir, "output.txt")); rerr == nil {
				var full map[string]any
				if json.Unmarshal(raw, &full) == nil {
					out = full
				}
			}
		}
	}
	raw, _ := out["messages"].([]any)
	seqs := make([]int64, 0, len(raw))
	for _, item := range raw {
		seqs = append(seqs, messageSeq(t, item.(map[string]any)))
	}
	return seqs
}

// TestThreadUnifiedSeqAndRouting covers the room-global seq (main + threads
// interleave), thread reply resolution to the root, leader remote delivery via
// the office exception, and the room timeline / thread-filtered page views.
func TestThreadUnifiedSeqAndRouting(t *testing.T) {
	e, leader, leaderRoom, office, niuma := newOfficeWithNiuma(t, "阿牛", "阿花")
	a, b := niuma[0], niuma[1]

	root := sayInOffice(t, e, leader, office, "", []string{a}, "root for A")
	if got := messageSeq(t, root); got != 1 {
		t.Fatalf("root seq = %d, want 1", got)
	}
	e.waitSends(a, 1)
	e.waitCaughtUp(a, office)

	// Leader leaves the office; a niuma thread reply must still reach it.
	if _, err := e.app.RoomEnter(e.ctx, leader, leaderRoom); err != nil {
		t.Fatalf("leader room_enter leader room: %v", err)
	}
	reply1 := sayInOffice(t, e, a, office, messageID(t, root), nil, "first reply")
	if got := messageSeq(t, reply1); got != 2 {
		t.Fatalf("thread reply seq = %d, want 2 (global room seq)", got)
	}
	if got, _ := reply1["threadRootId"].(string); got != messageID(t, root) {
		t.Fatalf("threadRootId = %q, want %q", got, messageID(t, root))
	}
	leaderSends := e.waitSends(leader, 1)
	if len(leaderSends) == 0 {
		t.Fatalf("leader did not receive remote niuma thread reply")
	}
	env := leaderSends[len(leaderSends)-1].text
	if !strings.Contains(env, "first reply") || !strings.Contains(env, "在 #1「root for A」的 thread 里：first reply") {
		t.Fatalf("thread delivery missing thread context:\n%s", env)
	}
	// Non-participating niuma never receives the thread reply.
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(b)); got != 0 {
		t.Fatalf("non-participant B received %d sends:\n%+v", got, e.rt.sendsFor(b))
	}

	// Replying to a message inside the thread resolves to the same root.
	reply2 := sayInOffice(t, e, a, office, messageID(t, reply1), nil, "second reply")
	if got := messageSeq(t, reply2); got != 3 {
		t.Fatalf("second thread reply seq = %d, want 3", got)
	}
	if got, _ := reply2["threadRootId"].(string); got != messageID(t, root) {
		t.Fatalf("reply-to-thread threadRootId = %q, want root %q", got, messageID(t, root))
	}

	// A niuma main message without mentions gets the next global seq and goes
	// to the leader only.
	fromB := sayInOffice(t, e, b, office, "", nil, "from B")
	if got := messageSeq(t, fromB); got != 4 {
		t.Fatalf("niuma main seq = %d, want 4", got)
	}

	mainPage, err := e.app.ListMessagesPage(context.Background(), office, "", 0, 50)
	if err != nil {
		t.Fatalf("room timeline page: %v", err)
	}
	if len(mainPage.Messages) != 4 || mainPage.Messages[0].Seq != 1 || mainPage.Messages[1].Seq != 2 ||
		mainPage.Messages[2].Seq != 3 || mainPage.Messages[3].Seq != 4 {
		t.Fatalf("room timeline page = %+v, want seqs 1,2,3,4", mainPage.Messages)
	}
	if mainPage.LatestSeq != 4 {
		t.Fatalf("main page latestSeq = %d, want room-global 4", mainPage.LatestSeq)
	}
	threadPage, err := e.app.ListMessagesPage(context.Background(), office, messageID(t, root), 0, 50)
	if err != nil {
		t.Fatalf("thread page: %v", err)
	}
	if len(threadPage.Messages) != 2 || threadPage.Messages[0].Seq != 2 || threadPage.Messages[1].Seq != 3 {
		t.Fatalf("thread page = %+v, want seqs 2,3", threadPage.Messages)
	}
	latest, err := e.store.LatestSeq(context.Background(), office, "")
	if err != nil || latest != 4 {
		t.Fatalf("LatestSeq = %d err=%v, want 4", latest, err)
	}
}

// TestOfficeMainAndThreadRouting covers the PRD 4.4 table: leader main @,
// leader main broadcast, niuma main to leader, niuma main @ another niuma, and
// thread participants (non-participants never receive thread messages).
func TestOfficeMainAndThreadRouting(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛", "阿花")
	a, b := niuma[0], niuma[1]

	sayInOffice(t, e, leader, office, "", []string{a}, "only A")
	e.waitSends(a, 1)
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(b)); got != 0 {
		t.Fatalf("leader @A main leaked to B: %d sends", got)
	}

	sayInOffice(t, e, leader, office, "", nil, "everyone")
	e.waitSends(a, 2)
	e.waitSends(b, 1)
	time.Sleep(40 * time.Millisecond)
	if gets := e.rt.sendsFor(b); len(gets) == 0 || !strings.Contains(gets[len(gets)-1].text, "everyone") {
		t.Fatalf("leader broadcast missing for B:\n%+v", gets)
	}

	// Niuma main without @ -> leader only (A/B are caught up here).
	sayInOffice(t, e, b, office, "", nil, "to leader")
	e.waitSends(leader, 1)
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(a)); got != 2 {
		t.Fatalf("niuma main without mentions leaked to A: %d sends, want 2", got)
	}

	// Niuma main @A -> A and the leader.
	sayInOffice(t, e, b, office, "", []string{a}, "for A from B")
	e.waitSends(a, 3)
	e.waitSends(leader, 2)
	if gets := e.rt.sendsFor(a); !strings.Contains(gets[len(gets)-1].text, "for A from B") {
		t.Fatalf("niuma main @A not delivered to A:\n%+v", gets)
	}

	// A thread reply by B -> leader + participants (B is author, A is not a
	// participant, so only the leader gets it).
	root := sayInOffice(t, e, leader, office, "", []string{a}, "root")
	// root is authored by leader; A receives it; B does not.
	e.waitSends(a, 4)
	time.Sleep(60 * time.Millisecond)
	baseB := len(e.rt.sendsFor(b))
	baseA := len(e.rt.sendsFor(a))
	e.waitCaughtUp(a, office)
	// B can open a thread on the root (B speaks -> participant, sees thread).
	// Move A out of the picture by checking B's thread reply reaches leader
	// but not A (A is not a participant of B's reply; root @A is only a root
	// follower for the root's thread, so A would be participant if it were the
	// same thread; use a fresh root authored by B instead).
	rootB := sayInOffice(t, e, b, office, "", nil, "root B main")
	e.waitSends(leader, 3)
	e.waitCaughtUp(b, office)
	e.waitSends(a, 5) // leader broadcast "root B main" (no mentions)
	// B replies inside its own root thread: only the leader and participants
	// should get it; A is a non-participant.
	sayInOffice(t, e, b, office, messageID(t, rootB), nil, "B private thread")
	getsLeader := e.waitSends(leader, 4)
	if len(getsLeader) == 0 || !strings.Contains(getsLeader[len(getsLeader)-1].text, "B private thread") {
		t.Fatalf("leader missing B thread reply:\n%+v", getsLeader)
	}
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(a)); got > baseA+1 {
		t.Fatalf("A received B thread reply unexpectedly: A sends %d -> %d (baseB=%d)", baseA, got, baseB)
	}
	_ = root
}

// TestThreadInviteReadAndNoAutoJoin covers mid-thread @ invite (this message +
// root as one ordered batch, earlier replies not sent), participant delivery
// afterwards, and that reading a thread never joins it.
func TestThreadInviteReadAndNoAutoJoin(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛", "阿花")
	a, b := niuma[0], niuma[1]

	root := sayInOffice(t, e, leader, office, "", []string{a}, "Frame 写好了，请按这个方案开始做")
	rootID := messageID(t, root)
	e.waitSends(a, 1)
	e.waitCaughtUp(a, office)

	first := sayInOffice(t, e, a, office, rootID, nil, "first detail")
	e.waitSends(leader, 1)
	e.waitCaughtUp(a, office)

	// B may explicitly read the thread (root + replies) without joining;
	// future replies are still not delivered to B.
	if seqs := roomReadSeqs(t, e, b, map[string]any{"roomId": office, "threadRootId": rootID}); len(seqs) != 2 || seqs[0] != messageSeq(t, root) || seqs[1] != messageSeq(t, first) {
		t.Fatalf("B thread read = %v, want [%d %d]", seqs, messageSeq(t, root), messageSeq(t, first))
	}
	if joined, err := e.store.IsThreadFollower(context.Background(), rootID, b); err != nil || joined {
		t.Fatalf("reading thread joined B: joined=%v err=%v", joined, err)
	}
	sayInOffice(t, e, a, office, rootID, nil, "between us")
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(b)); got != 0 {
		t.Fatalf("non-participant B received thread replies after reading: %d", got)
	}

	invite := sayInOffice(t, e, a, office, rootID, []string{b}, "please review B")
	bSends := e.waitSends(b, 1)
	if len(bSends) != 1 {
		t.Fatalf("B invite sends = %d, want 1 batch:\n%+v", len(bSends), bSends)
	}
	batch := bSends[0].text
	if !strings.Contains(batch, "Frame 写好了") || !strings.Contains(batch, "please review B") {
		t.Fatalf("invite batch missing root or inviting message:\n%s", batch)
	}
	if strings.Contains(batch, "first detail") || strings.Contains(batch, "between us") {
		t.Fatalf("invite batch leaked earlier thread replies:\n%s", batch)
	}
	if rootIdx, inviteIdx := strings.Index(batch, "#1 [text]"), strings.Index(batch, "#"+itoa64(messageSeq(t, invite))); rootIdx < 0 || inviteIdx < 0 || rootIdx >= inviteIdx {
		t.Fatalf("invite batch not ordered root then inviting message (rootIdx=%d inviteIdx=%d):\n%s", rootIdx, inviteIdx, batch)
	}
	if joined, err := e.store.IsThreadFollower(context.Background(), rootID, b); err != nil || !joined {
		t.Fatalf("mid-thread @ did not record B follower: joined=%v err=%v", joined, err)
	}
	// Thread read now returns the root plus all replies for B.
	if seqs := roomReadSeqs(t, e, b, map[string]any{"roomId": office, "threadRootId": rootID}); len(seqs) != 4 || seqs[0] != messageSeq(t, root) {
		t.Fatalf("B thread read after invite = %v, want root + 3 replies", seqs)
	}

	// Subsequent thread replies reach B without resending the root.
	sayInOffice(t, e, a, office, rootID, nil, "after invite")
	bSends = e.waitSends(b, 2)
	last := bSends[len(bSends)-1].text
	if !strings.Contains(last, "after invite") || strings.Contains(last, "#1 [text]") {
		t.Fatalf("post-invite B delivery wrong:\n%s", last)
	}
}

// TestNonParticipantNiumaUnreadReplayAndGate covers: no enqueue, unread 0 and
// backlog/replay exclusion for a non-participant thread, while room_say still
// works even though the room-global latest seq is newer than its cursor.
func TestNonParticipantNiumaUnreadReplayAndGate(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿花", "阿牛")
	hua, niu := niuma[0], niuma[1]

	root := sayInOffice(t, e, leader, office, "", []string{hua}, "for 阿花")
	e.waitSends(hua, 1)
	e.waitCaughtUp(hua, office)
	threadMsg := sayInOffice(t, e, hua, office, messageID(t, root), nil, "阿花的 thread")
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(niu)); got != 0 {
		t.Fatalf("阿牛 received 阿花's thread: %d sends", got)
	}
	if got := e.app.unreadCountForAgent(context.Background(), e.store, niu, office); got != 0 {
		t.Fatalf("阿牛 unread = %d, want 0 (not participating in 阿花's thread)", got)
	}

	// Backlog/replay scanning from 0 must not queue 阿花's thread for 阿牛.
	e.app.enqueueBacklog(context.Background(), niu, office)
	time.Sleep(70 * time.Millisecond)
	if got := len(e.rt.sendsFor(niu)); got != 0 {
		t.Fatalf("backlog/replay queued non-participant thread for 阿牛: %d sends", got)
	}
	// A stale pending row that somehow references the non-addressed thread
	// messages is filtered on hello/auto-drain replay too.
	idsJSON, _ := json.Marshal([]string{messageID(t, root), messageID(t, threadMsg)})
	if _, err := e.store.InsertDeliveryWithSeq(context.Background(), shared.Delivery{
		ID: "dlv_replay_niu", AgentID: niu, RoomID: office, MessageIDs: string(idsJSON),
		RequestedMode: "followup", Status: shared.DeliveryPending, CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert pending replay row: %v", err)
	}
	e.app.replayAgentDeliveries(context.Background(), niu, 0)
	time.Sleep(40 * time.Millisecond)
	if got := len(e.rt.sendsFor(niu)); got != 0 {
		t.Fatalf("replay delivered non-participant thread to 阿牛: %d sends", got)
	}

	// Global latestSeq (2) > 阿牛's cursor (0), yet room_say must not be blocked
	// by the unseen thread.
	msg := sayInOffice(t, e, niu, office, "", nil, "阿牛 still speaks")
	if got := messageSeq(t, msg); got != 3 {
		t.Fatalf("阿牛 main seq = %d, want 3", got)
	}
}

// TestRoomReadDefaultVisibilityAndThreadAll inserts messages directly (so no
// delivery advances cursors) and checks the default unread filter for niuma vs
// leader, explicit thread reads for non-participants, and cursor-based unread.
func TestRoomReadDefaultVisibilityAndThreadAll(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛", "阿花")
	a, b := niuma[0], niuma[1]
	ctx := context.Background()
	now := nowString()
	insert := func(id string, seq int64, threadRoot, author, authorKind, text string, mentions []string) shared.Message {
		mj, _ := json.Marshal(mentions)
		m := shared.Message{
			ID: id, RoomID: office, ThreadRootID: threadRoot, Seq: seq,
			AuthorID: author, AuthorKind: authorKind, Content: shared.TextContent(text),
			Kind: shared.MessageText, Mentions: mj, Data: json.RawMessage("{}"), CreatedAt: now,
		}
		if err := e.store.InsertMessage(ctx, m); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
		return m
	}
	rootA := insert("msg_root_a", 1, "", leader, shared.AuthorLeader, "root A", []string{a})
	if _, err := e.store.EnsureThread(ctx, "thr_a", office, rootA.ID, now); err != nil {
		t.Fatalf("ensure thread A: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootA.ID, a); err != nil {
		t.Fatalf("follower A: %v", err)
	}
	insert("msg_reply_a", 2, rootA.ID, a, shared.AuthorNiuma, "reply A", nil)
	rootB := insert("msg_root_b", 3, "", leader, shared.AuthorLeader, "root B", []string{b})
	if _, err := e.store.EnsureThread(ctx, "thr_b", office, rootB.ID, now); err != nil {
		t.Fatalf("ensure thread B: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootB.ID, b); err != nil {
		t.Fatalf("follower B: %v", err)
	}
	insert("msg_reply_b", 4, rootB.ID, b, shared.AuthorNiuma, "reply B", nil)
	insert("msg_thread_b_leader", 5, rootB.ID, leader, shared.AuthorLeader, "leader followup B", nil)

	// Unread counts: niuma only visible main + participated threads (own
	// messages excluded); non-participant A does not count thread B.
	if got := e.app.unreadCountForAgent(ctx, e.store, b, office); got != 2 {
		t.Fatalf("B unread = %d, want 2 (root B + leader thread reply; own reply excluded)", got)
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, a, office); got != 1 {
		t.Fatalf("A unread = %d, want 1 (own reply excluded; thread B not visible)", got)
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, leader, office); got != 2 {
		t.Fatalf("leader unread = %d, want 2 (niuma replies; own roots/followup excluded)", got)
	}

	// Default room_read returns unread visible messages, excludes own
	// messages, and advances the room cursor to the max returned seq.
	if got, want := roomReadSeqs(t, e, a, map[string]any{"roomId": office}), []int64{1}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("A default room_read = %v, want %v", got, want)
	}
	if cur, err := e.store.CursorGet(ctx, a, rooms.RoomScope(office)); err != nil || cur != 1 {
		t.Fatalf("A room cursor after default read = %d err=%v, want 1", cur, err)
	}
	if got, want := roomReadSeqs(t, e, b, map[string]any{"roomId": office}), []int64{3, 5}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("B default room_read = %v, want %v", got, want)
	}
	if cur, err := e.store.CursorGet(ctx, b, rooms.RoomScope(office)); err != nil || cur != 5 {
		t.Fatalf("B room cursor after default read = %d err=%v, want 5", cur, err)
	}
	if got, want := roomReadSeqs(t, e, leader, map[string]any{"roomId": office}), []int64{2, 4}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("leader default room_read = %v, want %v", got, want)
	}
	if cur, err := e.store.CursorGet(ctx, leader, rooms.RoomScope(office)); err != nil || cur != 4 {
		t.Fatalf("leader room cursor after default read = %d err=%v, want 4", cur, err)
	}
	if got := roomReadSeqs(t, e, a, map[string]any{"roomId": office}); len(got) != 0 {
		t.Fatalf("A second default room_read = %v, want empty (caught up)", got)
	}

	// A non-participant may read thread B entirely (root + replies, resolving
	// even a reply id to the root) without joining it. Thread read advances
	// only thread:<rootB>; A's room cursor stays at 1.
	if got, want := roomReadSeqs(t, e, a, map[string]any{"roomId": office, "threadRootId": rootB.ID}), []int64{3, 4, 5}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("A read thread B = %v, want %v", got, want)
	}
	if got, want := roomReadSeqs(t, e, a, map[string]any{"roomId": office, "threadRootId": "msg_reply_b"}), []int64{3, 4, 5}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("A read thread B via reply id = %v, want %v", got, want)
	}
	if joined, err := e.store.IsThreadFollower(ctx, rootB.ID, a); err != nil || joined {
		t.Fatalf("reading thread B joined A: joined=%v err=%v", joined, err)
	}
	if cur, err := e.store.CursorGet(ctx, a, rooms.ThreadScope(rootB.ID)); err != nil || cur != 5 {
		t.Fatalf("A thread B cursor = %d err=%v, want 5", cur, err)
	}
	if cur, err := e.store.CursorGet(ctx, a, rooms.RoomScope(office)); err != nil || cur != 1 {
		t.Fatalf("A room cursor after thread read = %d err=%v, want 1 (thread read must not move it)", cur, err)
	}
	// Thread-read messages are no longer unread for A, but room local logic
	// did not swallow anything into the room cursor.
	if got := e.app.unreadCountForAgent(ctx, e.store, a, office); got != 0 {
		t.Fatalf("A unread after thread read = %d, want 0", got)
	}
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, mustGetRoom(t, e, office), mustGetAgent(t, e, a), 1); err != nil || unread {
		t.Fatalf("A hasUnread after thread read = %v err=%v, want false", unread, err)
	}

	// Explicit afterSeq history still returns read/own visible messages and
	// never moves B's cursor backwards (all returned seqs are <= cursor 5).
	if got, want := roomReadSeqs(t, e, b, map[string]any{"roomId": office, "afterSeq": 0}), []int64{3, 4, 5}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("B history room_read = %v, want %v", got, want)
	}
	if cur, err := e.store.CursorGet(ctx, b, rooms.RoomScope(office)); err != nil || cur != 5 {
		t.Fatalf("B room cursor after history = %d err=%v, want 5 (no regression)", cur, err)
	}
	if got := roomReadSeqs(t, e, a, map[string]any{"roomId": office, "afterSeq": 0}); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("A history room_read = %v, want [1 2] visible messages", got)
	}
	// A's history returned visible seq 2 newer than room cursor 1, so that
	// visible message advances the cursor; unread stays empty.
	if cur, err := e.store.CursorGet(ctx, a, rooms.RoomScope(office)); err != nil || cur != 2 {
		t.Fatalf("A room cursor after history = %d err=%v, want 2", cur, err)
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, a, office); got != 0 {
		t.Fatalf("A unread after history = %d, want 0", got)
	}
}

func mustGetRoom(t *testing.T, e *m7Env, roomID string) shared.Room {
	t.Helper()
	room, found, err := e.store.GetRoom(e.ctx, roomID)
	if err != nil || !found {
		t.Fatalf("get room %s: found=%v err=%v", roomID, found, err)
	}
	return room
}

func mustGetAgent(t *testing.T, e *m7Env, agentID string) shared.Agent {
	t.Helper()
	agent, found, err := e.store.GetAgent(e.ctx, agentID)
	if err != nil || !found {
		t.Fatalf("get agent %s: found=%v err=%v", agentID, found, err)
	}
	return agent
}

// TestThreadRootValidationErrors checks missing and cross-room threadRootId
// references are rejected with BAD_ARG.
func TestThreadRootValidationErrors(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
	a := niuma[0]
	_ = leader
	otherLeader, otherRoom := e.createLeader("Other")
	otherRoot := e.bossSend(otherRoom, "other room root")
	_ = otherLeader

	if _, terr := e.callTool(a, "room_say", map[string]any{
		"roomId": office, "threadRootId": "msg_missing",
		"messages": []map[string]any{{"kind": "text", "content": []any{"x"}}},
	}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("missing thread root: want BAD_ARG, got %v", terr)
	}
	if _, terr := e.callTool(a, "room_say", map[string]any{
		"roomId": office, "threadRootId": otherRoot.ID,
		"messages": []map[string]any{{"kind": "text", "content": []any{"x"}}},
	}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("cross-room thread root: want BAD_ARG, got %v", terr)
	}
}

func itoa64(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func batchThreadMessage(rootID, text string) map[string]any {
	m := map[string]any{"kind": "text", "content": []any{text}}
	if rootID != "" {
		m["threadRootId"] = rootID
	}
	return m
}

func sayBatchInOffice(t *testing.T, e *m7Env, agentID, roomID string, mentions []string, messages ...map[string]any) []map[string]any {
	t.Helper()
	args := map[string]any{"roomId": roomID, "messages": messages}
	if mentions != nil {
		args["mentions"] = mentions
	}
	out, terr := e.callTool(agentID, "room_say", args)
	if terr != nil {
		t.Fatalf("batch room_say %s in %s: %v", agentID, roomID, terr)
	}
	return officeSentMessages(t, out)
}

func messageIndex(t *testing.T, envelope, needle string) int {
	t.Helper()
	idx := strings.Index(envelope, needle)
	if idx < 0 {
		t.Fatalf("envelope missing %q:\n%s", needle, envelope)
	}
	return idx
}

// TestThreadInviteBatchOrdering checks that an invite batch and ordinary
// fanout messages from the same room_say batch merge in global-seq order, so
// the envelope's latest_seq is the maximum seq even when earlier messages were
// queued after an invite (main-then-thread), or several threads were invited
// in one batch.
func TestThreadInviteBatchOrdering(t *testing.T) {
	t.Run("main then thread invite", func(t *testing.T) {
		e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿花", "阿牛")
		a, b := niuma[0], niuma[1]
		root := sayInOffice(t, e, leader, office, "", []string{a}, "root one")
		e.waitSends(a, 1)
		e.waitCaughtUp(a, office)

		sent := sayBatchInOffice(t, e, a, office, []string{b},
			batchThreadMessage("", "main for B"),
			batchThreadMessage(messageID(t, root), "thread reply"),
		)
		if len(sent) != 2 || messageSeq(t, sent[0]) != 2 || messageSeq(t, sent[1]) != 3 {
			t.Fatalf("batch seqs = %v, want main=2 thread=3", sent)
		}
		bSends := e.waitSends(b, 1)
		if len(bSends) != 1 {
			t.Fatalf("B sends = %d, want one coalesced batch:\n%+v", len(bSends), bSends)
		}
		env := bSends[0].text
		iRoot := messageIndex(t, env, "#1 [text]")
		iMain := messageIndex(t, env, "#2 [text]")
		iThread := messageIndex(t, env, "#3 ")
		if !(iRoot < iMain && iMain < iThread) {
			t.Fatalf("B batch not in seq order root=%d main=%d thread=%d:\n%s", iRoot, iMain, iThread, env)
		}
		if !strings.Contains(env, "latest_seq=3") {
			t.Fatalf("B batch latest_seq not max seq 3:\n%s", env)
		}
	})

	t.Run("two thread invites", func(t *testing.T) {
		e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿花", "阿牛")
		a, b := niuma[0], niuma[1]
		root1 := sayInOffice(t, e, leader, office, "", []string{a}, "root one")
		e.waitSends(a, 1)
		e.waitCaughtUp(a, office)
		root2 := sayInOffice(t, e, leader, office, "", []string{a}, "root two")
		e.waitSends(a, 2)
		e.waitCaughtUp(a, office)

		sent := sayBatchInOffice(t, e, a, office, []string{b},
			batchThreadMessage(messageID(t, root1), "reply one"),
			batchThreadMessage(messageID(t, root2), "reply two"),
		)
		if len(sent) != 2 || messageSeq(t, sent[0]) != 3 || messageSeq(t, sent[1]) != 4 {
			t.Fatalf("batch seqs = %v, want replies 3 and 4", sent)
		}
		bSends := e.waitSends(b, 1)
		if len(bSends) != 1 {
			t.Fatalf("B sends = %d, want one coalesced batch:\n%+v", len(bSends), bSends)
		}
		env := bSends[0].text
		i1 := messageIndex(t, env, "#1 [text]")
		i2 := messageIndex(t, env, "#2 [text]")
		i3 := messageIndex(t, env, "#3 ")
		i4 := messageIndex(t, env, "#4 ")
		if !(i1 < i2 && i2 < i3 && i3 < i4) {
			t.Fatalf("multi-invite batch not in seq order %d,%d,%d,%d:\n%s", i1, i2, i3, i4, env)
		}
		if !strings.Contains(env, "latest_seq=4") {
			t.Fatalf("multi-invite batch latest_seq not max seq 4:\n%s", env)
		}
	})
}
