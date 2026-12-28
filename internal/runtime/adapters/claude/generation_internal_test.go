package claude

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapters/adapterutil"
)

// TestHandleClaudeLineDropsStaleGeneration verifies stream-json lines from a
// dropped process generation have no side effects: no session overwrite, no
// assistant text, no result/turn completion and no emitted frames. Lines from
// the current generation are still accepted.
func TestHandleClaudeLineDropsStaleGeneration(t *testing.T) {
	var out bytes.Buffer
	a := &Adapter{
		sessionID: "sess-current",
		emit:      adapterutil.NewEmitter(&out),
		errWriter: io.Discard,
		proc:      &procHandle{gen: 2},
		turn:      &turnState{requestID: "t2"},
	}
	stale := []string{
		`{"type":"system","subtype":"init","session_id":"stale-session"}`,
		`{"type":"assistant","session_id":"stale-session","message":{"content":[{"type":"text","text":"stale-assistant"}]}}`,
		`{"type":"result","subtype":"success","result":"stale-result","terminal_reason":"completed"}`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["stale error"]}`,
	}
	for _, line := range stale {
		a.handleClaudeLine(context.Background(), claudeLine{gen: 1, data: []byte(line)})
	}
	if a.sessionID != "sess-current" {
		t.Fatalf("stale init changed session = %q, want sess-current", a.sessionID)
	}
	if a.turn == nil || a.turn.requestID != "t2" || a.turn.textSeen {
		t.Fatalf("stale line changed turn state: %+v", a.turn)
	}
	if a.sawRuntime {
		t.Fatalf("stale line set sawRuntime")
	}
	if out.Len() != 0 {
		t.Fatalf("stale generation emitted output: %s", out.String())
	}

	// With no current process every line is stale, even the latest gen number.
	a.proc = nil
	a.handleClaudeLine(context.Background(), claudeLine{gen: 2, data: []byte(stale[0])})
	if a.sessionID != "sess-current" || a.sawRuntime || out.Len() != 0 {
		t.Fatalf("line without current process had side effects")
	}

	// Current generation is accepted as before.
	a.proc = &procHandle{gen: 2}
	a.handleClaudeLine(context.Background(), claudeLine{gen: 2, data: []byte(stale[0])})
	if a.sessionID != "stale-session" || !a.sawRuntime {
		t.Fatalf("current generation init dropped: session=%q sawRuntime=%v", a.sessionID, a.sawRuntime)
	}
	// A current-generation result still finishes the active turn.
	out.Reset()
	a.turn = &turnState{requestID: "t2"}
	a.handleClaudeLine(context.Background(), claudeLine{gen: 2, data: []byte(stale[2])})
	if a.turn != nil {
		t.Fatalf("current generation result did not finish turn")
	}
	if !strings.Contains(out.String(), "turn.end") {
		t.Fatalf("current generation result emitted no turn.end: %q", out.String())
	}
}

// TestDrainStartupLinesFiltersGenerations verifies startup result inspection
// only reads lines from the exiting process generation.
func TestDrainStartupLinesFiltersGenerations(t *testing.T) {
	a := &Adapter{claudeLines: make(chan claudeLine, 4)}
	a.claudeLines <- claudeLine{gen: 1, data: []byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["old error"]}`)}
	a.claudeLines <- claudeLine{gen: 2, data: []byte(`{"type":"result","subtype":"success","result":"ok"}`)}
	if got := a.drainStartupLines(2); got != "" {
		t.Fatalf("drainStartupLines(2) = %q, stale generation leaked", got)
	}
	a.claudeLines <- claudeLine{gen: 2, data: []byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["new error"]}`)}
	if got := a.drainStartupLines(2); got != "new error" {
		t.Fatalf("drainStartupLines(2) = %q, want new error", got)
	}
}
