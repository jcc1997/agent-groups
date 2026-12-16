package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// M6.5 (S2) delivery seq/store tests: per-agent allocation, concurrent safety,
// replay ordering/filtering, pending-agent enumeration and legacy status
// compatibility (queued/sent <-> pending/dispatched).

func m65NewStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.NewStore(), context.Background()
}

func m65Delivery(id, agentID, status string) shared.Delivery {
	return shared.Delivery{
		ID:            id,
		AgentID:       agentID,
		RoomID:        "room-" + agentID,
		MessageIDs:    `["m-` + id + `"]`,
		RequestedMode: "followup",
		Status:        status,
		CreatedAt:     "2026-01-01T00:00:00Z",
	}
}

func m65SeqStatus(t *testing.T, s *Store, ctx context.Context, id string) (int64, string) {
	t.Helper()
	var seq int64
	var status string
	if err := s.queryRow(ctx, `SELECT seq, status FROM deliveries WHERE id = ?`, id).Scan(&seq, &status); err != nil {
		t.Fatalf("read delivery %q: %v", id, err)
	}
	return seq, status
}

func m65IDs(rows []shared.Delivery) []string {
	out := make([]string, len(rows))
	for i, d := range rows {
		out[i] = d.ID
	}
	return out
}

func TestInsertDeliveryWithSeqPerAgent(t *testing.T) {
	s, ctx := m65NewStore(t)

	// Caller-supplied Seq is ignored and empty status defaults to pending.
	d1 := m65Delivery("d1", "agent-a", "")
	d1.Seq = 77
	got, err := s.InsertDeliveryWithSeq(ctx, d1)
	if err != nil {
		t.Fatalf("InsertDeliveryWithSeq d1: %v", err)
	}
	if got.Seq != 1 || got.Status != shared.DeliveryPending {
		t.Fatalf("d1 = seq:%d status:%q, want seq:1 status:pending", got.Seq, got.Status)
	}

	// Legacy queued/sent inputs are normalized by the new API.
	got, err = s.InsertDeliveryWithSeq(ctx, m65Delivery("d2", "agent-a", "queued"))
	if err != nil {
		t.Fatalf("InsertDeliveryWithSeq d2: %v", err)
	}
	if got.Seq != 2 || got.Status != shared.DeliveryPending {
		t.Fatalf("d2 = seq:%d status:%q, want seq:2 status:pending", got.Seq, got.Status)
	}
	got, err = s.InsertDeliveryWithSeq(ctx, m65Delivery("d3", "agent-a", "sent"))
	if err != nil {
		t.Fatalf("InsertDeliveryWithSeq d3: %v", err)
	}
	if got.Seq != 3 || got.Status != shared.DeliveryDispatched {
		t.Fatalf("d3 = seq:%d status:%q, want seq:3 status:dispatched", got.Seq, got.Status)
	}
	got, err = s.InsertDeliveryWithSeq(ctx, m65Delivery("d4", "agent-a", "applied"))
	if err != nil {
		t.Fatalf("InsertDeliveryWithSeq d4: %v", err)
	}
	if got.Seq != 4 || got.Status != shared.DeliveryApplied {
		t.Fatalf("d4 = seq:%d status:%q, want seq:4 status:applied", got.Seq, got.Status)
	}

	// A different agent has an independent 1..N sequence.
	got, err = s.InsertDeliveryWithSeq(ctx, m65Delivery("b1", "agent-b", ""))
	if err != nil || got.Seq != 1 {
		t.Fatalf("agent-b first delivery = seq:%d err=%v, want seq:1", got.Seq, err)
	}
	got, err = s.InsertDeliveryWithSeq(ctx, m65Delivery("b2", "agent-b", "pending"))
	if err != nil || got.Seq != 2 {
		t.Fatalf("agent-b second delivery = seq:%d err=%v, want seq:2", got.Seq, err)
	}

	// Every row is stored with its seq; List* scans it back.
	for id, want := range map[string]struct {
		seq    int64
		status string
	}{
		"d1": {1, "pending"}, "d2": {2, "pending"}, "d3": {3, "dispatched"},
		"d4": {4, "applied"}, "b1": {1, "pending"}, "b2": {2, "pending"},
	} {
		seq, status := m65SeqStatus(t, s, ctx, id)
		if seq != want.seq || status != want.status {
			t.Fatalf("stored %s = seq:%d status:%q, want seq:%d status:%q", id, seq, status, want.seq, want.status)
		}
	}

	pending, err := s.ListDeliveriesByStatus(ctx, shared.DeliveryPending, 10)
	if err != nil {
		t.Fatalf("ListDeliveriesByStatus pending: %v", err)
	}
	if len(pending) != 4 {
		t.Fatalf("pending deliveries = %d (%v), want 4", len(pending), m65IDs(pending))
	}
	for _, d := range pending {
		if d.Seq == 0 {
			t.Fatalf("pending delivery %s scanned without seq: %+v", d.ID, d)
		}
	}
	// Insertion order for tied created_at, with seq populated.
	if gotIDs := m65IDs(pending); gotIDs[0] != "d1" || gotIDs[1] != "d2" || gotIDs[2] != "b1" || gotIDs[3] != "b2" {
		t.Fatalf("pending order = %v, want [d1 d2 b1 b2]", gotIDs)
	}
	if pending[0].Seq != 1 || pending[1].Seq != 2 || pending[2].Seq != 1 || pending[3].Seq != 2 {
		t.Fatalf("pending seqs = [%d %d %d %d], want [1 2 1 2]", pending[0].Seq, pending[1].Seq, pending[2].Seq, pending[3].Seq)
	}

	applied, err := s.ListDeliveriesByStatus(ctx, shared.DeliveryApplied, 10)
	if err != nil || len(applied) != 1 || applied[0].ID != "d4" || applied[0].Seq != 4 {
		t.Fatalf("applied = %+v err=%v, want d4 seq 4", applied, err)
	}
	dispatched, err := s.ListDeliveriesByStatus(ctx, shared.DeliveryDispatched, 10)
	if err != nil || len(dispatched) != 1 || dispatched[0].ID != "d3" || dispatched[0].Seq != 3 {
		t.Fatalf("dispatched = %+v err=%v, want d3 seq 3", dispatched, err)
	}
	// Legacy spellings in queries still find canonical rows.
	for _, legacy := range []string{"queued", "sent"} {
		rows, err := s.ListDeliveriesByStatus(ctx, legacy, 10)
		if err != nil {
			t.Fatalf("ListDeliveriesByStatus(%q): %v", legacy, err)
		}
		if len(rows) == 0 {
			t.Fatalf("ListDeliveriesByStatus(%q) = empty, want alias rows", legacy)
		}
	}
}

