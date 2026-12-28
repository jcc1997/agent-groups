package codex

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// stubTurnHost accepts turns without touching a vendor process so white-box
// tests can establish engine turn state through the public TurnEngine API.
type stubTurnHost struct{ a *Adapter }

func (stubTurnHost) BeginTurn(adapterproto.Inbound) bool { return true }
func (stubTurnHost) InjectSteer(*adapterutil.Turn, adapterproto.Inbound) adapterutil.SteerResult {
	return adapterutil.SteerUnavailable
}
func (stubTurnHost) AbandonActiveTurn(*adapterutil.Turn)   {}
func (h stubTurnHost) TurnFinished(turn *adapterutil.Turn) { h.a.turnFinished(turn) }
func (stubTurnHost) Logf(string, ...any)                   {}

func newTestTurnEngine(a *Adapter) *adapterutil.TurnEngine {
	var emit adapterutil.TurnEmitter
	if a.emit != nil {
		emit = a.emit
	}
	engine := adapterutil.NewTurnEngine(adapterutil.TurnEngineConfig{
		DeferTurnStart: true,
		Emitter:        emit,
	})
	engine.SetHost(stubTurnHost{a: a})
	return engine
}

func startActiveTurn(turns *adapterutil.TurnEngine, requestID, turnID string) {
	turns.HandleSend(adapterproto.Inbound{Type: "send", RequestID: requestID, Text: "text", Mode: "followup"}, "followup")
	if turn := turns.ActiveTurn(); turn != nil {
		turn.TurnID = turnID
	}
}

type emittedFrame struct {
	Type  string         `json:"type"`
	Event string         `json:"event"`
	Data  map[string]any `json:"data"`
}

func decodeEmittedFrames(t *testing.T, buf *bytes.Buffer) []emittedFrame {
	t.Helper()
	var out []emittedFrame
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for dec.More() {
		var f emittedFrame
		if err := dec.Decode(&f); err != nil {
			t.Fatalf("decode emitted frame: %v (%s)", err, buf.String())
		}
		out = append(out, f)
	}
	return out
}

func TestTimeoutForceEndMarksTimedOutAndIgnoresLateCompletion(t *testing.T) {
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
	a.turns = newTestTurnEngine(a)
	startActiveTurn(a.turns, "req-1", "turn-1")
	a.turnSeq = 1
	a.turnTimedOut = true

	a.onTimer(timerEvent{kind: timerForceEnd})

	frames := decodeEmittedFrames(t, &buf)
	if len(frames) != 1 || frames[0].Type != "event" || frames[0].Event != "turn.end" {
		t.Fatalf("force-end frames = %+v, want one turn.end event", frames)
	}
	end := frames[0].Data
	if reason, _ := end["reason"].(string); reason != "timeout" {
		t.Fatalf("force-end turn.end reason = %q, want timeout (%v)", reason, end)
	}
	if timedOut, _ := end["timedOut"].(bool); !timedOut {
		t.Fatalf("force-end turn.end missing timedOut=true marker: %v", end)
	}
	if turn := a.turns.ActiveTurn(); turn != nil {
		t.Fatalf("active turn after force-end = %+v, want cleared", turn)
	}

	// A late turn/completed for the force-ended turn must not emit a second
	// terminal turn.end (it would violate the single turn.finished invariant).
	buf.Reset()
	a.onTurnCompleted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"turn-1","status":"interrupted"}}`))
	if buf.Len() != 0 {
		frames = decodeEmittedFrames(t, &buf)
		t.Fatalf("late turn/completed after force-end emitted frames: %+v", frames)
	}
}

func TestTimedOutTurnCompletedCarriesTimedOutMarker(t *testing.T) {
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
	a.turns = newTestTurnEngine(a)
	startActiveTurn(a.turns, "req-1", "turn-1")
	a.turnTimedOut = true

	a.onTurnCompleted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"turn-1","status":"interrupted","durationMs":1}}`))
	frames := decodeEmittedFrames(t, &buf)
	if len(frames) != 1 || frames[0].Event != "turn.end" {
		t.Fatalf("timed-out completion frames = %+v, want one turn.end event", frames)
	}
	end := frames[0].Data
	if reason, _ := end["reason"].(string); reason != "interrupted" {
		t.Fatalf("timed-out completion reason = %q, want interrupted (%v)", reason, end)
	}
	if timedOut, _ := end["timedOut"].(bool); !timedOut {
		t.Fatalf("timed-out completion missing timedOut=true marker: %v", end)
	}
	if a.turnTimedOut || a.turns.ActiveTurn() != nil {
		t.Fatalf("adapter state after timed-out completion not reset: timedOut=%v active=%+v", a.turnTimedOut, a.turns.ActiveTurn())
	}

	// A user cancel also ends with status=interrupted, but without a timeout
	// marker so the supervisor resets the streak.
	buf.Reset()
	startActiveTurn(a.turns, "req-2", "turn-2")
	a.turnTimedOut = false
	a.onTurnCompleted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"turn-2","status":"interrupted","durationMs":1}}`))
	frames = decodeEmittedFrames(t, &buf)
	if len(frames) != 1 {
		t.Fatalf("user-cancel completion frames = %+v, want one turn.end event", frames)
	}
	raw, _ := json.Marshal(frames[0].Data)
	if strings.Contains(string(raw), "timedOut") {
		t.Fatalf("user-cancelled turn.end carries timedOut marker: %s", raw)
	}
}
