package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

type t4ConcToolResult struct {
	agentID string
	data    any
	err     error
}

func t4DecodeToolData(t *testing.T, data any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal tool result: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode tool result: %v", err)
	}
	return out
}

func t4WaitLeaderSeesAll(t *testing.T, e *m7Env, agentID string, texts []string) []m7Send {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		joined := ""
		for _, s := range e.rt.sendsFor(agentID) {
			joined += s.text + "\n"
		}
		all := true
		for _, text := range texts {
			if strings.Count(joined, text) != 1 {
				all = false
				break
			}
		}
		if all {
			return e.rt.sendsFor(agentID)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("agent %s did not receive each expected message once: %+v", agentID, e.rt.sendsFor(agentID))
	return nil
}

// TestT4ConcurrentRoomSayWritesAndDeliveryCoalesce drives four Niuma agents
// concurrently sending batches into the same office room (two threads + main).
// Each targeted scope is invisible to the other senders so the overlap gate
// does not reject them by timing. It proves: every message persisted once,
// room seq unique/contiguous/monotonic, no SQLITE_BUSY/UNIQUE error leaks,
// coalesced delivery split by DeliveryBatchLimit without loss or duplication,
// and receiver unread clears once all deliveries are applied.
func TestT4ConcurrentRoomSayWritesAndDeliveryCoalesce(t *testing.T) {
	e := newM7EnvOpts(t, 300*time.Millisecond, func(d *Deps) {
		d.DeliveryBatchLimit = 4
	})
	leader, _ := e.createLeader("Leader")
	names := []string{"阿牛", "阿花", "阿豆", "阿石"}
	niuma := make([]string, 0, len(names))
	office := ""
	for _, name := range names {
		agentID, roomID := e.createNiuma(leader, name)
		if office == "" {
			office = roomID
		} else if roomID != office {
			t.Fatalf("niuma %s room = %s, want shared office %s", name, roomID, office)
		}
		niuma = append(niuma, agentID)
	}
	ctx := e.ctx

	rootA := t3cInsertMessage(t, e, office, 1, "", leader, shared.AuthorLeader, "root A", []string{niuma[0]})
	if _, err := e.store.EnsureThread(ctx, "thr_t4_conc_a", office, rootA.ID, nowString()); err != nil {
		t.Fatalf("ensure thread A: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootA.ID, niuma[0]); err != nil {
		t.Fatalf("follower A: %v", err)
	}
	rootB := t3cInsertMessage(t, e, office, 2, "", leader, shared.AuthorLeader, "root B", []string{niuma[1]})
	if _, err := e.store.EnsureThread(ctx, "thr_t4_conc_b", office, rootB.ID, nowString()); err != nil {
		t.Fatalf("ensure thread B: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootB.ID, niuma[1]); err != nil {
		t.Fatalf("follower B: %v", err)
	}
	// Clear the root unread only for the participating niuma; C/D do not see
	// either thread and start caught up.
	t3cAssertSeqs(t, "A reads root thread A", roomReadSeqs(t, e, niuma[0], map[string]any{"roomId": office, "threadRootId": rootA.ID}), []int64{1})
	t3cAssertSeqs(t, "B reads root thread B", roomReadSeqs(t, e, niuma[1], map[string]any{"roomId": office, "threadRootId": rootB.ID}), []int64{2})
	for _, agentID := range niuma {
		if unread := e.app.unreadCountForAgent(ctx, e.store, agentID, office); unread != 0 {
			t.Fatalf("precondition: agent %s unread = %d, want 0", agentID, unread)
		}
	}

	payloads := []struct {
		agent string
		args  map[string]any
		texts []string
	}{
		{
			agent: niuma[0],
			args: map[string]any{
				"roomId": office, "reply_to": rootA.ID, "clientRequestId": "t4-conc-a",
				"messages": []map[string]any{
					{"kind": "text", "content": []any{"A-thread-1"}},
					{"kind": "text", "content": []any{"A-thread-2"}},
				},
			},
			texts: []string{"A-thread-1", "A-thread-2"},
		},
		{
			agent: niuma[1],
			args: map[string]any{
				"roomId": office, "reply_to": rootB.ID, "clientRequestId": "t4-conc-b",
				"messages": []map[string]any{
					{"kind": "text", "content": []any{"B-thread-1"}},
					{"kind": "text", "content": []any{"B-thread-2"}},
				},
			},
			texts: []string{"B-thread-1", "B-thread-2"},
		},
		{
			agent: niuma[2],
			args: map[string]any{
				"roomId": office, "clientRequestId": "t4-conc-c",
				"messages": []map[string]any{
					{"kind": "text", "content": []any{"C-main-1"}},
					{"kind": "text", "content": []any{"C-main-2"}},
				},
			},
			texts: []string{"C-main-1", "C-main-2"},
		},
		{
			agent: niuma[3],
			args: map[string]any{
				"roomId": office, "clientRequestId": "t4-conc-d",
				"messages": []map[string]any{
					{"kind": "text", "content": []any{"D-main-1"}},
					{"kind": "text", "content": []any{"D-main-2"}},
				},
			},
			texts: []string{"D-main-1", "D-main-2"},
		},
	}
	allTexts := make([]string, 0, 8)
	for _, p := range payloads {
		allTexts = append(allTexts, p.texts...)
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan t4ConcToolResult, len(payloads))
	for _, p := range payloads {
		raw, err := json.Marshal(p.args)
		if err != nil {
			t.Fatalf("marshal args for %s: %v", p.agent, err)
		}
		wg.Add(1)
		go func(agentID string, raw json.RawMessage) {
			defer wg.Done()
			<-start
			data, cerr := e.app.CallTool(context.Background(), agentID, "room_say", raw)
			results <- t4ConcToolResult{agentID: agentID, data: data, err: cerr}
		}(p.agent, raw)
	}
	close(start)
	wg.Wait()
	close(results)

	resultIDs := map[string]bool{}
	resultByAgent := map[string][]map[string]any{}
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent room_say %s failed: %v", r.agentID, r.err)
		}
		out := t4DecodeToolData(t, r.data)
		msgs := officeSentMessages(t, out)
		if len(msgs) != 2 {
			t.Fatalf("concurrent room_say %s messages = %d, want 2", r.agentID, len(msgs))
		}
		resultByAgent[r.agentID] = msgs
		for _, m := range msgs {
			id := messageID(t, m)
			if resultIDs[id] {
				t.Fatalf("duplicate message id %s across concurrent results", id)
			}
			resultIDs[id] = true
		}
	}

	dbMsgs, err := e.store.RoomMessagesAfter(ctx, office, 0, 100)
	if err != nil {
		t.Fatalf("load room messages: %v", err)
	}
	if len(dbMsgs) != 10 {
		t.Fatalf("stored messages = %d, want 10 (2 roots + 8 concurrent)", len(dbMsgs))
	}
	textCounts := map[string]int{}
	dbIDs := map[string]bool{}
	var newSeqs []int64
	for i, m := range dbMsgs {
		if m.Seq != int64(i+1) {
			t.Fatalf("stored seq at index %d = %d, want %d (unique monotonic contiguous)", i, m.Seq, i+1)
		}
		if dbIDs[m.ID] {
			t.Fatalf("duplicate stored message id %s", m.ID)
		}
		dbIDs[m.ID] = true
		if m.Seq >= 3 {
			newSeqs = append(newSeqs, m.Seq)
			textCounts[m.Content.PlainText()]++
		}
	}
	if len(newSeqs) != 8 {
		t.Fatalf("new message seqs = %v, want 8 entries", newSeqs)
	}
	for _, text := range allTexts {
		if textCounts[text] != 1 {
			t.Fatalf("stored count for %q = %d, want exactly 1 (all texts: %v)", text, textCounts[text], textCounts)
		}
	}
	for id := range resultIDs {
		if !dbIDs[id] {
			t.Fatalf("result message id %s missing from DB", id)
		}
	}

	sends := t4WaitLeaderSeesAll(t, e, leader, allTexts)
	time.Sleep(120 * time.Millisecond)
	sends = e.rt.sendsFor(leader)
	if len(sends) != 2 {
		t.Fatalf("leader delivery sends = %d, want 2 chunks (batch limit 4, 8 messages):\n%+v", len(sends), sends)
	}
	joined := sends[0].text + "\n" + sends[1].text
	for _, text := range allTexts {
		if got := strings.Count(joined, text); got != 1 {
			t.Fatalf("delivered count for %q = %d, want exactly 1 (duplicate/lost delivery):\n%s", text, got, joined)
		}
	}
	for i, s := range sends {
		chunkCount := 0
		for _, text := range allTexts {
			if strings.Contains(s.text, text) {
				chunkCount++
			}
		}
		if chunkCount != 4 {
			t.Fatalf("delivery chunk %d carries %d messages, want 4 (batch limit split):\n%s", i, chunkCount, s.text)
		}
	}

	applied, err := e.store.ListDeliveriesByStatus(ctx, shared.DeliveryApplied, 100)
	if err != nil {
		t.Fatalf("list applied deliveries: %v", err)
	}
	if len(applied) != 2 {
		t.Fatalf("applied delivery rows = %d, want 2 (no duplicate rows): %+v", len(applied), applied)
	}
	rowIDs := map[string]int{}
	seenIDs := map[string]bool{}
	for i, row := range applied {
		if row.AgentID != leader {
			t.Fatalf("applied row %d agent = %s, want leader %s", i, row.AgentID, leader)
		}
		if row.Seq != int64(i+1) {
			t.Fatalf("applied row %d seq = %d, want %d", i, row.Seq, i+1)
		}
		ids := parseDeliveryMessageIDs(row.MessageIDs)
		if len(ids) != 4 {
			t.Fatalf("applied row %d message ids = %v, want 4", i, ids)
		}
		for _, mid := range ids {
			if rowIDs[mid] != 0 || seenIDs[mid] {
				t.Fatalf("message id %s appears in more than one delivery row: %v", mid, rowIDs)
			}
			rowIDs[mid] = i + 1
			seenIDs[mid] = true
		}
	}
	for id := range resultIDs {
		if !seenIDs[id] {
			t.Fatalf("result message id %s lost from delivery rows %v", id, rowIDs)
		}
	}
	waitUntil(t, "leader cursor catches up after split delivery", func() bool {
		cur, cerr := e.store.CursorGet(ctx, leader, rooms.RoomScope(office))
		return cerr == nil && cur >= 10
	})
	if got := e.app.unreadCountForAgent(ctx, e.store, leader, office); got != 0 {
		t.Fatalf("leader unread after deliveries = %d, want 0", got)
	}
	if pending, _ := e.store.ListDeliveriesByStatus(ctx, shared.DeliveryPending, 100); len(pending) != 0 {
		t.Fatalf("pending delivery rows after concurrent sends = %+v", pending)
	}
	if failed, _ := e.store.ListDeliveriesByStatus(ctx, shared.DeliveryFailed, 100); len(failed) != 0 {
		t.Fatalf("failed delivery rows after concurrent sends = %+v", failed)
	}
	// Each sender's own two messages were stored once with unique ids.
	for agentID, msgs := range resultByAgent {
		if len(msgs) != 2 {
			t.Fatalf("sender %s result messages = %d, want 2", agentID, len(msgs))
		}
	}
}

// TestT4ConcurrentDuplicateClientRequestIdStoresBatchOnce races the same
// agent/clientRequestId batch from several goroutines: the DB unique key must
// resolve to the original stored messages for every caller (no unique error
// leak, no duplicate rows/audit/messages).
func TestT4ConcurrentDuplicateClientRequestIdStoresBatchOnce(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	ctx := e.ctx
	args := map[string]any{
		"roomId": room, "clientRequestId": "t4-conc-idem",
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"idem one"}},
			{"kind": "text", "content": []any{"idem two"}},
		},
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	const callers = 4
	start := make(chan struct{})
	results := make(chan t4ConcToolResult, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			data, cerr := e.app.CallTool(context.Background(), leader, "room_say", raw)
			results <- t4ConcToolResult{agentID: leader, data: data, err: cerr}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	firstID, secondID := "", ""
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent duplicate key room_say failed: %v", r.err)
		}
		msgs := officeSentMessages(t, t4DecodeToolData(t, r.data))
		if len(msgs) != 2 {
			t.Fatalf("duplicate key result messages = %d, want 2", len(msgs))
		}
		if firstID == "" {
			firstID, secondID = messageID(t, msgs[0]), messageID(t, msgs[1])
		} else if messageID(t, msgs[0]) != firstID || messageID(t, msgs[1]) != secondID {
			t.Fatalf("duplicate key result ids = %s,%s want %s,%s", messageID(t, msgs[0]), messageID(t, msgs[1]), firstID, secondID)
		}
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 2 {
		t.Fatalf("latestSeq after concurrent duplicate key = %d, want 2", latest)
	}
	if got := e.rt.sendsFor(leader); len(got) != 0 {
		// Leader is the author; no self-delivery expected.
		t.Fatalf("author received self delivery: %+v", got)
	}
	if got := t4AuditCount(t, e, "room.say", room); got != 1 {
		t.Fatalf("room.say audit rows after concurrent duplicate key = %d, want 1", got)
	}
}

