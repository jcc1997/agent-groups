package adapterutil

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapterproto"
)

func TestEmitterBoundsLargeEventFields(t *testing.T) {
	var buf bytes.Buffer
	em := NewEmitter(&buf)

	bigText := strings.Repeat("a", adapterproto.MaxEventTextBytes+1024)
	original := map[string]any{"text": bigText, "turnId": "t1"}
	em.Event("text", original)
	em.Event("error", map[string]any{"code": "RUNTIME_ERROR", "message": strings.Repeat("m", adapterproto.MaxEventMessageBytes+100)})
	em.Event("text", map[string]any{"text": "small", "turnId": "t2"})

	scanner := bufio.NewScanner(&buf)
	scanner.Buffer(make([]byte, 64*1024), adapterproto.MaxLineBytes)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan emitted frames: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("emitted %d frames, want 3", len(lines))
	}
	if len(lines[0]) >= adapterproto.MaxLineBytes {
		t.Fatalf("bounded text frame is %d bytes, still above protocol limit %d", len(lines[0]), adapterproto.MaxLineBytes)
	}

	var first EventFrame
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("decode first frame: %v", err)
	}
	text, _ := first.Data["text"].(string)
	if len(text) > adapterproto.MaxEventTextBytes || !strings.HasSuffix(text, "...") {
		t.Fatalf("large text not truncated to limit: len=%d suffix=%q", len(text), text[len(text)-3:])
	}
	if first.Data["turnId"] != "t1" {
		t.Fatalf("event shape changed: %#v", first.Data)
	}
	if len(original["text"].(string)) != len(bigText) {
		t.Fatalf("Emitter.Event mutated the caller's data map")
	}

	var second EventFrame
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatalf("decode second frame: %v", err)
	}
	msg, _ := second.Data["message"].(string)
	if len(msg) > adapterproto.MaxEventMessageBytes {
		t.Fatalf("large error message not bounded: len=%d", len(msg))
	}
	if second.Data["code"] != "RUNTIME_ERROR" {
		t.Fatalf("error event shape changed: %#v", second.Data)
	}

	var third EventFrame
	if err := json.Unmarshal([]byte(lines[2]), &third); err != nil {
		t.Fatalf("decode third frame: %v", err)
	}
	if third.Data["text"] != "small" || third.Data["turnId"] != "t2" {
		t.Fatalf("normal event changed: %#v", third.Data)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestStreamInputWithErrorReportsReadError(t *testing.T) {
	commands, errs := StreamInputWithError(failingReader{err: errors.New("stdin boom")})
	for range commands {
	}
	err := <-errs
	if err == nil || !strings.Contains(err.Error(), "stdin boom") {
		t.Fatalf("StreamInputWithError error = %v, want stdin boom", err)
	}
}

func TestStreamInputWithErrorCleanEOF(t *testing.T) {
	in := `{"type":"send","requestId":"r1","text":"hi"}` + "\n"
	commands, errs := StreamInputWithError(strings.NewReader(in))
	var got []adapterproto.Inbound
	for command := range commands {
		got = append(got, command)
	}
	if err := <-errs; err != nil {
		t.Fatalf("clean EOF reported error: %v", err)
	}
	if len(got) != 1 || got[0].RequestID != "r1" || got[0].Text != "hi" {
		t.Fatalf("commands = %+v", got)
	}
}

func TestLineReadErrorNamesLimit(t *testing.T) {
	err := LineReadError("codex stdout", adapterproto.MaxNativeLineBytes, bufio.ErrTooLong)
	if !errors.Is(err, adapterproto.ErrLineTooLong) {
		t.Fatalf("LineReadError(too long) = %v, want ErrLineTooLong", err)
	}
	if !strings.Contains(err.Error(), "codex stdout") || !strings.Contains(err.Error(), "33554432") {
		t.Fatalf("LineReadError message lacks source/limit: %v", err)
	}
}