func TestInsertDeliveryLegacyCompatibility(t *testing.T) {
	s, ctx := m65NewStore(t)

	// Old callers insert repeated "queued" rows for the same agent without a
	// Seq: allocation must keep the unique (agent_id, seq) index satisfied.
	for _, id := range []string{"l1", "l2"} {
		if err := s.InsertDelivery(ctx, m65Delivery(id, "agent-a", "queued")); err != nil {
			t.Fatalf("InsertDelivery %s: %v", id, err)
		}
	}
	// An explicit Seq > 0 is honored (and the unique index rejects reuse).
	explicit := m65Delivery("l3", "agent-a", "queued")
	explicit.Seq = 10
	if err := s.InsertDelivery(ctx, explicit); err != nil {
		t.Fatalf("InsertDelivery l3 explicit seq: %v", err)
	}
	dup := m65Delivery("l4", "agent-a", "pending")
	dup.Seq = 1
	if err := s.InsertDelivery(ctx, dup); err == nil || !IsUniqueViolation(err) {
		t.Fatalf("duplicate (agent-a, seq=1) should violate unique index, err=%v", err)
	}

	for id, want := range map[string]struct {
		seq    int64
		status string
	}{
		"l1": {1, "pending"}, "l2": {2, "pending"}, "l3": {10, "pending"},
	} {
		seq, status := m65SeqStatus(t, s, ctx, id)
		if seq != want.seq || status != want.status {
			t.Fatalf("legacy row %s = seq:%d status:%q, want seq:%d status:%q", id, seq, status, want.seq, want.status)
		}
	}

	// Legacy UpdateDelivery/FinalizeDelivery names are normalized on write,
	// existing columns/attempts semantics are preserved.
	if err := s.UpdateDelivery(ctx, "l1", "sent", "followup", false, "retry"); err != nil {
		t.Fatalf("UpdateDelivery l1: %v", err)
	}
	if err := s.FinalizeDelivery(ctx, "l2", "applied", "steer", ""); err != nil {
		t.Fatalf("FinalizeDelivery l2: %v", err)
	}
	if err := s.FinalizeDelivery(ctx, "l3", "failed", "", "boom"); err != nil {
		t.Fatalf("FinalizeDelivery l3: %v", err)
	}
	seq, status := m65SeqStatus(t, s, ctx, "l1")
	if seq != 1 || status != "dispatched" {
		t.Fatalf("l1 after UpdateDelivery(sent) = seq:%d status:%q, want seq:1 dispatched", seq, status)
	}
	if _, status := m65SeqStatus(t, s, ctx, "l2"); status != "applied" {
		t.Fatalf("l2 after FinalizeDelivery = %q, want applied", status)
	}
	dispatched, err := s.ListDeliveriesByStatus(ctx, "dispatched", 10)
	if err != nil || len(dispatched) != 1 || dispatched[0].ID != "l1" || dispatched[0].AppliedMode != "followup" || dispatched[0].Attempts != 1 || dispatched[0].LastError != "retry" {
		t.Fatalf("dispatched after UpdateDelivery = %+v err=%v", dispatched, err)
	}
	// Querying by the legacy spelling matches the normalized row too.
	sent, err := s.ListDeliveriesByStatus(ctx, "sent", 10)
	if err != nil || len(sent) != 1 || sent[0].ID != "l1" {
		t.Fatalf("ListDeliveriesByStatus(sent) = %+v err=%v, want l1", sent, err)
	}
	failed, err := s.ListDeliveriesByStatus(ctx, "failed", 10)
	if err != nil || len(failed) != 1 || failed[0].ID != "l3" || failed[0].Seq != 10 || failed[0].LastError != "boom" {
		t.Fatalf("failed = %+v err=%v, want l3 seq 10", failed, err)
	}
}

