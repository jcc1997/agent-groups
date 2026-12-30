package opencode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
	"agent-groups/internal/runtime/adapters/testutil"
)

func writeInternalDelayFile(t *testing.T, path string, ms int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d\n", ms)), 0o600); err != nil {
		t.Fatalf("write prompt delay file: %v", err)
	}
}

// slowPromptDelayMs holds the fake server's POST /prompt well past the test's
// setup horizon (waitRecord + delay-file write + cancel/stop under load), so a
// "slow prompt" is still in flight when the test times it out or stops it.
const slowPromptDelayMs = 30_000

func waitInternalRecord(t *testing.T, recordPath, typ string, pred func(map[string]any) bool, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(recordPath); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var r map[string]any
				if json.Unmarshal([]byte(line), &r) != nil {
					continue
				}
				if r["type"] == typ && (pred == nil || pred(r)) {
					return r
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	raw, _ := os.ReadFile(recordPath)
	t.Fatalf("record %s not found within %s; records:\n%s", typ, timeout, raw)
	return nil
}

func startInternalAdapter(t *testing.T, mutate func(*Config), edit func(*Adapter)) (*Adapter, *testutil.Harness) {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		Config: adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-opencode-internal",
				Runtime:        "opencode",
				PermissionMode: "workspace-write",
			},
			Cwd: dir,
			Env: map[string]string{"AG_AGENT_DIR": dir},
		},
		OpencodeBin: testutil.Build(t, "internal/runtime/adapters/opencode/testdata/fakeopencode"),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if edit != nil {
		edit(a)
	}
	h := testutil.StartAdapter(t, a.Run)
	ready := h.WaitFrame(t, 15*time.Second, func(f *adapterproto.Frame) bool { return f.Type == "ready" })
	if ready.Runtime != Name {
		t.Fatalf("ready.runtime = %q, want %q", ready.Runtime, Name)
	}
	return a, h
}

func waitInternalEvent(t *testing.T, h *testutil.Harness, event string, pred func(map[string]any) bool, timeout time.Duration) map[string]any {
	t.Helper()
	frame := h.WaitFrame(t, timeout, func(f *adapterproto.Frame) bool {
		if f.Type != "event" || f.Event != event {
			return false
		}
		var data map[string]any
		_ = json.Unmarshal(f.Data, &data)
		return pred == nil || pred(data)
	})
	var data map[string]any
	_ = json.Unmarshal(frame.Data, &data)
	return data
}