// TestT4ConcurrentRoomSayNoticeCoalescedNotDuplicated drives concurrent Niuma
// sends mentioning CoS in one office room. CoS receives one coalesced notice
// carrying the full unread count (no lost/duplicated unread or notice), pull
// matches push, and an idle recheck does not repeat the same notice.
func TestT4ConcurrentRoomSayNoticeCoalescedNotDuplicated(t *testing.T) {
	e := newM7EnvOpts(t, 300*time.Millisecond, nil)
	leader, _ := e.createLeader("Leader")
	names := []string{"阿牛", "阿花", "阿豆"}
	niuma := make([]string, 0, len(names))
	office := ""
	for _, name := range names {
		agentID, roomID := e.createNiuma(leader, name)
		if office == "" {
			office = roomID
		} else if roomID != office {
			t.Fatalf("niuma %s room = %s, want office %s", name, roomID, office)
		}
		niuma = append(niuma, agentID)
	}
	secID, _ := e.seedCoS()
	ctx := e.ctx
	if _, found, err := e.store.GetRoomMemberByAgent(ctx, office, secID); err != nil || found {
		t.Fatalf("precondition: cos office membership found=%v err=%v", found, err)
	}
	if err := e.store.AddRoomMember(ctx, shared.RoomMember{
		ID: id.New("mbr"), RoomID: office, AgentID: secID, Role: shared.RoleCoS, DisplayName: "Old Humpy", JoinedAt: nowString(),
	}); err != nil {
		t.Fatalf("add cos to office: %v", err)
	}
	if err := e.store.UpdateAgentStatus(ctx, secID, shared.AgentIdle, "", nowString()); err != nil {
		t.Fatalf("set cos idle: %v", err)
	}

	texts := []string{"notice-a1", "notice-a2", "notice-b1", "notice-b2", "notice-c1", "notice-c2"}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan t4ConcToolResult, len(niuma))
	for i, agentID := range niuma {
		args := map[string]any{
			"roomId": office, "mentions": []string{secID},
			"messages": []map[string]any{
				{"kind": "text", "content": []any{texts[2*i]}},
				{"kind": "text", "content": []any{texts[2*i+1]}},
			},
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal notice args: %v", err)
		}
		wg.Add(1)
		go func(agentID string, raw json.RawMessage) {
			defer wg.Done()
			<-start
			data, cerr := e.app.CallTool(context.Background(), agentID, "room_say", raw)
			results <- t4ConcToolResult{agentID: agentID, data: data, err: cerr}
		}(agentID, raw)
	}
	close(start)
	wg.Wait()
	close(results)
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent notice room_say %s failed: %v", r.agentID, r.err)
		}
		msgs := officeSentMessages(t, t4DecodeToolData(t, r.data))
		if len(msgs) != 2 {
			t.Fatalf("notice room_say %s messages = %d, want 2", r.agentID, len(msgs))
		}
	}
	if latest, _ := e.store.LatestSeq(ctx, office, ""); latest != int64(len(texts)) {
		t.Fatalf("office latestSeq = %d, want %d (no lost/duplicate concurrent messages)", latest, len(texts))
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, secID, office); got != len(texts) {
		t.Fatalf("CoS unread = %d, want %d (no lost/duplicate unread)", got, len(texts))
	}

	push := t3bWaitNoticePush(t, e, secID, 1)
	time.Sleep(150 * time.Millisecond)
	pushes := t3bNoticePushTexts(e, secID)
	if len(pushes) != 1 {
		t.Fatalf("CoS notice pushes = %d (%v), want exactly one coalesced push", len(pushes), pushes)
	}
	push = pushes[0]
	if !strings.Contains(push, fmt.Sprintf("unread - 1")) || !strings.Contains(push, fmt.Sprintf("(%d)", len(texts))) {
		t.Fatalf("coalesced notice missing full unread count %d:\n%s", len(texts), push)
	}
	pullOut := t3bListNotice(t, e, secID)
	if got := t3bNoticeToolText(t, pullOut); got != stripInstructionRefresh(push) {
		t.Fatalf("notice_list pull != first push:\nlist:\n%s\npush:\n%s", got, push)
	}
	roomsOut := t3bNoticeRooms(t, pullOut)
	if len(roomsOut) != 1 || roomsOut[0]["room"] != office || int(roomsOut[0]["unread"].(float64)) != len(texts) {
		t.Fatalf("notice_list room unread = %v, want office %s with %d unread", roomsOut, office, len(texts))
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, secID, office); got != len(texts) {
		t.Fatalf("CoS unread after pull = %d, want %d (notice does not mark read)", got, len(texts))
	}

	// An idle transition/recheck with no newer message must not repeat the
	// same notice (notified_seq already covers latest seq).
	t3bEmitIdle(t, e, secID)
	e.app.scheduleNoticeCheck(ctx, secID)
	time.Sleep(180 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 1 {
		t.Fatalf("idle recheck repeated notice: %v", pushes)
	}

	// Default room_read returns every concurrently written message once and
	// clears unread/notice state without losing any message.
	readOut, terr := e.callTool(secID, "room_read", map[string]any{"roomId": office, "limit": 20})
	if terr != nil {
		t.Fatalf("CoS room_read after notices: %v", terr)
	}
	if readOut["truncated"] == true {
		dir, _ := readOut["tmpDir"].(string)
		raw, rerr := os.ReadFile(filepath.Join(dir, "output.txt"))
		if rerr != nil {
			t.Fatalf("read full room_read output: %v", rerr)
		}
		var full map[string]any
		if uerr := json.Unmarshal(raw, &full); uerr != nil {
			t.Fatalf("decode full room_read output: %v", uerr)
		}
		readOut = full
	}
	readMsgs, _ := readOut["messages"].([]any)
	if len(readMsgs) != len(texts) {
		t.Fatalf("CoS room_read messages = %d, want %d", len(readMsgs), len(texts))
	}
	var readSeqs []int64
	for _, raw := range readMsgs {
		m := raw.(map[string]any)
		readSeqs = append(readSeqs, int64(m["seq"].(float64)))
	}
	sort.Slice(readSeqs, func(i, j int) bool { return readSeqs[i] < readSeqs[j] })
	for i, seq := range readSeqs {
		if seq != int64(i+1) {
			t.Fatalf("CoS read seqs = %v, want 1..%d", readSeqs, len(texts))
		}
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, secID, office); got != 0 {
		t.Fatalf("CoS unread after room_read = %d, want 0", got)
	}
	if roomsOut := t3bNoticeRooms(t, t3bListNotice(t, e, secID)); len(roomsOut) != 0 {
		t.Fatalf("notice_list rooms after CoS room_read = %v, want empty", roomsOut)
	}
}