func TestInsertDeliveryWithSeqConcurrent(t *testing.T) {
	s, ctx := m65NewStore(t)
	const agents = 4
	const perAgent = 12
	const hotAgent = "agent-hot"
	const hotPerAgent = 20

	type result struct {
		agent string
		seq   int64
		err   error
	}
	total := agents*perAgent + hotPerAgent
	results := make(chan result, total)
	var wg sync.WaitGroup
	run := func(agent string, i int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("c-%s-%d", agent, i)
			d, err := s.InsertDeliveryWithSeq(ctx, m65Delivery(id, agent, "pending"))
			results <- result{agent: agent, seq: d.Seq, err: err}
		}()
	}
	for a := 0; a < agents; a++ {
		agent := fmt.Sprintf("agent-%d", a)
		for i := 0; i < perAgent; i++ {
			run(agent, i)
		}
	}
	for i := 0; i < hotPerAgent; i++ {
		run(hotAgent, i)
	}
	wg.Wait()
	close(results)

	seqs := map[string][]int64{}
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent InsertDeliveryWithSeq(%s): %v", r.agent, r.err)
		}
		seqs[r.agent] = append(seqs[r.agent], r.seq)
	}
	wantCounts := map[string]int{hotAgent: hotPerAgent}
	for a := 0; a < agents; a++ {
		wantCounts[fmt.Sprintf("agent-%d", a)] = perAgent
	}
	for agent, wantN := range wantCounts {
		got := seqs[agent]
		if len(got) != wantN {
			t.Fatalf("agent %s inserted %d rows, want %d", agent, len(got), wantN)
		}
		sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
		for i, seq := range got {
			if seq != int64(i+1) {
				t.Fatalf("agent %s seq[%d] = %d, want %d (all=%v)", agent, i, seq, i+1, got)
			}
		}
	}
	// Stored rows agree with returned seqs and pending-agent enumeration is
	// deterministic.
	agentsOut, err := s.ListPendingDeliveryAgents(ctx)
	if err != nil {
		t.Fatalf("ListPendingDeliveryAgents: %v", err)
	}
	if len(agentsOut) != agents+1 {
		t.Fatalf("pending agents = %v, want %d agents", agentsOut, agents+1)
	}
	for _, agent := range agentsOut {
		var count, distinct, maxSeq int64
		if err := s.queryRow(ctx, `SELECT count(*), count(DISTINCT seq), COALESCE(MAX(seq),0) FROM deliveries WHERE agent_id = ?`, agent).Scan(&count, &distinct, &maxSeq); err != nil {
			t.Fatalf("count deliveries %s: %v", agent, err)
		}
		if count != int64(wantCounts[agent]) || distinct != count || maxSeq != count {
			t.Fatalf("agent %s rows count=%d distinct=%d max=%d, want %d", agent, count, distinct, maxSeq, wantCounts[agent])
		}
	}
}

