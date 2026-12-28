package adapterutil

import (
	"reflect"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

type turnTestFrame struct {
	Kind          string
	RequestID     string
	OK            bool
	AppliedMode   string
	Degraded      bool
	DegradeReason string
	ErrCode       string
	ErrMsg        string
	Cancelled     *bool
	Event         string
	Data          map[string]any
}

type recordingTurnEmitter struct {
	frames []turnTestFrame
}

func (r *recordingTurnEmitter) SendResult(requestID string, ok bool, appliedMode string, degraded bool, errCode, errMsg string) {
	r.frames = append(r.frames, turnTestFrame{
		Kind: "send_result", RequestID: requestID, OK: ok, AppliedMode: appliedMode,
		Degraded: degraded, ErrCode: errCode, ErrMsg: errMsg,
	})
}

func (r *recordingTurnEmitter) SendResultWithDegrade(requestID string, ok bool, appliedMode string, degraded bool, degradeReason, errCode, errMsg string) {
	r.frames = append(r.frames, turnTestFrame{
		Kind: "send_result", RequestID: requestID, OK: ok, AppliedMode: appliedMode,
		Degraded: degraded, DegradeReason: degradeReason, ErrCode: errCode, ErrMsg: errMsg,
	})
}

func (r *recordingTurnEmitter) CancelResult(requestID string, ok, cancelled bool, errCode, errMsg string) {
	c := cancelled
	r.frames = append(r.frames, turnTestFrame{
		Kind: "cancel_result", RequestID: requestID, OK: ok, Cancelled: &c, ErrCode: errCode, ErrMsg: errMsg,
	})
}

func (r *recordingTurnEmitter) Event(name string, data map[string]any) {
	r.frames = append(r.frames, turnTestFrame{Kind: "event", Event: name, Data: data})
}

func (r *recordingTurnEmitter) reset() {
	r.frames = nil
}

type recordingTurnHost struct {
	beginCalls []adapterproto.Inbound
	beginFail  map[string]bool
	steer      map[string]SteerResult
	injected   []string
	abandoned  []string
	finished   []string
	logs       []string
}

func newRecordingTurnHost() *recordingTurnHost {
	return &recordingTurnHost{
		beginFail: map[string]bool{},
		steer:     map[string]SteerResult{},
	}
}

func (h *recordingTurnHost) BeginTurn(cmd adapterproto.Inbound) bool {
	h.beginCalls = append(h.beginCalls, cmd)
	return !h.beginFail[cmd.RequestID]
}

func (h *recordingTurnHost) InjectSteer(turn *Turn, cmd adapterproto.Inbound) SteerResult {
	h.injected = append(h.injected, cmd.RequestID)
	if result, ok := h.steer[cmd.RequestID]; ok {
		return result
	}
	return SteerUnavailable
}

func (h *recordingTurnHost) AbandonActiveTurn(turn *Turn) {
	h.abandoned = append(h.abandoned, turn.RequestID)
}

func (h *recordingTurnHost) TurnFinished(turn *Turn) {
	h.finished = append(h.finished, turn.RequestID)
}

func (h *recordingTurnHost) Logf(format string, args ...any) {
	h.logs = append(h.logs, format)
}

func newTurnEngineForTest(limit int, host *recordingTurnHost) (*TurnEngine, *recordingTurnEmitter) {
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:      limit,
		TurnTimeout:     time.Hour,
		MaxOrphanSteers: 8,
		Emitter:         emit,
	})
	engine.SetHost(host)
	return engine, emit
}

func eventNames(frames []turnTestFrame) []string {
	names := make([]string, 0, len(frames))
	for _, frame := range frames {
		if frame.Kind == "event" {
			names = append(names, frame.Event)
		}
	}
	return names
}