// TestDefaultPromptTimeoutBelowUpstreamAckBudget pins the prompt HTTP budget
// below the hub/node deliver acknowledgement budgets (Manager RequestTimeout
// 20s, nodeBroker nodeDeliverAckTimeout 20s) so a hung POST /prompt returns a
// deterministic failure before the upper layer times out.
func TestDefaultPromptTimeoutBelowUpstreamAckBudget(t *testing.T) {
	a, err := New(Config{Config: adapterproto.Config{
		AgentSpec: protocol.AgentSpec{
			AgentID: "ag",
			Runtime: Name,
		},
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.promptTimeout != defaultPromptTimeout {
		t.Fatalf("promptTimeout = %s, want default %s", a.promptTimeout, defaultPromptTimeout)
	}
	if a.promptTimeout <= 0 || a.promptTimeout > 15*time.Second || a.promptTimeout >= 20*time.Second {
		t.Fatalf("prompt timeout %s must be <= 15s and below the 20s upstream ack budget", a.promptTimeout)
	}
}

// TestSlowPromptTimesOutWithinBudget verifies a hung prompt HTTP returns a
// send_result failure within the prompt budget (not after a 30s wait), the
// request is abandoned, and the next turn starts cleanly.
func TestSlowPromptTimesOutWithinBudget(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	delayFile := filepath.Join(t.TempDir(), "prompt-delay")
	writeInternalDelayFile(t, delayFile, slowPromptDelayMs)
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_DELAY_FILE", delayFile)

	_, h := startInternalAdapter(t, nil, func(a *Adapter) { a.promptTimeout = 200 * time.Millisecond })

	start := time.Now()
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "slow timeout", Mode: "followup"})
	res := h.WaitResult(t, "r1", 1500*time.Millisecond)
	elapsed := time.Since(start)
	if res.OKValue() {
		t.Fatalf("slow prompt unexpectedly succeeded: %+v", res)
	}
	if res.Error == nil || res.Error.Code != "SPAWN_FAILED" {
		t.Fatalf("slow prompt error = %+v, want SPAWN_FAILED", res.Error)
	}
	if elapsed < 150*time.Millisecond || elapsed > time.Second {
		t.Fatalf("prompt timed out after %s, want ~200ms budget", elapsed)
	}
	waitInternalRecord(t, recordPath, "prompt_abandoned", func(r map[string]any) bool { return r["text"] == "slow timeout" }, 2*time.Second)

	// The next turn is the server's first real turn (turn=1): the timed-out
	// prompt never became a turn.
	writeInternalDelayFile(t, delayFile, 0)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after timeout", Mode: "followup"})
	if rres := h.WaitResult(t, "r2", 5*time.Second); !rres.OKValue() {
		t.Fatalf("r2 result = %+v", rres)
	}
	var text strings.Builder
	h.WaitFrame(t, 5*time.Second, func(f *adapterproto.Frame) bool {
		if f.Type != "event" || f.Event != "text" {
			return false
		}
		var data map[string]any
		_ = json.Unmarshal(f.Data, &data)
		if s, ok := data["text"].(string); ok {
			text.WriteString(s)
		}
		return strings.Contains(text.String(), "echo=after timeout")
	})
	if !strings.Contains(text.String(), "turn=1") {
		t.Fatalf("r2 text = %q, want turn=1 (timed-out prompt must not have created a turn)", text.String())
	}
	waitInternalEvent(t, h, "turn.end", func(d map[string]any) bool {
		return d["requestId"] == "r2" && d["reason"] == "end_turn"
	}, 5*time.Second)
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 5*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// newGuardAdapter builds an adapter whose emitter writes frames into a buffer
// for internal frame assertions.
func newGuardAdapter(t *testing.T) (*Adapter, *bytes.Buffer) {
	t.Helper()
	a, err := New(Config{Config: adapterproto.Config{
		AgentSpec: protocol.AgentSpec{
			AgentID: "ag",
			Runtime: Name,
		},
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	buf := &bytes.Buffer{}
	a.emit = adapterutil.NewEmitter(buf)
	a.sessionID = "ses_test"
	return a, buf
}

// TestStalePromptResultsAreIgnored pins the generation guards: cancel clears
// the pending turn prompt so a late result can never start a turn, a stale
// generation can never clobber a newer turn, and a late steer result can never
// be applied after its turn ended or to a newer turn.
func TestStalePromptResultsAreIgnored(t *testing.T) {
	t.Run("cancelled turn prompt late result", func(t *testing.T) {
		a, buf := newGuardAdapter(t)
		engine := attachUnitTurnEngine(a, nil)
		engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "slow"}, "followup")
		a.promptSeq = 1
		a.pendingStart = &pendingPrompt{gen: 1, kind: promptKindTurn, requestID: "r1"}
		a.handleCancel(adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
		if a.pendingStart != nil {
			t.Fatalf("cancel did not clear pendingStart")
		}
		if engine.ActiveTurn() != nil {
			t.Fatalf("cancel did not clear the active turn: %+v", engine.ActiveTurn())
		}
		a.onPromptResult(promptResult{gen: 1, kind: promptKindTurn})
		if a.turn != nil || engine.ActiveTurn() != nil {
			t.Fatalf("late prompt result started a turn: %+v", a.turn)
		}
		out := buf.String()
		if !strings.Contains(out, `"type":"cancel_result"`) || !strings.Contains(out, `"requestId":"c1"`) {
			t.Fatalf("missing cancel_result: %s", out)
		}
		if !strings.Contains(out, `"code":"CANCELLED"`) {
			t.Fatalf("missing CANCELLED send_result for cancelled prompt: %s", out)
		}
		if strings.Contains(out, `"turn.start"`) {
			t.Fatalf("cancelled prompt emitted turn.start: %s", out)
		}
	})

	t.Run("stale generation does not clobber new turn", func(t *testing.T) {
		a, buf := newGuardAdapter(t)
		engine := attachUnitTurnEngine(a, nil)
		a.promptSeq = 1
		engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
		a.pendingStart = &pendingPrompt{gen: 1, kind: promptKindTurn, requestID: "r1"}
		a.onPromptResult(promptResult{gen: 1, kind: promptKindTurn, err: fmt.Errorf("timed out")})
		if engine.ActiveTurn() != nil {
			t.Fatalf("failed start left an active turn: %+v", engine.ActiveTurn())
		}
		// Start a newer turn (gen 2) and acknowledge it.
		a.promptSeq = 2
		engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "two"}, "followup")
		defer engine.StopTurnTimer()
		a.pendingStart = &pendingPrompt{gen: 2, kind: promptKindTurn, requestID: "r2"}
		a.onPromptResult(promptResult{gen: 2, kind: promptKindTurn})
		if a.turn == nil || engine.ActiveTurn() == nil || engine.ActiveTurn().RequestID != "r2" {
			t.Fatalf("new turn not active: %+v", a.turn)
		}
		before := strings.Count(buf.String(), `"turn.start"`)
		a.onPromptResult(promptResult{gen: 1, kind: promptKindTurn})
		if a.turn == nil || engine.ActiveTurn() == nil || engine.ActiveTurn().RequestID != "r2" {
			t.Fatalf("stale result clobbered new turn: %+v", a.turn)
		}
		if after := strings.Count(buf.String(), `"turn.start"`); after != before || after != 1 {
			t.Fatalf("turn.start count before/after stale result = %d/%d, want 1/1", before, after)
		}
	})

	t.Run("late steer result after turn end", func(t *testing.T) {
		a, buf := newGuardAdapter(t)
		engine := attachUnitTurnEngine(a, nil)
		engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "unit"}, "followup")
		a.turn = unitTurnState()
		a.pendingSteers[5] = &pendingPrompt{gen: 5, kind: promptKindSteer, requestID: "s1", turnRequestID: "r1"}
		a.finishTurn()
		if a.turn != nil || engine.ActiveTurn() != nil {
			t.Fatalf("finishTurn left turn active")
		}
		a.onPromptResult(promptResult{gen: 5, kind: promptKindSteer})
		out := buf.String()
		if n := strings.Count(out, `"requestId":"s1"`); n != 1 {
			t.Fatalf("steer send_result count = %d, want 1: %s", n, out)
		}
		if !strings.Contains(out, `"code":"STEER_FAILED"`) {
			t.Fatalf("missing STEER_FAILED for ended turn: %s", out)
		}
	})

	t.Run("steer result never applies to a newer turn", func(t *testing.T) {
		a, buf := newGuardAdapter(t)
		engine := attachUnitTurnEngine(a, nil)
		engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "unit"}, "followup")
		defer engine.StopTurnTimer()
		current := engine.ActiveTurn()
		if current == nil || current.RequestID != "r2" {
			t.Fatalf("active turn = %+v, want r2", current)
		}
		a.turn = unitTurnState()
		a.pendingSteers[7] = &pendingPrompt{gen: 7, kind: promptKindSteer, requestID: "s2", turnRequestID: "r1"}
		a.onPromptResult(promptResult{gen: 7, kind: promptKindSteer})
		if current.SteerCount != 0 {
			t.Fatalf("late steer counted on newer turn: steers=%d", current.SteerCount)
		}
		out := buf.String()
		if !strings.Contains(out, `"code":"STEER_FAILED"`) {
			t.Fatalf("missing STEER_FAILED for stale steer: %s", out)
		}
	})
}

