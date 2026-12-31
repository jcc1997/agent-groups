package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func stalledNoticesFor(t *testing.T, env *appEnv, recipientID string) []shared.Notice {
	t.Helper()
	list, err := env.store.ListNotices(context.Background(), recipientID, "", 50)
	if err != nil {
		t.Fatalf("ListNotices(%s): %v", recipientID, err)
	}
	out := []shared.Notice{}
	for _, n := range list {
		if n.Kind == "agent.stalled" {
			out = append(out, n)
		}
	}
	return out
}

func waitStalledNotices(t *testing.T, env *appEnv, recipientID string, want int) []shared.Notice {
	t.Helper()
	var got []shared.Notice
	waitUntil(t, "agent.stalled notices for "+recipientID, func() bool {
		got = stalledNoticesFor(t, env, recipientID)
		return len(got) >= want
	})
	return got
}

// driveTimeoutTurn runs the S1+S2 event sequence for one retryable-timeout
// interrupted turn: turn.started -> status=stalled -> timeout turn.finished.
func driveTimeoutTurn(t *testing.T, env *appEnv, agentID, turnID string) {
	t.Helper()
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: turnID}
	waitStatus(t, env, agentID, shared.AgentRunning)
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentStalled,
		Error: "TURN_TIMEOUT: turn did not finish", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true,
	}
	waitStatus(t, env, agentID, shared.AgentStalled)
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, TurnID: turnID,
		Status: "interrupted", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true,
	}
}

// S3 (#42): a Niuma interrupted by a retryable timeout notifies only its
// Leader (never the CoS), with an actionable hint, the turnId/code in the
// payload, and no automatic restart/continue side effect.
func TestAgentStalledNoticeNotifiesLeaderOnly(t *testing.T) {
	f := newManagerFixture(t)
	setAgentBusyForTest(t, f.env, f.leaderA)
	setAgentBusyForTest(t, f.env, f.cosID)

	beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
	driveTimeoutTurn(t, f.env, f.niumaA, "turn-n1")
	waitStalledNotices(t, f.env, f.leaderA, 1)

	if got := stalledNoticesFor(t, f.env, f.leaderA); len(got) != 1 {
		t.Fatalf("leader agent.stalled notices = %d, want 1", len(got))
	}
	if got := stalledNoticesFor(t, f.env, f.cosID); len(got) != 0 {
		t.Fatalf("cos agent.stalled notices = %d, want 0 (only the Leader is notified)", len(got))
	}
	// No auto restart/retry: the Niuma stays stalled and nothing was respawned.
	if got := f.env.agent(f.niumaA).Status; got != shared.AgentStalled {
		t.Fatalf("niuma status = %q, want stalled", got)
	}
	if got := f.env.rt.spawnCountFor(f.niumaA); got != beforeSpawns {
		t.Fatalf("spawn count changed %d -> %d, want no automatic restart", beforeSpawns, got)
	}

	// notice_list exposes the structured payload + hint.
	raw, serr := f.env.callTool(f.leaderA, "notice_list", map[string]any{})
	if serr != nil {
		t.Fatalf("leader notice_list: %v", serr)
	}
	items := noticeSystemItems(t, raw.(map[string]any))
	if len(items) != 1 {
		t.Fatalf("leader systemNotices = %v, want 1", items)
	}
	item := items[0]
	if item["kind"] != "agent.stalled" {
		t.Fatalf("item kind = %v, want agent.stalled", item["kind"])
	}
	if item["agentId"] != f.niumaA {
		t.Fatalf("item agentId = %v, want %s", item["agentId"], f.niumaA)
	}
	if item["turnId"] != "turn-n1" {
		t.Fatalf("item turnId = %v, want turn-n1", item["turnId"])
	}
	if item["code"] != "TURN_TIMEOUT" {
		t.Fatalf("item code = %v, want TURN_TIMEOUT", item["code"])
	}
	hint, _ := item["hint"].(string)
	noticeContainsAll(t, "leader agent.stalled hint", hint,
		[]string{"worker_list", "worker_continue", "worker_restart", "不自动"},
		[]string{"Boss", "switch_model", "agent_retry"})
	if msg, _ := item["message"].(string); !strings.Contains(msg, "超时打断") {
		t.Fatalf("item message = %q, want mention of timeout interruption", msg)
	}

	// CoS sees no notice.
	cosRaw, serr := f.env.callTool(f.cosID, "notice_list", map[string]any{})
	if serr != nil {
		t.Fatalf("cos notice_list: %v", serr)
	}
	if cosItems := noticeSystemItems(t, cosRaw.(map[string]any)); len(cosItems) != 0 {
		t.Fatalf("cos systemNotices = %v, want none", cosItems)
	}
}