func TestTurnEngineQueueLimitFIFOAndDispatch(t *testing.T) {
	host := newRecordingTurnHost()
	engine, emit := newTurnEngineForTest(2, host)

	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r1" {
		t.Fatalf("active turn = %+v, want r1", turn)
	}
	if len(host.beginCalls) != 1 || host.beginCalls[0].RequestID != "r1" {
		t.Fatalf("begin calls = %+v, want r1", host.beginCalls)
	}
	if len(emit.frames) != 2 || emit.frames[0].Kind != "send_result" || !emit.frames[0].OK ||
		emit.frames[0].AppliedMode != "followup" || emit.frames[0].Degraded ||
		emit.frames[1].Kind != "event" || emit.frames[1].Event != "turn.start" {
		t.Fatalf("start frames = %+v", emit.frames)
	}

	emit.reset()
	engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "two"}, "followup")
	engine.HandleSend(adapterproto.Inbound{RequestID: "r3", Text: "three"}, "")
	if engine.QueueLen() != 2 {
		t.Fatalf("queue len = %d, want 2", engine.QueueLen())
	}
	if len(host.beginCalls) != 1 {
		t.Fatalf("queued sends started turns: %+v", host.beginCalls)
	}
	for i, want := range []string{"r2", "r3"} {
		frame := emit.frames[i]
		if frame.Kind != "send_result" || frame.RequestID != want || !frame.OK || frame.AppliedMode != "followup" || frame.Degraded {
			t.Fatalf("queue frame %d = %+v, want ok followup for %s", i, frame, want)
		}
	}

	emit.reset()
	engine.HandleSend(adapterproto.Inbound{RequestID: "r4", Text: "four"}, "followup")
	if engine.QueueLen() != 2 {
		t.Fatalf("queue len after full = %d, want 2", engine.QueueLen())
	}
	if len(emit.frames) != 1 {
		t.Fatalf("queue full frames = %+v, want one send_result", emit.frames)
	}
	full := emit.frames[0]
	if full.Kind != "send_result" || full.RequestID != "r4" || full.OK ||
		full.ErrCode != "QUEUE_FULL" || full.ErrMsg != "too many queued sends; wait for the current turn to finish" {
		t.Fatalf("queue full frame = %+v", full)
	}

	// Ending r1 dispatches r2 (FIFO) without a second send_result, after turn.end.
	emit.reset()
	engine.FinishTurn("completed", nil, "")
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r2" {
		t.Fatalf("active turn after finish = %+v, want r2", turn)
	}
	if engine.QueueLen() != 1 {
		t.Fatalf("queue len after dispatch = %d, want 1", engine.QueueLen())
	}
	if len(host.beginCalls) != 2 || host.beginCalls[1].RequestID != "r2" {
		t.Fatalf("begin calls after finish = %+v, want r2 second", host.beginCalls)
	}
	if got := eventNames(emit.frames); !reflect.DeepEqual(got, []string{"turn.end", "turn.start"}) {
		t.Fatalf("finish frames = %+v", emit.frames)
	}
	if end := emit.frames[0]; end.Data["requestId"] != "r1" || end.Data["reason"] != "completed" {
		t.Fatalf("turn.end data = %+v", end.Data)
	}
	if start := emit.frames[1]; start.Data["requestId"] != "r2" {
		t.Fatalf("turn.start data = %+v", start.Data)
	}
	for _, frame := range emit.frames {
		if frame.Kind == "send_result" {
			t.Fatalf("dispatched queued send re-emitted send_result: %+v", frame)
		}
	}

	emit.reset()
	engine.FinishTurn("completed", nil, "")
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r3" {
		t.Fatalf("active turn after second finish = %+v, want r3", turn)
	}
	engine.FinishTurn("completed", nil, "")
	if engine.HasActiveTurn() || engine.QueueLen() != 0 {
		t.Fatalf("engine not idle: active=%+v queue=%d", engine.ActiveTurn(), engine.QueueLen())
	}
}

func TestTurnEngineDispatchSkipsFailedQueuedStart(t *testing.T) {
	host := newRecordingTurnHost()
	engine, _ := newTurnEngineForTest(4, host)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "two"}, "followup")
	engine.HandleSend(adapterproto.Inbound{RequestID: "r3", Text: "three"}, "followup")
	host.beginFail["r2"] = true

	engine.FinishTurn("completed", nil, "")
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r3" {
		t.Fatalf("active turn = %+v, want r3 after r2 start failure", turn)
	}
	if len(host.beginCalls) != 3 || host.beginCalls[1].RequestID != "r2" || host.beginCalls[2].RequestID != "r3" {
		t.Fatalf("begin calls = %+v", host.beginCalls)
	}
	if engine.QueueLen() != 0 {
		t.Fatalf("queue len = %d, want 0", engine.QueueLen())
	}
}

