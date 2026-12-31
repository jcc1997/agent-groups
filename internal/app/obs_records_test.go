package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime"
)

func TestTurnRecordsAndMetricsSnapshot(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, roomID := env.createLeader("周")
	ctx := context.Background()

	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	time.Sleep(20 * time.Millisecond)
	// Boss message → delivery (start line) → tool call → turn finish (end line).
	if _, err := env.bossText(roomID, "记录这一回合", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	if sends := env.waitSends(leaderID, 1); len(sends) == 0 {
		t.Fatalf("delivery missing")
	}
	time.Sleep(30 * time.Millisecond) // cursor advance happens after the send
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"收到"}}},
	}); toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if last := env.app.lastTurn(leaderID); last != nil && last.Status == turnStatusReplied {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	turnsDir := filepath.Join(env.dir, "logs", "turns", leaderID)
	files, err := os.ReadDir(turnsDir)
	if err != nil || len(files) == 0 {
		t.Fatalf("turn records missing: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(turnsDir, files[0].Name()))
	if err != nil {
		t.Fatalf("read turn records: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 {
		t.Fatalf("turn records = %d lines, want start+end", len(lines))
	}
	var start, end map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &start)
	_ = json.Unmarshal([]byte(lines[len(lines)-1]), &end)
	if start["phase"] != "start" || start["deliveryId"] == nil {
		t.Fatalf("start line = %v", start)
	}
	if len(start["messages"].([]any)) == 0 {
		t.Fatalf("start messages ids missing: %v", start)
	}
	msgRef := start["messages"].([]any)[0].(map[string]any)
	if msgRef["roomId"] != roomID || msgRef["seq"].(float64) != 1 {
		t.Fatalf("message ref = %v", msgRef)
	}
	if strings.Contains(string(raw), "记录这一回合") || strings.Contains(string(raw), "收到") {
		t.Fatalf("turn records must not contain message bodies")
	}
	if end["phase"] != "end" {
		t.Fatalf("end line = %v", end)
	}
	turn := end["turn"].(map[string]any)
	if turn["outcome"] != "completed" || end["toolCalls"] == nil {
		t.Fatalf("end turn = %v", turn)
	}
	toolCalls := end["toolCalls"].([]any)
	found := false
	for _, tc := range toolCalls {
		if tc.(map[string]any)["name"] == "room_say" && tc.(map[string]any)["status"] == "ok" {
			found = true
		}
	}
	if !found {
		t.Fatalf("room_say toolCall missing: %v", toolCalls)
	}

	// Metrics snapshot (10s loop; call directly for determinism).
	env.app.WriteMetricsSnapshot(ctx)
	metricsRaw, err := os.ReadFile(filepath.Join(env.dir, "obs", "metrics.jsonl"))
	if err != nil {
		t.Fatalf("metrics file: %v", err)
	}
	var snapshot map[string]any
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(string(metricsRaw)), "\n")[0]), &snapshot); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	agents := snapshot["agents"].(map[string]any)
	if agents["idle"] == nil || snapshot["deliveryQueueDepth"] == nil || snapshot["sseConnections"] == nil {
		t.Fatalf("metrics snapshot = %v", snapshot)
	}
	if snapshot["errorsTotal"].(map[string]any)["app"] == nil {
		t.Fatalf("errorsTotal = %v", snapshot["errorsTotal"])
	}
}

func TestObsSpanNamesAndTraceIDs(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, roomID := env.createLeader("周")
	if _, err := env.bossText(roomID, "span", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	env.waitSends(leaderID, 1)
	// waitSends returns as soon as the fake runtime records the wire send —
	// before the hub settles the delivery, which is where the agent.turn span
	// is opened and its handle recorded on the turn state. turn.finished ends
	// that span; when it is consumed first (slow settle under load) the
	// handle lands on an already-finished turn and is never ended, so
	// SimpleSpanProcessor never exports it and the wait below times out.
	// Wait for the span handle to be recorded before driving the turn events.
	waitUntil(t, "agent.turn span opened", func() bool {
		env.app.turnsMu.Lock()
		defer env.app.turnsMu.Unlock()
		st := env.app.turns[leaderID]
		return st != nil && st.span.Valid()
	})
	if _, toolErr := env.callTool(leaderID, "whoami", map[string]any{}); toolErr != nil {
		t.Fatalf("whoami: %v", toolErr)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID}
	// Trace spans are written asynchronously by the event loop; wait for the
	// expected spans instead of a fixed 150ms sleep (load 20-40 flakes).
	tracesPath := filepath.Join(env.dir, "obs", "traces.jsonl")
	waitUntil(t, "obs spans written", func() bool {
		data, err := os.ReadFile(tracesPath)
		if err != nil {
			return false
		}
		return strings.Contains(string(data), `"name":"agent.turn"`) &&
			strings.Contains(string(data), `"name":"tool.call"`) &&
			strings.Contains(string(data), `"name":"delivery.flush"`)
	})
	raw, err := os.ReadFile(tracesPath)
	if err != nil {
		t.Fatalf("traces: %v", err)
	}
	names := map[string]bool{}
	var first map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		names[rec["name"].(string)] = true
		if first == nil {
			first = rec
		}
	}
	for _, want := range []string{"tool.call", "delivery.flush", "agent.turn"} {
		if !names[want] {
			t.Fatalf("span %q missing (have %v)", want, names)
		}
	}
	if first["trace_id"] == "" {
		t.Fatalf("trace_id missing in span")
	}
	_ = context.Background()
}

func TestObsDisabledWritesNoObsFiles(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.ObsEnabled = false
		d.TurnRecords = false
		d.Metrics = false
		d.Tracer = nil
	})
	leaderID, _, roomID := env.createLeader("周")
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	time.Sleep(20 * time.Millisecond)
	if _, err := env.bossText(roomID, "quiet", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	env.waitSends(leaderID, 1)
	time.Sleep(30 * time.Millisecond)
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"ok"}}},
	}); toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID}
	time.Sleep(100 * time.Millisecond)
	env.app.WriteMetricsSnapshot(context.Background())
	env.app.RunMaintenance(context.Background())

	if _, err := os.Stat(filepath.Join(env.dir, "obs", "traces.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("traces.jsonl written with obs disabled: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "obs", "metrics.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("metrics.jsonl written with obs disabled: %v", err)
	}
	turnsDir := filepath.Join(env.dir, "logs", "turns")
	err := filepath.WalkDir(turnsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			t.Fatalf("turn record written with obs disabled: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk turns: %v", err)
	}
}
