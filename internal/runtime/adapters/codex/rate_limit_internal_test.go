package codex

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapters/adapterutil"
)

func codexErrorNotification(willRetry bool, message, info string) json.RawMessage {
	if info == "" {
		info = `{"streamDisconnected":{}}`
	}
	params, _ := json.Marshal(map[string]any{
		"threadId":  "thread-1",
		"turnId":    "turn-1",
		"willRetry": willRetry,
		"error": map[string]any{
			"message":        message,
			"codexErrorInfo": json.RawMessage(info),
		},
	})
	return params
}

// TestCodexRateLimitErrorIsTerminalEvenWhenWillRetry pins the #50 R2b rule:
// when Codex classifies an `error` notification as RATE_LIMITED, it must surface
// as a terminal error event (code RATE_LIMITED, willRetry:false) even though
// app-server sent willRetry:true, so the platform does not auto-retry it and
// the supervisor/agent_retry path cannot silently swallow it.
func TestCodexRateLimitErrorIsTerminalEvenWhenWillRetry(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{"rate_limit_error", "rate_limit_error: too many requests"},
		{"concurrency limit", "concurrency limit reached for this account"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
			a.onNotification(&rpcMessage{Method: "error", Params: codexErrorNotification(true, tc.message, "")})

			frames := decodeEmittedFrames(t, &buf)
			var errFrame *emittedFrame
			for i := range frames {
				if frames[i].Type == "event" && frames[i].Event == "error" {
					errFrame = &frames[i]
				}
				if frames[i].Type == "event" && frames[i].Event == "status" {
					if phase, _ := frames[i].Data["phase"].(string); phase == "agent_retry" {
						t.Fatalf("rate-limit error was swallowed into agent_retry: %v", frames[i].Data)
					}
				}
			}
			if errFrame == nil {
				t.Fatalf("rate-limit error with willRetry:true emitted no error event; frames=%+v", frames)
			}
			if code, _ := errFrame.Data["code"].(string); code != adapterutil.CodeRateLimited {
				t.Fatalf("code = %q, want %q (%v)", code, adapterutil.CodeRateLimited, errFrame.Data)
			}
			if willRetry, ok := errFrame.Data["willRetry"].(bool); !ok || willRetry {
				t.Fatalf("willRetry = %v, want false (%v)", errFrame.Data["willRetry"], errFrame.Data)
			}
			if msg, _ := errFrame.Data["message"].(string); !strings.Contains(msg, tc.message) {
				t.Fatalf("message = %q, want to contain %q", msg, tc.message)
			}
		})
	}
}

func TestCodexRateLimitErrorTerminalWhenWillRetryFalse(t *testing.T) {
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
	a.onNotification(&rpcMessage{Method: "error", Params: codexErrorNotification(false, "rate_limit_error: slow down", "")})

	frames := decodeEmittedFrames(t, &buf)
	if len(frames) != 1 || frames[0].Type != "event" || frames[0].Event != "error" {
		t.Fatalf("frames = %+v, want single error event", frames)
	}
	if code, _ := frames[0].Data["code"].(string); code != adapterutil.CodeRateLimited {
		t.Fatalf("code = %q, want %q", code, adapterutil.CodeRateLimited)
	}
}

// TestCodexTransientWillRetryStillAgentRetryStatus pins that a normal
// willRetry:true transient error keeps its non-terminal agent_retry progress
// signal (no behavior change for non-rate-limit errors).
func TestCodexTransientWillRetryStillAgentRetryStatus(t *testing.T) {
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf)}
	a.onNotification(&rpcMessage{Method: "error", Params: codexErrorNotification(true, "transient stream error", `{"streamDisconnected":{}}`)})

	frames := decodeEmittedFrames(t, &buf)
	if len(frames) != 1 || frames[0].Type != "event" || frames[0].Event != "status" {
		t.Fatalf("transient willRetry frames = %+v, want single status event", frames)
	}
	if phase, _ := frames[0].Data["phase"].(string); phase != "agent_retry" {
		t.Fatalf("phase = %q, want agent_retry", phase)
	}
	if code, _ := frames[0].Data["code"].(string); code != "streamDisconnected" {
		t.Fatalf("code = %q, want streamDisconnected", code)
	}
}