func TestTurnEngineSteerAndIdleDegrade(t *testing.T) {
	host := newRecordingTurnHost()
	engine, emit := newTurnEngineForTest(2, host)

	// Idle steer degrades explicitly to a followup turn.
	engine.HandleSend(adapterproto.Inbound{RequestID: "idle-steer", Text: "hi", Mode: "steer"}, "steer")
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "idle-steer" {
		t.Fatalf("active turn = %+v, want idle-steer", turn)
	}
	if len(host.injected) != 0 {
		t.Fatalf("idle steer was injected: %v", host.injected)
	}
	if len(emit.frames) != 2 {
		t.Fatalf("idle steer frames = %+v", emit.frames)
	}
	result := emit.frames[0]
	if result.Kind != "send_result" || !result.OK || result.AppliedMode != "followup" ||
		!result.Degraded || result.DegradeReason != "agent-idle" {
		t.Fatalf("idle steer result = %+v", result)
	}
	if len(host.logs) != 1 || host.logs[0] != "idle steer %s applied as followup" {
		t.Fatalf("idle steer logs = %v", host.logs)
	}

	// Busy steer is injected and recorded on the active turn.
	emit.reset()
	host.steer["s1"] = SteerApplied
	engine.HandleSend(adapterproto.Inbound{RequestID: "s1", Text: "steer", Mode: "steer"}, "steer")
	if len(host.injected) != 1 || host.injected[0] != "s1" {
		t.Fatalf("injected = %v, want s1", host.injected)
	}
	turn := engine.ActiveTurn()
	if turn == nil || turn.SteerCount != 1 || !reflect.DeepEqual(turn.PendingSteers, []string{"s1"}) {
		t.Fatalf("turn after steer = %+v", turn)
	}
	if len(emit.frames) != 1 || emit.frames[0].Kind != "send_result" ||
		emit.frames[0].RequestID != "s1" || !emit.frames[0].OK || emit.frames[0].AppliedMode != "steer" {
		t.Fatalf("steer frames = %+v", emit.frames)
	}

	// A rejected steer stops without queueing or touching the active turn.
	emit.reset()
	host.steer["s2"] = SteerRejected
	engine.HandleSend(adapterproto.Inbound{RequestID: "s2", Text: "bad", Mode: "steer"}, "steer")
	if len(emit.frames) != 0 {
		t.Fatalf("rejected steer emitted frames: %+v", emit.frames)
	}
	if engine.QueueLen() != 0 || turn.SteerCount != 1 || len(turn.PendingSteers) != 1 {
		t.Fatalf("rejected steer changed state: queue=%d turn=%+v", engine.QueueLen(), turn)
	}

	// An unavailable injection falls through to the followup queue.
	emit.reset()
	host.steer["s3"] = SteerUnavailable
	engine.HandleSend(adapterproto.Inbound{RequestID: "s3", Text: "later", Mode: "steer"}, "steer")
	if engine.QueueLen() != 1 {
		t.Fatalf("queue len = %d, want 1", engine.QueueLen())
	}
	if len(emit.frames) != 1 || emit.frames[0].Kind != "send_result" ||
		emit.frames[0].RequestID != "s3" || emit.frames[0].AppliedMode != "followup" || emit.frames[0].Degraded {
		t.Fatalf("unavailable steer frames = %+v", emit.frames)
	}
	if turn.SteerCount != 1 || len(turn.PendingSteers) != 1 {
		t.Fatalf("unavailable steer recorded on turn: %+v", turn)
	}

	// Ending the turn reports steers, carries pending steers as orphan steers
	// and dispatches the queued followup first.
	emit.reset()
	engine.FinishTurn("completed", nil, "")
	end := emit.frames[0]
	if end.Event != "turn.end" || end.Data["steers"] != 1 {
		t.Fatalf("turn.end = %+v", end)
	}
	if !reflect.DeepEqual(eventNames(emit.frames), []string{"turn.end", "turn.start"}) {
		t.Fatalf("frames after steer finish = %+v", emit.frames)
	}
	if queued := engine.ActiveTurn(); queued == nil || queued.RequestID != "s3" {
		t.Fatalf("queued turn after finish = %+v, want s3", queued)
	}
	if engine.BeginImplicitTurn() {
		t.Fatalf("implicit turn started while queued turn is active")
	}

	// Starting the queued turn clears the orphan steers (a new explicit turn
	// supersedes the implicit fallback), so nothing starts implicitly after.
	emit.reset()
	engine.FinishTurn("completed", nil, "")
	if got := eventNames(emit.frames); !reflect.DeepEqual(got, []string{"turn.end"}) {
		t.Fatalf("queued turn finish frames = %v, want turn.end only", got)
	}
	if engine.BeginImplicitTurn() || engine.HasActiveTurn() {
		t.Fatalf("implicit turn started after queued turn cleared orphan steers")
	}
}

