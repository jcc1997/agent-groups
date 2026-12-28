package runtime

// Usage contract for the DSH plugin→hub path (RT-03): the host plugin reports
// per-turn usage in its turn.finished event data, and the Go socket frame
// parser + supervisor must surface it as runtime.Event.Usage. A turn without
// usage leaves Event.Usage nil.

import (
	"reflect"
	"strings"
	"testing"
)

func TestDSHFrameTurnFinishedCarriesUsage(t *testing.T) {
	s, m := newStaleConnTestSupervisor(t, "ag-dsh-usage")
	c, _ := newPipeDSHConn(t)
	if drop := s.handleDSHFrame(c, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-usage"}); drop {
		t.Fatalf("ready frame was dropped")
	}
	drainManagerEvents(m)

	line := `{"type":"event","event":"turn.finished","data":{"turn":3,"reason":"completed","durationMs":50,"usage":{"input":150,"output":27,"reasoning":5,"cache":{"read":13,"write":3}}}}`
	frame, err := newDSHReader(strings.NewReader(line + "\n")).next()
	if err != nil {
		t.Fatalf("decode turn.finished frame: %v", err)
	}
	if drop := s.handleDSHFrame(c, frame); drop {
		t.Fatalf("turn.finished frame was dropped")
	}
	var finished *Event
	for _, ev := range drainManagerEvents(m) {
		if ev.Type == EventTurnFinished {
			e := ev
			finished = &e
		}
	}
	if finished == nil {
		t.Fatalf("turn.finished frame did not emit EventTurnFinished")
	}
	if finished.Status != "completed" {
		t.Fatalf("turn.finished status = %q, want completed", finished.Status)
	}
	want := map[string]any{
		"input": 150.0, "output": 27.0, "reasoning": 5.0,
		"cache": map[string]any{"read": 13.0, "write": 3.0},
	}
	if !reflect.DeepEqual(finished.Usage, want) {
		t.Fatalf("turn.finished usage = %#v, want %#v", finished.Usage, want)
	}

	// A frame for a turn that reported no usage leaves Usage nil.
	line2 := `{"type":"event","event":"turn.finished","data":{"turn":4,"reason":"completed","durationMs":10}}`
	frame2, err := newDSHReader(strings.NewReader(line2 + "\n")).next()
	if err != nil {
		t.Fatalf("decode turn.finished frame without usage: %v", err)
	}
	if drop := s.handleDSHFrame(c, frame2); drop {
		t.Fatalf("turn.finished frame without usage was dropped")
	}
	var noUsage *Event
	for _, ev := range drainManagerEvents(m) {
		if ev.Type == EventTurnFinished {
			e := ev
			noUsage = &e
		}
	}
	if noUsage == nil {
		t.Fatalf("turn.finished frame without usage did not emit EventTurnFinished")
	}
	if noUsage.Usage != nil {
		t.Fatalf("turn.finished without usage = %#v, want nil", noUsage.Usage)
	}
}