func TestListDeliveriesForReplayAndPendingAgents(t *testing.T) {
	s, ctx := m65NewStore(t)
	insert := func(id, agent, status string) shared.Delivery {
		t.Helper()
		d, err := s.InsertDeliveryWithSeq(ctx, m65Delivery(id, agent, status))
		if err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
		return d
	}
	// agent-a: pending(1), applied(2), dispatched(3), failed(4), pending(5).
	insert("a-p1", "agent-a", "pending")
	insert("a-ap", "agent-a", "applied")
	insert("a-d1", "agent-a", "dispatched")
	insert("a-f1", "agent-a", "failed")
	insert("a-p2", "agent-a", "pending")
	// agent-b: dispatched(1), pending(2). agent-c: terminal only.
	insert("b-d1", "agent-b", "dispatched")
	insert("b-p1", "agent-b", "pending")
	insert("c-ap", "agent-c", "applied")
	insert("c-f1", "agent-c", "failed")

	replay, err := s.ListDeliveriesForReplay(ctx, "agent-a", nil)
	if err != nil {
		t.Fatalf("ListDeliveriesForReplay default: %v", err)
	}
	wantIDs := []string{"a-p1", "a-d1", "a-p2"}
	if fmt.Sprint(m65IDs(replay)) != fmt.Sprint(wantIDs) {
		t.Fatalf("default replay ids = %v, want %v", m65IDs(replay), wantIDs)
	}
	for i, wantSeq := range []int64{1, 3, 5} {
		if replay[i].Seq != wantSeq {
			t.Fatalf("default replay[%d] seq = %d, want %d", i, replay[i].Seq, wantSeq)
		}
		if replay[i].AgentID != "agent-a" {
			t.Fatalf("default replay[%d] agent = %q", i, replay[i].AgentID)
		}
	}
	// Empty slice and empty-string entries behave like the default set.
	empty, err := s.ListDeliveriesForReplay(ctx, "agent-a", []string{})
	if err != nil || fmt.Sprint(m65IDs(empty)) != fmt.Sprint(wantIDs) {
		t.Fatalf("empty-status replay = %v err=%v, want %v", m65IDs(empty), err, wantIDs)
	}
	blank, err := s.ListDeliveriesForReplay(ctx, "agent-a", []string{""})
	if err != nil || fmt.Sprint(m65IDs(blank)) != fmt.Sprint(wantIDs) {
		t.Fatalf("blank-status replay = %v err=%v, want %v", m65IDs(blank), err, wantIDs)
	}

	// Explicit filters (canonical and legacy spellings).
	cases := []struct {
		statuses []string
		want     []string
	}{
		{[]string{"failed"}, []string{"a-f1"}},
		{[]string{"applied"}, []string{"a-ap"}},
		{[]string{"dispatched"}, []string{"a-d1"}},
		{[]string{"pending"}, []string{"a-p1", "a-p2"}},
		{[]string{"sent"}, []string{"a-d1"}},
		{[]string{"queued"}, []string{"a-p1", "a-p2"}},
		{[]string{"sent", "queued"}, []string{"a-p1", "a-d1", "a-p2"}},
		{[]string{"failed", "applied"}, []string{"a-ap", "a-f1"}},
		{[]string{"no-such-status"}, []string{}},
	}
	for _, tc := range cases {
		got, err := s.ListDeliveriesForReplay(ctx, "agent-a", tc.statuses)
		if err != nil {
			t.Fatalf("ListDeliveriesForReplay(%v): %v", tc.statuses, err)
		}
		if fmt.Sprint(m65IDs(got)) != fmt.Sprint(tc.want) {
			t.Fatalf("ListDeliveriesForReplay(%v) = %v, want %v", tc.statuses, m65IDs(got), tc.want)
		}
	}
	// Another agent's rows never leak in; unknown agent is an empty slice.
	other, err := s.ListDeliveriesForReplay(ctx, "agent-b", nil)
	if err != nil || fmt.Sprint(m65IDs(other)) != "[b-d1 b-p1]" {
		t.Fatalf("agent-b replay = %v err=%v", m65IDs(other), err)
	}
	none, err := s.ListDeliveriesForReplay(ctx, "agent-unknown", nil)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("unknown agent replay = %#v err=%v, want empty non-nil", none, err)
	}

	// Pending-agent enumeration: agent-c has only terminal rows.
	agentsOut, err := s.ListPendingDeliveryAgents(ctx)
	if err != nil {
		t.Fatalf("ListPendingDeliveryAgents: %v", err)
	}
	if fmt.Sprint(agentsOut) != "[agent-a agent-b]" {
		t.Fatalf("pending agents = %v, want [agent-a agent-b]", agentsOut)
	}
	// Applying agent-b's rows removes it from the enumeration.
	if err := s.FinalizeDelivery(ctx, "b-d1", "applied", "", ""); err != nil {
		t.Fatalf("finalize b-d1: %v", err)
	}
	if err := s.FinalizeDelivery(ctx, "b-p1", "applied", "", ""); err != nil {
		t.Fatalf("finalize b-p1: %v", err)
	}
	agentsOut, err = s.ListPendingDeliveryAgents(ctx)
	if err != nil || fmt.Sprint(agentsOut) != "[agent-a]" {
		t.Fatalf("pending agents after b applied = %v err=%v, want [agent-a]", agentsOut, err)
	}
	// Resolve the rest; replay set and pending agents become empty.
	for _, id := range []string{"a-p1", "a-d1", "a-p2"} {
		if err := s.FinalizeDelivery(ctx, id, "applied", "", ""); err != nil {
			t.Fatalf("finalize %s: %v", id, err)
		}
	}
	replay, err = s.ListDeliveriesForReplay(ctx, "agent-a", nil)
	if err != nil || len(replay) != 0 {
		t.Fatalf("replay after applied = %v err=%v, want empty", m65IDs(replay), err)
	}
	agentsOut, err = s.ListPendingDeliveryAgents(ctx)
	if err != nil || agentsOut == nil || len(agentsOut) != 0 {
		t.Fatalf("pending agents after all applied = %#v err=%v, want empty non-nil", agentsOut, err)
	}
}