// The same interrupted turn (same TurnID) is notified only once; a repeated
// timeout turn.finished must not send a second notice.
func TestAgentStalledNoticeDedupesSameTurnID(t *testing.T) {
	f := newManagerFixture(t)
	setAgentBusyForTest(t, f.env, f.leaderA)

	driveTimeoutTurn(t, f.env, f.niumaA, "turn-dup")
	waitStalledNotices(t, f.env, f.leaderA, 1)

	// Re-deliver the same turn.finished for the same TurnID.
	f.env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: f.niumaA, TurnID: "turn-dup",
		Status: "interrupted", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true,
	}
	time.Sleep(150 * time.Millisecond)
	if got := stalledNoticesFor(t, f.env, f.leaderA); len(got) != 1 {
		t.Fatalf("leader agent.stalled notices after duplicate turn.finished = %d, want 1", len(got))
	}
}

// A Leader interrupted by a retryable timeout notifies the CoS with a hint
// naming only CoS recovery tools (agent_*).
func TestAgentStalledNoticeNotifiesCoSForLeader(t *testing.T) {
	f := newManagerFixture(t)
	setAgentBusyForTest(t, f.env, f.cosID)

	driveTimeoutTurn(t, f.env, f.leaderA, "turn-l1")
	waitStalledNotices(t, f.env, f.cosID, 1)

	if got := stalledNoticesFor(t, f.env, f.cosID); len(got) != 1 {
		t.Fatalf("cos agent.stalled notices = %d, want 1", len(got))
	}
	raw, serr := f.env.callTool(f.cosID, "notice_list", map[string]any{})
	if serr != nil {
		t.Fatalf("cos notice_list: %v", serr)
	}
	items := noticeSystemItems(t, raw.(map[string]any))
	if len(items) != 1 {
		t.Fatalf("cos systemNotices = %v, want 1", items)
	}
	hint, _ := items[0]["hint"].(string)
	noticeContainsAll(t, "cos agent.stalled hint", hint,
		[]string{"agent_get", "agent_continue", "agent_restart", "不自动"},
		[]string{"Boss", "worker_continue", "worker_restart"})
	if items[0]["role"] != shared.RoleLeader {
		t.Fatalf("cos item role = %v, want leader", items[0]["role"])
	}
	if items[0]["turnId"] != "turn-l1" {
		t.Fatalf("cos item turnId = %v, want turn-l1", items[0]["turnId"])
	}
}

// A clean turn.finished sends no notice; once the agent recovers, a new
// interrupted TurnID notifies again (the dedup clears on recovery).
func TestAgentStalledNoticeCleanFinishSilentThenNewTurnNotifies(t *testing.T) {
	f := newManagerFixture(t)
	setAgentBusyForTest(t, f.env, f.leaderA)

	driveTimeoutTurn(t, f.env, f.niumaA, "turn-old")
	waitStalledNotices(t, f.env, f.leaderA, 1)

	// Clean recovery: a plain turn.finished with no timeout classification.
	f.env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: f.niumaA, TurnID: "turn-clean", Status: "completed",
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	time.Sleep(100 * time.Millisecond)
	if got := stalledNoticesFor(t, f.env, f.leaderA); len(got) != 1 {
		t.Fatalf("leader agent.stalled notices after clean finish = %d, want 1 (no new notice)", len(got))
	}

	// A new interrupted turn after recovery notifies again.
	driveTimeoutTurn(t, f.env, f.niumaA, "turn-new")
	waitStalledNotices(t, f.env, f.leaderA, 2)
	if got := stalledNoticesFor(t, f.env, f.leaderA); len(got) != 2 {
		t.Fatalf("leader agent.stalled notices after new turn = %d, want 2", len(got))
	}
}

// A CoS interrupted by a timeout sends no notice (its page reads the agent
// view/SSE directly).
func TestAgentStalledNoticeCoSSendsNothing(t *testing.T) {
	f := newManagerFixture(t)
	setAgentBusyForTest(t, f.env, f.leaderA)
	setAgentBusyForTest(t, f.env, f.cosID)

	driveTimeoutTurn(t, f.env, f.cosID, "turn-cos")
	waitStatus(t, f.env, f.cosID, shared.AgentStalled)
	time.Sleep(150 * time.Millisecond)
	if got := stalledNoticesFor(t, f.env, f.leaderA); len(got) != 0 {
		t.Fatalf("leader agent.stalled notices after CoS timeout = %d, want 0", len(got))
	}
	if got := stalledNoticesFor(t, f.env, f.cosID); len(got) != 0 {
		t.Fatalf("cos agent.stalled notices after CoS timeout = %d, want 0", len(got))
	}
}