func TestTurnEngineConditionalCancel(t *testing.T) {
	host := newRecordingTurnHost()
	engine, emit := newTurnEngineForTest(2, host)

	// Cancel when idle: ok, cancelled=false, no turn events.
	engine.HandleCancel(adapterproto.Inbound{RequestID: "c0"})
	if len(emit.frames) != 1 || emit.frames[0].Kind != "cancel_result" ||
		!emit.frames[0].OK || emit.frames[0].Cancelled == nil || *emit.frames[0].Cancelled {
		t.Fatalf("idle cancel frames = %+v", emit.frames)
	}

	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "two"}, "followup")
	emit.reset()

	// Mismatched ExpectedTurnID is a no-op: no abandon, turn and queue stay.
	engine.HandleCancel(adapterproto.Inbound{RequestID: "c1", ExpectedTurnID: "other"})
	if len(emit.frames) != 1 || emit.frames[0].Kind != "cancel_result" ||
		!emit.frames[0].OK || emit.frames[0].Cancelled == nil || *emit.frames[0].Cancelled {
		t.Fatalf("mismatched expected cancel frames = %+v", emit.frames)
	}
	if len(host.abandoned) != 0 {
		t.Fatalf("mismatched cancel abandoned %v", host.abandoned)
	}
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r1" {
		t.Fatalf("mismatched cancel changed active turn: %+v", turn)
	}
	if engine.QueueLen() != 1 {
		t.Fatalf("mismatched cancel changed queue: %d", engine.QueueLen())
	}

	// Matching ExpectedTurnID cancels the active turn and dispatches the queue.
	emit.reset()
	engine.HandleCancel(adapterproto.Inbound{RequestID: "c2", ExpectedTurnID: "r1"})
	if len(emit.frames) != 3 {
		t.Fatalf("matching cancel frames = %+v", emit.frames)
	}
	if emit.frames[0].Kind != "cancel_result" || !emit.frames[0].OK ||
		emit.frames[0].Cancelled == nil || !*emit.frames[0].Cancelled {
		t.Fatalf("matching cancel result = %+v", emit.frames[0])
	}
	if !reflect.DeepEqual(host.abandoned, []string{"r1"}) {
		t.Fatalf("abandoned = %v, want r1", host.abandoned)
	}
	if emit.frames[1].Event != "turn.end" || emit.frames[1].Data["reason"] != "cancelled" ||
		emit.frames[1].Data["requestId"] != "r1" {
		t.Fatalf("cancel turn.end = %+v", emit.frames[1])
	}
	if emit.frames[2].Event != "turn.start" || emit.frames[2].Data["requestId"] != "r2" {
		t.Fatalf("cancel dispatch turn.start = %+v", emit.frames[2])
	}

	// Cancel without ExpectedTurnID cancels whatever is active.
	emit.reset()
	engine.HandleCancel(adapterproto.Inbound{RequestID: "c3"})
	if len(emit.frames) != 2 || emit.frames[0].Cancelled == nil || !*emit.frames[0].Cancelled ||
		emit.frames[1].Event != "turn.end" || emit.frames[1].Data["requestId"] != "r2" {
		t.Fatalf("unconditional cancel frames = %+v", emit.frames)
	}
	if !reflect.DeepEqual(host.abandoned, []string{"r1", "r2"}) {
		t.Fatalf("abandoned = %v", host.abandoned)
	}

	// ExpectedTurnID with no active turn is a no-op, not an error.
	emit.reset()
	engine.HandleCancel(adapterproto.Inbound{RequestID: "c4", ExpectedTurnID: "r2"})
	if len(emit.frames) != 1 || emit.frames[0].Cancelled == nil || *emit.frames[0].Cancelled {
		t.Fatalf("idle expected cancel frames = %+v", emit.frames)
	}
}

func TestTurnEngineUsageResetAndNoDoubleCount(t *testing.T) {
	host := newRecordingTurnHost()
	engine, emit := newTurnEngineForTest(2, host)

	engine.HandleSend(adapterproto.Inbound{RequestID: "u1", Text: "one"}, "followup")
	first := map[string]any{"input": int64(10), "output": int64(4)}
	engine.SetUsage(first)
	second := map[string]any{"input": int64(25), "output": int64(9)}
	// Assignment, not accumulation: a duplicate result replaces the value.
	engine.SetUsage(second)
	emit.reset()
	engine.FinishTurn("completed", nil, "fallback answer")

	if got := eventNames(emit.frames); !reflect.DeepEqual(got, []string{"text", "turn.end"}) {
		t.Fatalf("finish events = %v, want text then turn.end", got)
	}
	if emit.frames[0].Data["text"] != "fallback answer" {
		t.Fatalf("fallback text event = %+v", emit.frames[0])
	}
	usage, ok := emit.frames[1].Data["usage"].(map[string]any)
	if !ok || !reflect.DeepEqual(usage, second) {
		t.Fatalf("turn.end usage = %#v, want %#v (no double count)", emit.frames[1].Data["usage"], second)
	}

	// The next turn starts with no usage; finishing without a result usage must
	// omit the usage field entirely.
	emit.reset()
	engine.HandleSend(adapterproto.Inbound{RequestID: "u2", Text: "two"}, "followup")
	engine.MarkTextSeen()
	emit.reset()
	engine.FinishTurn("completed", map[string]any{"code": "X"}, "ignored fallback")
	if got := eventNames(emit.frames); !reflect.DeepEqual(got, []string{"error", "turn.end"}) {
		t.Fatalf("second finish events = %v, want error then turn.end", got)
	}
	if _, present := emit.frames[1].Data["usage"]; present {
		t.Fatalf("second turn unexpectedly carried usage: %+v", emit.frames[1].Data)
	}
	if _, present := emit.frames[1].Data["steers"]; present {
		t.Fatalf("second turn unexpectedly carried steers: %+v", emit.frames[1].Data)
	}
	if emit.frames[1].Data["requestId"] != "u2" || emit.frames[1].Data["reason"] != "completed" {
		t.Fatalf("second turn.end = %+v", emit.frames[1].Data)
	}
}