func TestInsertDeliveryWithSeqInsideWithTx(t *testing.T) {
	s, ctx := m65NewStore(t)

	// Rollback of the outer tx must undo the seq allocation and the insert.
	abort := errors.New("abort")
	err := s.WithTx(ctx, func(q ports.Queries) error {
		if _, err := q.InsertDeliveryWithSeq(ctx, m65Delivery("tx-abort-1", "agent-t", "pending")); err != nil {
			return err
		}
		if _, err := q.InsertDeliveryWithSeq(ctx, m65Delivery("tx-abort-2", "agent-t", "pending")); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("WithTx error = %v, want abort", err)
	}
	rows, err := s.ListDeliveriesForReplay(ctx, "agent-t", nil)
	if err != nil || len(rows) != 0 {
		t.Fatalf("rows after rollback = %v err=%v, want empty", m65IDs(rows), err)
	}

	// A successful tx gets contiguous seq values; a standalone insert after it
	// continues without gaps. Legacy InsertDelivery also reuses the open tx.
	var seqs []int64
	err = s.WithTx(ctx, func(q ports.Queries) error {
		for i := 0; i < 2; i++ {
			d, err := q.InsertDeliveryWithSeq(ctx, m65Delivery(fmt.Sprintf("tx-ok-%d", i), "agent-t", "pending"))
			if err != nil {
				return err
			}
			seqs = append(seqs, d.Seq)
		}
		return q.InsertDelivery(ctx, m65Delivery("tx-legacy", "agent-t", "dispatched"))
	})
	if err != nil {
		t.Fatalf("WithTx success: %v", err)
	}
	if fmt.Sprint(seqs) != "[1 2]" {
		t.Fatalf("in-tx seqs = %v, want [1 2]", seqs)
	}
	after, err := s.InsertDeliveryWithSeq(ctx, m65Delivery("tx-after", "agent-t", "pending"))
	if err != nil || after.Seq != 4 {
		t.Fatalf("insert after tx = seq:%d err=%v, want seq:4 (tx-legacy took 3)", after.Seq, err)
	}
	replay, err := s.ListDeliveriesForReplay(ctx, "agent-t", nil)
	if err != nil {
		t.Fatalf("replay agent-t: %v", err)
	}
	// tx-ok-0(1 pending), tx-ok-1(2 pending), tx-legacy(3 dispatched), tx-after(4 pending)
	if fmt.Sprint(m65IDs(replay)) != "[tx-ok-0 tx-ok-1 tx-legacy tx-after]" {
		t.Fatalf("replay after tx = %v", m65IDs(replay))
	}
	for i, wantSeq := range []int64{1, 2, 3, 4} {
		if replay[i].Seq != wantSeq {
			t.Fatalf("replay[%d] seq = %d, want %d", i, replay[i].Seq, wantSeq)
		}
	}
	if seq, status := m65SeqStatus(t, s, ctx, "tx-legacy"); seq != 3 || status != "dispatched" {
		t.Fatalf("tx-legacy = seq:%d status:%q, want seq:3 dispatched", seq, status)
	}
}

// TestLegacyStatusRowsReadableAndReplayable simulates rows written by a
// pre-M6.5 code path after the v8 migration (raw queued/sent spellings).
func TestLegacyStatusRowsReadableAndReplayable(t *testing.T) {
	s, ctx := m65NewStore(t)
	if _, err := s.exec(ctx,
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at, seq) VALUES ('raw-q', 'agent-l', 'room-l', '[]', 'followup', 'queued', '2026-01-01T00:00:01Z', 1)`); err != nil {
		t.Fatalf("insert raw queued row: %v", err)
	}
	if _, err := s.exec(ctx,
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at, seq) VALUES ('raw-s', 'agent-l', 'room-l', '[]', 'followup', 'sent', '2026-01-01T00:00:02Z', 2)`); err != nil {
		t.Fatalf("insert raw sent row: %v", err)
	}

	pending, err := s.ListDeliveriesByStatus(ctx, "pending", 10)
	if err != nil || len(pending) != 1 || pending[0].ID != "raw-q" || pending[0].Seq != 1 || pending[0].Status != "queued" {
		t.Fatalf("ListDeliveriesByStatus(pending) = %+v err=%v, want raw-q seq1 (legacy status preserved)", pending, err)
	}
	dispatched, err := s.ListDeliveriesByStatus(ctx, "dispatched", 10)
	if err != nil || len(dispatched) != 1 || dispatched[0].ID != "raw-s" || dispatched[0].Seq != 2 {
		t.Fatalf("ListDeliveriesByStatus(dispatched) = %+v err=%v, want raw-s seq2", dispatched, err)
	}
	replay, err := s.ListDeliveriesForReplay(ctx, "agent-l", nil)
	if err != nil || fmt.Sprint(m65IDs(replay)) != "[raw-q raw-s]" {
		t.Fatalf("replay legacy rows = %v err=%v, want [raw-q raw-s]", m65IDs(replay), err)
	}
	agentsOut, err := s.ListPendingDeliveryAgents(ctx)
	if err != nil || fmt.Sprint(agentsOut) != "[agent-l]" {
		t.Fatalf("pending agents = %v err=%v, want [agent-l]", agentsOut, err)
	}
	// A new seq-allocating insert for the same agent continues past the legacy rows.
	next, err := s.InsertDeliveryWithSeq(ctx, m65Delivery("raw-next", "agent-l", "pending"))
	if err != nil || next.Seq != 3 {
		t.Fatalf("insert after legacy rows = seq:%d err=%v, want seq:3", next.Seq, err)
	}
	// Resolving the legacy rows normalizes them on write.
	if err := s.FinalizeDelivery(ctx, "raw-q", "applied", "", ""); err != nil {
		t.Fatalf("finalize raw-q: %v", err)
	}
	if err := s.FinalizeDelivery(ctx, "raw-s", "applied", "", ""); err != nil {
		t.Fatalf("finalize raw-s: %v", err)
	}
	if _, status := m65SeqStatus(t, s, ctx, "raw-q"); status != "applied" {
		t.Fatalf("raw-q after finalize = %q, want applied", status)
	}
	replay, err = s.ListDeliveriesForReplay(ctx, "agent-l", nil)
	if err != nil || fmt.Sprint(m65IDs(replay)) != "[raw-next]" {
		t.Fatalf("replay after legacy applied = %v err=%v, want [raw-next]", m65IDs(replay), err)
	}
	if agentsOut, err = s.ListPendingDeliveryAgents(ctx); err != nil || fmt.Sprint(agentsOut) != "[agent-l]" {
		t.Fatalf("pending agents = %v err=%v, want [agent-l] (raw-next still pending)", agentsOut, err)
	}
}