// TestSteerDuringPendingTurnStartDegrades verifies a steer arriving while the
// prompt HTTP for a new turn is still unacknowledged is not injected: it
// queues as an agent-idle degraded followup, and after the acknowledgement
// steers use the async steer prompt path.
func TestSteerDuringPendingTurnStartDegrades(t *testing.T) {
	a, buf := newGuardAdapter(t)
	engine := attachUnitTurnEngine(a, nil)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "first"}, "followup")
	a.promptSeq = 1
	a.pendingStart = &pendingPrompt{gen: 1, kind: promptKindTurn, requestID: "r1"}
	defer engine.StopTurnTimer()

	a.handleSend(adapterproto.Inbound{RequestID: "s1", Text: "early", Mode: "steer"})
	if engine.QueueLen() != 1 {
		t.Fatalf("queue len = %d, want 1", engine.QueueLen())
	}
	if len(a.pendingSteers) != 0 {
		t.Fatalf("steer prompt started before prompt ack: %v", a.pendingSteers)
	}
	out := buf.String()
	if !strings.Contains(out, `"requestId":"s1"`) || !strings.Contains(out, `"appliedMode":"followup"`) ||
		!strings.Contains(out, `"degraded":true`) || !strings.Contains(out, `"degradeReason":"agent-idle"`) {
		t.Fatalf("early steer was not acknowledged as agent-idle degraded followup: %s", out)
	}

	// Acknowledging the pending start marks the turn started; a steer now goes
	// through the async steer prompt (no send_result until the prompt result).
	a.onPromptResult(promptResult{gen: 1, kind: promptKindTurn})
	if a.turn == nil || engine.ActiveTurn() == nil || !engine.ActiveTurn().Started {
		t.Fatalf("turn not started after ack: side=%+v engine=%+v", a.turn, engine.ActiveTurn())
	}
	before := buf.String()
	a.handleSend(adapterproto.Inbound{RequestID: "s2", Text: "late", Mode: "steer"})
	if len(a.pendingSteers) != 1 {
		t.Fatalf("pending steers = %d, want 1", len(a.pendingSteers))
	}
	for _, p := range a.pendingSteers {
		if p.requestID != "s2" || p.turnRequestID != "r1" {
			t.Fatalf("pending steer = %+v, want s2 bound to r1", p)
		}
		if p.cancel != nil {
			p.cancel()
		}
	}
	for gen := range a.pendingSteers {
		delete(a.pendingSteers, gen)
	}
	a.bgWG.Wait()
	if buf.String() != before {
		t.Fatalf("steer emitted a result before its prompt completed: %s", buf.String()[len(before):])
	}
}