func TestTurnEngineIdleSteerRejectPolicy(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:             2,
		IdleSteerPolicy:        IdleSteerReject,
		IdleSteerRejectCode:    "UNSUPPORTED_MODE",
		IdleSteerRejectMessage: "turn/steer requires an active turn; send mode=followup to start one",
		Emitter:                emit,
	})
	engine.SetHost(host)

	engine.HandleSend(adapterproto.Inbound{RequestID: "s1", Text: "idle", Mode: "steer"}, "steer")
	if engine.HasActiveTurn() || engine.QueueLen() != 0 {
		t.Fatalf("idle rejected steer changed state: active=%v queue=%d", engine.HasActiveTurn(), engine.QueueLen())
	}
	if len(host.beginCalls) != 0 || len(host.injected) != 0 {
		t.Fatalf("idle rejected steer reached host: begin=%v injected=%v", host.beginCalls, host.injected)
	}
	if len(host.logs) != 0 {
		t.Fatalf("idle rejected steer logged degradation: %v", host.logs)
	}
	if len(emit.frames) != 1 {
		t.Fatalf("idle rejected steer frames = %+v, want one send_result", emit.frames)
	}
	frame := emit.frames[0]
	if frame.Kind != "send_result" || frame.RequestID != "s1" || frame.OK ||
		frame.ErrCode != "UNSUPPORTED_MODE" ||
		frame.ErrMsg != "turn/steer requires an active turn; send mode=followup to start one" {
		t.Fatalf("idle rejected steer frame = %+v", frame)
	}

	// A followup still starts normally under the reject policy.
	emit.reset()
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "start"}, "followup")
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r1" {
		t.Fatalf("active turn = %+v, want r1", turn)
	}
	if len(host.beginCalls) != 1 || host.beginCalls[0].RequestID != "r1" {
		t.Fatalf("begin calls = %+v, want r1", host.beginCalls)
	}
}

func TestTurnEngineDeferredTurnStartAndSteer(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:             2,
		DeferTurnStart:         true,
		IdleSteerPolicy:        IdleSteerReject,
		IdleSteerRejectCode:    "UNSUPPORTED_MODE",
		IdleSteerRejectMessage: "turn/steer requires an active turn; send mode=followup to start one",
		Emitter:                emit,
	})
	engine.SetHost(host)

	// A direct followup records the active turn without emitting frames.
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	turn := engine.ActiveTurn()
	if turn == nil || turn.RequestID != "r1" || turn.AppliedAs != "followup" || turn.StartReported {
		t.Fatalf("deferred active turn = %+v, want unacknowledged followup r1", turn)
	}
	if len(emit.frames) != 0 {
		t.Fatalf("deferred turn start emitted frames: %+v", emit.frames)
	}

	// A deferred steer emits nothing and is not recorded on the turn.
	host.steer["s1"] = SteerDeferred
	engine.HandleSend(adapterproto.Inbound{RequestID: "s1", Text: "steer", Mode: "steer"}, "steer")
	if len(host.injected) != 1 || host.injected[0] != "s1" {
		t.Fatalf("injected = %v, want s1", host.injected)
	}
	if len(emit.frames) != 0 || turn.SteerCount != 0 || len(turn.PendingSteers) != 0 {
		t.Fatalf("deferred steer emitted/recorded: frames=%+v turn=%+v", emit.frames, turn)
	}

	// A queued followup is acknowledged when queued and not begun yet.
	engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "two"}, "followup")
	if len(emit.frames) != 1 || emit.frames[0].Kind != "send_result" ||
		emit.frames[0].RequestID != "r2" || !emit.frames[0].OK || emit.frames[0].AppliedMode != "followup" {
		t.Fatalf("queued frames = %+v, want ok followup for r2", emit.frames)
	}
	if engine.QueueLen() != 1 || len(host.beginCalls) != 1 {
		t.Fatalf("queue/begin after queued send = %d/%v", engine.QueueLen(), host.beginCalls)
	}

	// AckTurnStart emits the ok send_result once.
	emit.reset()
	engine.AckTurnStart("r1")
	if len(emit.frames) != 1 || emit.frames[0].Kind != "send_result" ||
		emit.frames[0].RequestID != "r1" || !emit.frames[0].OK || emit.frames[0].AppliedMode != "followup" {
		t.Fatalf("ack frames = %+v, want ok followup for r1", emit.frames)
	}
	engine.AckTurnStart("r1")
	if len(emit.frames) != 1 || !turn.StartReported {
		t.Fatalf("second ack changed frames/state: frames=%+v startReported=%v", emit.frames, turn.StartReported)
	}

	// FinishTurnData emits the adapter payload verbatim and dispatches r2
	// without re-emitting its queued send_result or a turn.start frame.
	emit.reset()
	custom := map[string]any{"turnId": "vendor-1", "reason": "completed"}
	engine.FinishTurnData(custom)
	if len(emit.frames) != 1 || emit.frames[0].Kind != "event" ||
		emit.frames[0].Event != "turn.end" || !reflect.DeepEqual(emit.frames[0].Data, custom) {
		t.Fatalf("deferred finish frames = %+v", emit.frames)
	}
	next := engine.ActiveTurn()
	if next == nil || next.RequestID != "r2" || !next.StartReported || engine.QueueLen() != 0 {
		t.Fatalf("dispatched turn = %+v queue=%d", next, engine.QueueLen())
	}
	if len(host.beginCalls) != 2 || host.beginCalls[1].RequestID != "r2" {
		t.Fatalf("begin calls = %+v, want r2 dispatched", host.beginCalls)
	}
	emit.reset()
	engine.AckTurnStart("r2")
	if len(emit.frames) != 0 {
		t.Fatalf("queued turn ack emitted duplicate send_result: %+v", emit.frames)
	}

	// FailTurnStart emits the failure and clears the active turn.
	emit.reset()
	engine.FailTurnStart("r2", "TURN_START_FAILED", "boom")
	if len(emit.frames) != 1 || emit.frames[0].Kind != "send_result" ||
		emit.frames[0].RequestID != "r2" || emit.frames[0].OK ||
		emit.frames[0].ErrCode != "TURN_START_FAILED" || emit.frames[0].ErrMsg != "boom" {
		t.Fatalf("fail start frames = %+v", emit.frames)
	}
	if engine.HasActiveTurn() {
		t.Fatalf("active turn after fail start = %+v, want none", engine.ActiveTurn())
	}

	// StopDispatching suppresses dispatching the queued follower.
	engine.HandleSend(adapterproto.Inbound{RequestID: "r3", Text: "three"}, "followup")
	emit.reset()
	engine.HandleSend(adapterproto.Inbound{RequestID: "r4", Text: "four"}, "followup")
	emit.reset()
	engine.StopDispatching()
	engine.FinishTurnData(map[string]any{"turnId": "vendor-3", "reason": "interrupted"})
	if engine.HasActiveTurn() || engine.QueueLen() != 1 {
		t.Fatalf("after stopped dispatch: active=%+v queue=%d", engine.ActiveTurn(), engine.QueueLen())
	}
	if len(host.beginCalls) != 3 || host.beginCalls[2].RequestID != "r3" {
		t.Fatalf("begin calls = %+v, want r3 only", host.beginCalls)
	}
	if got := eventNames(emit.frames); !reflect.DeepEqual(got, []string{"turn.end"}) {
		t.Fatalf("stopped finish frames = %+v, want turn.end only", got)
	}
}

