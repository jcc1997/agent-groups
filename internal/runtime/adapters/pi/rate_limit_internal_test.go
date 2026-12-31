package pi

import (
	"bytes"
	"encoding/json"
	"testing"

	"agent-groups/internal/runtime/adapters/adapterutil"
)

type piEmittedFrame struct {
	Type  string         `json:"type"`
	Event string         `json:"event"`
	Data  map[string]any `json:"data"`
}

func decodePiEmittedFrames(t *testing.T, buf *bytes.Buffer) []piEmittedFrame {
	t.Helper()
	var out []piEmittedFrame
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for dec.More() {
		var f piEmittedFrame
		if err := dec.Decode(&f); err != nil {
			t.Fatalf("decode emitted frame: %v (%s)", err, buf.String())
		}
		out = append(out, f)
	}
	return out
}

// TestPiRateLimitErrorRecordNormalizesToRateLimited pins that pi `error`
// records carrying a rate-limit/concurrency/usage marker normalize to
// RATE_LIMITED, while other runtime errors keep RUNTIME_ERROR.
func TestPiRateLimitErrorRecordNormalizesToRateLimited(t *testing.T) {
	rateLimited := []string{
		"rate_limit_error: too many requests",
		"concurrency limit reached for this account",
		"usage limit exceeded; try again later",
	}
	for _, msg := range rateLimited {
		t.Run(msg, func(t *testing.T) {
			var buf bytes.Buffer
			a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
			a.handleRecord(&rpcRecord{Type: "error", Error: msg})

			frames := decodePiEmittedFrames(t, &buf)
			if len(frames) != 1 || frames[0].Type != "event" || frames[0].Event != "error" {
				t.Fatalf("frames = %+v, want single error event", frames)
			}
			if code, _ := frames[0].Data["code"].(string); code != adapterutil.CodeRateLimited {
				t.Fatalf("code = %q, want %q (%v)", code, adapterutil.CodeRateLimited, frames[0].Data)
			}
		})
	}

	// Non-rate-limit runtime errors keep RUNTIME_ERROR.
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
	a.handleRecord(&rpcRecord{Type: "error", Error: "unexpected provider crash"})
	frames := decodePiEmittedFrames(t, &buf)
	if len(frames) != 1 || frames[0].Event != "error" {
		t.Fatalf("non-rate-limit frames = %+v, want single error event", frames)
	}
	if code, _ := frames[0].Data["code"].(string); code != "RUNTIME_ERROR" {
		t.Fatalf("non-rate-limit code = %q, want RUNTIME_ERROR", code)
	}
}