// TestT4ConcurrentOverlapRetriesEndWithEveryBatchOnce races three Niuma agents
// posting visible main-conversation batches to one office room. Overlap
// rejections (NOT_CAUGHT_UP) are expected depending on commit order; each
// sender retries the same clientRequestId until accepted, exercising the
// overlap mark-read path concurrently. Every logical message must end up stored
// exactly once with unique contiguous seqs, no duplicate audit rows, and no
// leaked SQLITE_BUSY/UNIQUE errors.
func TestT4ConcurrentOverlapRetriesEndWithEveryBatchOnce(t *testing.T) {
	e := newM7EnvOpts(t, 200*time.Millisecond, nil)
	leader, _ := e.createLeader("Leader")
	names := []string{"阿牛", "阿花", "阿豆"}
	niuma := make([]string, 0, len(names))
	office := ""
	for _, name := range names {
		agentID, roomID := e.createNiuma(leader, name)
		if office == "" {
			office = roomID
		} else if roomID != office {
			t.Fatalf("niuma %s room = %s, want office %s", name, roomID, office)
		}
		niuma = append(niuma, agentID)
	}
	ctx := e.ctx

	type sender struct {
		agentID string
		texts   []string
		args    json.RawMessage
	}
	senders := make([]sender, 0, len(niuma))
	allTexts := make([]string, 0, len(niuma)*2)
	for i, agentID := range niuma {
		mentionOthers := make([]string, 0, len(niuma)-1)
		for j, other := range niuma {
			if j != i {
				mentionOthers = append(mentionOthers, other)
			}
		}
		prefix := fmt.Sprintf("S%d", i)
		texts := []string{prefix + "-one", prefix + "-two"}
		allTexts = append(allTexts, texts...)
		args := map[string]any{
			"roomId": office, "clientRequestId": "t4-overlap-conc-" + prefix,
			"mentions": mentionOthers,
			"messages": []map[string]any{
				{"kind": "text", "content": []any{texts[0]}},
				{"kind": "text", "content": []any{texts[1]}},
			},
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal overlap sender args: %v", err)
		}
		senders = append(senders, sender{agentID: agentID, texts: texts, args: raw})
	}

	type senderOutcome struct {
		agentID      string
		rejections   int
		messageIDs   []string
		messageSeqs  []int64
		finalErr     error
		lastDetailOK bool
	}
	start := make(chan struct{})
	outcomes := make(chan senderOutcome, len(senders))
	var wg sync.WaitGroup
	for _, s := range senders {
		wg.Add(1)
		go func(s sender) {
			defer wg.Done()
			<-start
			out := senderOutcome{agentID: s.agentID}
			for attempt := 0; attempt < 40; attempt++ {
				data, cerr := e.app.CallTool(context.Background(), s.agentID, "room_say", s.args)
				if cerr == nil {
					raw, merr := json.Marshal(data)
					if merr != nil {
						out.finalErr = fmt.Errorf("marshal success: %w", merr)
						outcomes <- out
						return
					}
					var decoded struct {
						Messages []shared.Message `json:"messages"`
					}
					if uerr := json.Unmarshal(raw, &decoded); uerr != nil {
						out.finalErr = fmt.Errorf("decode success: %w", uerr)
						outcomes <- out
						return
					}
					if len(decoded.Messages) != 2 {
						out.finalErr = fmt.Errorf("success messages = %d, want 2", len(decoded.Messages))
						outcomes <- out
						return
					}
					for _, m := range decoded.Messages {
						out.messageIDs = append(out.messageIDs, m.ID)
						out.messageSeqs = append(out.messageSeqs, m.Seq)
					}
					outcomes <- out
					return
				}
				se, ok := shared.AsError(cerr)
				if !ok || se.Code != shared.CodeNotCaughtUp {
					out.finalErr = fmt.Errorf("attempt %d unexpected error: %w", attempt, cerr)
					outcomes <- out
					return
				}
				out.rejections++
				details, ok := se.Details.(sayBlockingDetails)
				if !ok || len(details.Messages) == 0 {
					out.finalErr = fmt.Errorf("attempt %d NOT_CAUGHT_UP missing blocking details: %#v", attempt, se.Details)
					outcomes <- out
					return
				}
				out.lastDetailOK = true
				for _, dm := range details.Messages {
					if dm.AuthorID == s.agentID {
						out.finalErr = fmt.Errorf("attempt %d blocker includes sender's own message %+v", attempt, dm)
						outcomes <- out
						return
					}
					if dm.RoomID != office || dm.ID == "" || dm.Seq <= 0 || dm.Text == "" {
						out.finalErr = fmt.Errorf("attempt %d malformed blocker detail %+v", attempt, dm)
						outcomes <- out
						return
					}
				}
				time.Sleep(time.Millisecond)
			}
			out.finalErr = fmt.Errorf("still NOT_CAUGHT_UP after retry budget")
			outcomes <- out
		}(s)
	}
	close(start)
	wg.Wait()
	close(outcomes)

	totalRejections := 0
	resultIDs := map[string]bool{}
	resultSeqs := map[int64]bool{}
	for out := range outcomes {
		if out.finalErr != nil {
			t.Fatalf("concurrent overlap sender %s failed: %v", out.agentID, out.finalErr)
		}
		if len(out.messageIDs) != 2 || len(out.messageSeqs) != 2 {
			t.Fatalf("sender %s ids=%v seqs=%v, want 2 each", out.agentID, out.messageIDs, out.messageSeqs)
		}
		totalRejections += out.rejections
		for _, mid := range out.messageIDs {
			if resultIDs[mid] {
				t.Fatalf("duplicate result message id %s", mid)
			}
			resultIDs[mid] = true
		}
		for _, seq := range out.messageSeqs {
			if resultSeqs[seq] {
				t.Fatalf("duplicate result seq %d", seq)
			}
			resultSeqs[seq] = true
		}
	}
	t.Logf("concurrent overlap rejections=%d", totalRejections)

	dbMsgs, err := e.store.RoomMessagesAfter(ctx, office, 0, 100)
	if err != nil {
		t.Fatalf("load office messages: %v", err)
	}
	if len(dbMsgs) != len(allTexts) {
		t.Fatalf("stored messages = %d, want %d (no lost/duplicate batches)", len(dbMsgs), len(allTexts))
	}
	counts := map[string]int{}
	ids := map[string]bool{}
	for i, m := range dbMsgs {
		if m.Seq != int64(i+1) {
			t.Fatalf("stored seq[%d] = %d, want %d (unique contiguous)", i, m.Seq, i+1)
		}
		if ids[m.ID] {
			t.Fatalf("duplicate stored message id %s", m.ID)
		}
		ids[m.ID] = true
		if !resultIDs[m.ID] {
			t.Fatalf("stored message %s was not returned by any sender", m.ID)
		}
		counts[m.Content.PlainText()]++
	}
	for _, text := range allTexts {
		if counts[text] != 1 {
			t.Fatalf("stored text %q count = %d, want 1 (all=%v)", text, counts[text], counts)
		}
	}
	if got := t4AuditCount(t, e, "room.say", office); got != len(niuma) {
		t.Fatalf("room.say audit rows = %d, want %d (one per accepted batch, none for rejections)", got, len(niuma))
	}
}