func TestTurnEngineDeferredIdleSteerAckKeepsDegrade(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:     2,
		DeferTurnStart: true,
		Emitter:        emit,
	})
	engine.SetHost(host)

	engine.HandleSend(adapterproto.Inbound{RequestID: "s1", Text: "idle steer", Mode: "steer"}, "steer")
	turn := engine.ActiveTurn()
	if turn == nil || turn.RequestID != "s1" || turn.AppliedAs != "followup" || !turn.Degraded || turn.StartReported {
		t.Fatalf("deferred idle steer turn = %+v, want degraded unacknowledged followup", turn)
	}
	if len(emit.frames) != 0 {
		t.Fatalf("deferred idle steer emitted frames before ack: %+v", emit.frames)
	}
	engine.AckTurnStart("s1")
	if len(emit.frames) != 1 {
		t.Fatalf("ack frames = %+v, want one send_result", emit.frames)
	}
	frame := emit.frames[0]
	if frame.Kind != "send_result" || frame.RequestID != "s1" || !frame.OK ||
		frame.AppliedMode != "followup" || !frame.Degraded || frame.DegradeReason != "agent-idle" {
		t.Fatalf("degraded ack frame = %+v", frame)
	}
}

func TestTurnEngineQueuedIdleSteerKeepsDegrade(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:     2,
		DeferTurnStart: true,
		Emitter:        emit,
	})
	engine.SetHost(host)

	// Establish an idle engine with a still-queued followup (dispatch stopped,
	// as during shutdown) so the idle steer takes the queue path.
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	engine.HandleSend(adapterproto.Inbound{RequestID: "r2", Text: "two"}, "followup")
	engine.StopDispatching()
	engine.FinishTurnData(map[string]any{"reason": "completed"})
	if engine.HasActiveTurn() || engine.QueueLen() != 1 {
		t.Fatalf("setup state active=%+v queue=%d", engine.ActiveTurn(), engine.QueueLen())
	}

	emit.reset()
	engine.HandleSend(adapterproto.Inbound{RequestID: "s1", Text: "idle steer", Mode: "steer"}, "steer")
	if engine.QueueLen() != 2 {
		t.Fatalf("queue len = %d, want 2", engine.QueueLen())
	}
	if len(emit.frames) != 1 {
		t.Fatalf("queued idle steer frames = %+v, want one send_result", emit.frames)
	}
	frame := emit.frames[0]
	if frame.Kind != "send_result" || frame.RequestID != "s1" || !frame.OK ||
		frame.AppliedMode != "followup" || !frame.Degraded || frame.DegradeReason != "agent-idle" {
		t.Fatalf("queued idle steer frame = %+v", frame)
	}
	if len(host.beginCalls) != 1 || host.beginCalls[0].RequestID != "r1" {
		t.Fatalf("begin calls = %+v, want only r1", host.beginCalls)
	}
}