// TestPromptIDFor pins the OpenCode prompt idempotency id: deterministic per
// (session, delivery key), valid msg_* format, and distinct across keys and
// sessions.
func TestPromptIDFor(t *testing.T) {
	a := promptIDFor("ses_a", "dlv-1", "req-1")
	if !strings.HasPrefix(a, "msg_") {
		t.Fatalf("prompt id = %q, want msg_* prefix", a)
	}
	for _, r := range a[len("msg_"):] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_') {
			t.Fatalf("prompt id %q contains unsupported character %q", a, r)
		}
	}
	if got := promptIDFor("ses_a", "dlv-1", "req-different"); got != a {
		t.Fatalf("same idempotency key gave different prompt id: %q vs %q", got, a)
	}
	if got := promptIDFor("ses_a", "", "req-1"); got != promptIDFor("ses_a", "req-1", "req-other") {
		t.Fatalf("requestId fallback = %q, want same id as explicit key %q", got, promptIDFor("ses_a", "req-1", "req-other"))
	}
	if got := promptIDFor("ses_a", "dlv-2", "req-1"); got == a {
		t.Fatalf("different delivery key gave the same prompt id %q", got)
	}
	if got := promptIDFor("ses_b", "dlv-1", "req-1"); got == a {
		t.Fatalf("different session gave the same prompt id %q", got)
	}
	if got := promptIDFor("ses_a", "", ""); got != "" {
		t.Fatalf("empty key produced prompt id %q", got)
	}
}

// TestPromptGoroutineReclaimedOnStop verifies stop cancels a slow prompt HTTP
// call and cleanup waits for its goroutine, so no prompt goroutine leaks after
// the adapter exits.
func TestPromptGoroutineReclaimedOnStop(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	delayFile := filepath.Join(t.TempDir(), "prompt-delay")
	writeInternalDelayFile(t, delayFile, slowPromptDelayMs)
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_DELAY_FILE", delayFile)

	a, h := startInternalAdapter(t, nil, nil)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "slow stop", Mode: "followup"})
	waitInternalRecord(t, recordPath, "prompt_received", func(r map[string]any) bool { return r["text"] == "slow stop" }, 5*time.Second)

	start := time.Now()
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 1500*time.Millisecond); err != nil {
		t.Fatalf("adapter exit during slow prompt: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("stop during slow prompt took %s, want < 1.5s", elapsed)
	}
	done := make(chan struct{})
	go func() {
		a.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("prompt goroutine leaked after stop")
	}
}