func TestTurnEngineStopTurnTimer(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:  2,
		TurnTimeout: 20 * time.Millisecond,
		Emitter:     emit,
	})
	engine.SetHost(host)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	if engine.TimeoutChan() == nil {
		t.Fatalf("active turn has no timeout channel")
	}
	engine.StopTurnTimer()
	if engine.TimeoutChan() != nil {
		t.Fatalf("stopped turn timer still exposes a channel")
	}
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r1" {
		t.Fatalf("StopTurnTimer ended the active turn: %+v", turn)
	}
	time.Sleep(40 * time.Millisecond)
	if len(emit.frames) != 2 {
		t.Fatalf("stopped timeout timer emitted frames: %+v", emit.frames)
	}
}

func TestTurnEngineResetTurnTimerReplacesDeadline(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:  2,
		TurnTimeout: 300 * time.Millisecond,
		Emitter:     emit,
	})
	engine.SetHost(host)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")

	// Let part of the original budget elapse, then reset the idle timer.
	time.Sleep(180 * time.Millisecond)
	engine.ResetTurnTimer()
	if engine.TimeoutChan() == nil {
		t.Fatalf("ResetTurnTimer left no timeout channel")
	}
	// Past the original deadline but still inside the reset budget, neither the
	// old timer nor the new one may have fired.
	time.Sleep(150 * time.Millisecond)
	select {
	case <-engine.TimeoutChan():
		t.Fatalf("timeout fired before the reset deadline")
	default:
	}
	select {
	case <-engine.TimeoutChan():
	case <-time.After(2 * time.Second):
		t.Fatalf("reset timeout did not fire")
	}
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r1" {
		t.Fatalf("ResetTurnTimer changed the active turn: %+v", turn)
	}
	engine.FinishTurn("timeout", nil, "")
}

func TestTurnEngineRequireStartedTurnForSteer(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:                 2,
		DeferTurnStart:             true,
		RequireStartedTurnForSteer: true,
		Emitter:                    emit,
	})
	engine.SetHost(host)

	// While the deferred start is unacknowledged, a steer is not injected: it
	// degrades to a queued followup and is acknowledged as agent-idle.
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	turn := engine.ActiveTurn()
	if turn == nil || turn.Started || len(emit.frames) != 0 {
		t.Fatalf("deferred turn = %+v frames=%+v, want unstarted with no frames", turn, emit.frames)
	}
	host.steer["s1"] = SteerApplied
	engine.HandleSend(adapterproto.Inbound{RequestID: "s1", Text: "early steer", Mode: "steer"}, "steer")
	if len(host.injected) != 0 {
		t.Fatalf("steer injected before turn start: %v", host.injected)
	}
	if engine.QueueLen() != 1 {
		t.Fatalf("queue len = %d, want 1", engine.QueueLen())
	}
	if len(emit.frames) != 1 {
		t.Fatalf("early steer frames = %+v, want one send_result", emit.frames)
	}
	if frame := emit.frames[0]; frame.Kind != "send_result" || frame.RequestID != "s1" || !frame.OK ||
		frame.AppliedMode != "followup" || !frame.Degraded || frame.DegradeReason != "agent-idle" {
		t.Fatalf("early steer frame = %+v", frame)
	}

	// After the acknowledgement a steer is injected normally.
	emit.reset()
	engine.AckTurnStart("r1")
	if !turn.Started || len(emit.frames) != 1 || emit.frames[0].RequestID != "r1" || !emit.frames[0].OK {
		t.Fatalf("ack state turn=%+v frames=%+v", turn, emit.frames)
	}
	emit.reset()
	host.steer["s2"] = SteerDeferred
	engine.HandleSend(adapterproto.Inbound{RequestID: "s2", Text: "late steer", Mode: "steer"}, "steer")
	if len(host.injected) != 1 || host.injected[0] != "s2" {
		t.Fatalf("injected = %v, want s2", host.injected)
	}
	if len(emit.frames) != 0 || engine.QueueLen() != 1 {
		t.Fatalf("deferred steer frames=%+v queue=%d, want none/1", emit.frames, engine.QueueLen())
	}

	// Finishing dispatches the queued degraded followup, still unstarted until
	// its own acknowledgement.
	emit.reset()
	engine.FinishTurnData(map[string]any{"reason": "end_turn", "requestId": "r1"})
	next := engine.ActiveTurn()
	if next == nil || next.RequestID != "s1" || next.Started || !next.Degraded || !next.StartReported {
		t.Fatalf("dispatched turn = %+v, want unstarted degraded s1", next)
	}
}

func TestTurnEngineAckTurnStartAfterFinish(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:     2,
		DeferTurnStart: true,
		Emitter:        emit,
	})
	engine.SetHost(host)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	engine.FinishTurnData(map[string]any{"turnId": "vendor-1", "reason": "completed"})
	emit.reset()
	engine.AckTurnStart("r1")
	if len(emit.frames) != 1 || emit.frames[0].Kind != "send_result" ||
		emit.frames[0].RequestID != "r1" || !emit.frames[0].OK || emit.frames[0].AppliedMode != "followup" {
		t.Fatalf("late ack frames = %+v, want one ok followup for r1", emit.frames)
	}
	engine.AckTurnStart("r1")
	if len(emit.frames) != 1 {
		t.Fatalf("second late ack emitted duplicate: %+v", emit.frames)
	}
}

func TestTurnEngineCustomCancelHandler(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	var handled []adapterproto.Inbound
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit: 2,
		CancelHandler: func(cmd adapterproto.Inbound) {
			handled = append(handled, cmd)
			emit.CancelResult(cmd.RequestID, true, false, "", "")
		},
		Emitter: emit,
	})
	engine.SetHost(host)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "one"}, "followup")
	emit.reset()

	engine.HandleCancel(adapterproto.Inbound{RequestID: "c1", ExpectedTurnID: "other"})
	if len(handled) != 1 || handled[0].RequestID != "c1" || handled[0].ExpectedTurnID != "other" {
		t.Fatalf("handled cancels = %+v", handled)
	}
	if len(emit.frames) != 1 || emit.frames[0].Kind != "cancel_result" ||
		emit.frames[0].RequestID != "c1" || emit.frames[0].Cancelled == nil || *emit.frames[0].Cancelled {
		t.Fatalf("custom cancel frames = %+v", emit.frames)
	}
	if len(host.abandoned) != 0 {
		t.Fatalf("custom cancel abandoned turn: %v", host.abandoned)
	}
	if turn := engine.ActiveTurn(); turn == nil || turn.RequestID != "r1" {
		t.Fatalf("custom cancel changed active turn: %+v", turn)
	}
}

func TestTurnEngineOrphanSteerCapAndTimeout(t *testing.T) {
	host := newRecordingTurnHost()
	emit := &recordingTurnEmitter{}
	engine := NewTurnEngine(TurnEngineConfig{
		QueueLimit:      8,
		TurnTimeout:     20 * time.Millisecond,
		MaxOrphanSteers: 2,
		Emitter:         emit,
	})
	engine.SetHost(host)

	if engine.TimeoutChan() != nil {
		t.Fatalf("idle engine has a timeout channel")
	}
	engine.HandleSend(adapterproto.Inbound{RequestID: "t1", Text: "one"}, "followup")
	turn := engine.ActiveTurn()
	if turn == nil {
		t.Fatalf("no active turn")
	}
	// Inject three steers (bypassing the busy decision) to exercise the cap.
	for _, id := range []string{"s1", "s2", "s3"} {
		turn.PendingSteers = append(turn.PendingSteers, id)
		turn.SteerCount++
	}
	engine.FinishTurn("completed", nil, "")
	// Only the newest two orphan steers survive.
	if !engine.BeginImplicitTurn() {
		t.Fatalf("BeginImplicitTurn returned false")
	}
	if got := engine.ActiveTurn(); got == nil || got.RequestID != "s2" || !got.Implicit {
		t.Fatalf("first implicit turn = %+v, want s2", got)
	}

	ch := engine.TimeoutChan()
	if ch == nil {
		t.Fatalf("active turn has no timeout channel")
	}
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("turn timeout did not fire")
	}
	engine.FinishTurn("timeout", map[string]any{"code": "TURN_TIMEOUT"}, "")
	if engine.TimeoutChan() != nil {
		t.Fatalf("finished turn still exposes a timeout channel")
	}
	// The orphan cap bounded the implicit turns to s2 then s3.
	if !engine.BeginImplicitTurn() {
		t.Fatalf("second implicit turn missing")
	}
	if got := engine.ActiveTurn(); got == nil || got.RequestID != "s3" {
		t.Fatalf("second implicit turn = %+v, want s3", got)
	}
	if engine.BeginImplicitTurn() {
		t.Fatalf("implicit turn started without orphan steers")
	}
}
