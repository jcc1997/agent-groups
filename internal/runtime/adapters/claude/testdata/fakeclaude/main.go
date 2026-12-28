// Command fakeclaude is a test double for the Claude Code CLI in stream-json
// print mode. It implements the subset the adapter needs: system/init,
// assistant text, result events, mid-turn user message injection and EOF
// driven shutdown.
//
// Env knobs:
//
//	FAKE_CLAUDE_TURN_MS=<n>       keep a turn open <=n ms (collecting steers)
//	FAKE_CLAUDE_TURN_FILE=<path>  per-turn hold ms, re-read on every turn
//	                              (overrides FAKE_CLAUDE_TURN_MS while readable)
//	FAKE_CLAUDE_RESUME_FAIL=1     --resume fails with "No conversation found"
//	FAKE_CLAUDE_RESUME_FAIL_DELAY_MS=<n>
//	                              wait n ms before emitting that failure and exiting
//	                              (reproduces a failure discovered after the
//	                              adapter's resume startup grace)
//	FAKE_CLAUDE_RECORD=<path>     append received message texts
//	FAKE_CLAUDE_DUMP_ENV=<path>   write selected child env vars as JSON (test evidence)
//	FAKE_CLAUDE_USAGE=<json>      include this usage object on every result event
//	FAKE_CLAUDE_USAGE_TURNS=<json> JSON array; turn N uses element N-1 (overrides
//	                              FAKE_CLAUDE_USAGE; extra turns carry no usage)
//	FAKE_CLAUDE_STALE_ON_EOF_MS=<n>
//	                              after stdin closes, wait n ms then emit stale
//	                              system/init + assistant + result lines before
//	                              exiting (an old process still draining after
//	                              cancel/timeout)
//	FAKE_CLAUDE_STALE_ON_EOF_ERROR=1
//	                              make that stale result an error result
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	writeMu  sync.Mutex
	session  = "sess-fake"
	turnSeq  int
	steersMu sync.Mutex
	steers   []string
	emitted  int32
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-v") {
		fmt.Println("2.1.333 (Claude Code)")
		return
	}
	dumpEnv()
	if path := os.Getenv("FAKE_CLAUDE_DUMP_ARGS"); path != "" {
		data, _ := json.Marshal(args)
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, append(data, '\n'), 0o600)
	}
	logf("fakeclaude started args=%v", args)
	resumeID := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--session-id":
			if i+1 < len(args) {
				session = args[i+1]
				i++
			}
		case "--resume":
			if i+1 < len(args) {
				resumeID = args[i+1]
				session = resumeID
				i++
			}
		}
	}
	if resumeID != "" && os.Getenv("FAKE_CLAUDE_RESUME_FAIL") == "1" {
		if ms, err := strconv.Atoi(os.Getenv("FAKE_CLAUDE_RESUME_FAIL_DELAY_MS")); err == nil && ms > 0 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
		emit(map[string]any{
			"type":           "result",
			"subtype":        "error_during_execution",
			"is_error":       true,
			"num_turns":      0,
			"result":         "",
			"errors":         []string{"No conversation found with session ID: " + resumeID},
			"session_id":     resumeID,
			"duration_ms":    1,
			"total_cost_usd": 0,
		})
		os.Exit(1)
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	turnActive := false
	var turnEnd chan struct{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.Type != "user" {
			continue
		}
		text := ""
		for _, block := range msg.Message.Content {
			if block.Type == "text" {
				text = block.Text
			}
		}
		record("user:" + text)
		if turnActive {
			// The worker closes turnEnd right after emitting the result. Check
			// it here rather than in a separate goroutine: a following idle
			// line may arrive immediately after turn.end, and a scheduler race
			// must not classify it as a mid-turn steer.
			select {
			case <-turnEnd:
				turnActive = false
			default:
				// Mid-turn injection (steer): the turn keeps running; remember it.
				steersMu.Lock()
				steers = append(steers, text)
				steersMu.Unlock()
				logf("steer injected mid-turn: %q", text)
				continue
			}
		}
		turnActive = true
		turnSeq++
		steersMu.Lock()
		steers = nil
		steersMu.Unlock()
		turnEnd = make(chan struct{})
		done := turnEnd
		go func(firstText string, seq int) {
			emit(map[string]any{"type": "system", "subtype": "init", "session_id": session, "claude_code_version": "2.1.333", "model": "claude-haiku-5-5", "tools": []any{}, "mcp_servers": []any{}})
			if hold := holdDuration(); hold > 0 {
				time.Sleep(hold)
			}
			steersMu.Lock()
			final := firstText
			if len(steers) > 0 {
				final = steers[len(steers)-1]
			}
			numSteers := len(steers)
			steersMu.Unlock()
			emit(map[string]any{
				"type":       "assistant",
				"session_id": session,
				"message": map[string]any{
					"role":    "assistant",
					"content": []any{map[string]any{"type": "text", "text": final}},
				},
			})
			result := map[string]any{
				"type":            "result",
				"subtype":         "success",
				"is_error":        false,
				"result":          final,
				"session_id":      session,
				"duration_ms":     1,
				"num_turns":       1 + numSteers,
				"total_cost_usd":  0.0123,
				"terminal_reason": "completed",
			}
			if usage := usageForTurn(seq); usage != nil {
				result["usage"] = usage
			}
			// End the turn before the result becomes visible on stdout: a
			// caller that reads result/turn.end and immediately sends the next
			// idle line must see this turn as closed (not as a steer). Keep
			// writeMu held until result is written so a next-turn goroutine
			// cannot emit its init ahead of this result.
			writeMu.Lock()
			close(done)
			emitLocked(result)
			writeMu.Unlock()
		}(text, turnSeq)
	}
	emitStaleAfterEOF()
	logf("stdin closed; exiting")
}

// emitStaleAfterEOF mimics a dropped CLI process that keeps flushing buffered
// stream-json output after the adapter closed its stdin and moved on to a new
// process generation. Tests assert the adapter discards all of it.
func emitStaleAfterEOF() {
	raw := strings.TrimSpace(os.Getenv("FAKE_CLAUDE_STALE_ON_EOF_MS"))
	if raw == "" {
		return
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms <= 0 {
		return
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	emit(map[string]any{"type": "system", "subtype": "init", "session_id": "stale-session"})
	emit(map[string]any{
		"type":       "assistant",
		"session_id": "stale-session",
		"message": map[string]any{
			"role":    "assistant",
			"content": []any{map[string]any{"type": "text", "text": "stale-assistant"}},
		},
	})
	result := map[string]any{
		"type":        "result",
		"result":      "stale-result",
		"session_id":  "stale-session",
		"duration_ms": 1,
	}
	if os.Getenv("FAKE_CLAUDE_STALE_ON_EOF_ERROR") == "1" {
		result["subtype"] = "error_during_execution"
		result["is_error"] = true
		result["errors"] = []string{"stale error"}
		result["terminal_reason"] = "error"
	} else {
		result["subtype"] = "success"
		result["is_error"] = false
		result["terminal_reason"] = "completed"
	}
	emit(result)
}

func emit(v any) {
	writeMu.Lock()
	defer writeMu.Unlock()
	emitLocked(v)
}

// emitLocked writes one stream-json line; callers hold writeMu.
func emitLocked(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = os.Stdout.Write(append(data, '\n'))
}

// usageForTurn returns the result.usage object for the seq-th turn, or nil
// when no usage env knob is configured / invalid.
func usageForTurn(seq int) any {
	if raw := strings.TrimSpace(os.Getenv("FAKE_CLAUDE_USAGE_TURNS")); raw != "" {
		var turns []json.RawMessage
		if err := json.Unmarshal([]byte(raw), &turns); err != nil || seq < 1 || seq > len(turns) {
			return nil
		}
		return turns[seq-1]
	}
	if raw := strings.TrimSpace(os.Getenv("FAKE_CLAUDE_USAGE")); raw != "" && json.Valid([]byte(raw)) {
		return json.RawMessage(raw)
	}
	return nil
}

func holdDuration() time.Duration {
	if path := os.Getenv("FAKE_CLAUDE_TURN_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if ms, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return time.Duration(ms) * time.Millisecond
			}
		}
	}
	ms, err := strconv.Atoi(os.Getenv("FAKE_CLAUDE_TURN_MS"))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// dumpEnv writes a small, explicit allowlist of child environment variables so
// conformance tests can assert credential/MCP delivery without printing the
// whole environment.
func dumpEnv() {
	path := os.Getenv("FAKE_CLAUDE_DUMP_ENV")
	if path == "" {
		return
	}
	values := map[string]string{}
	for _, key := range []string{"AG_AGENT_TOKEN", "AG_AGENT_DIR", "CONFORMANCE_PROVIDER_KEY"} {
		values[key] = os.Getenv(key)
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, append(data, '\n'), 0o600)
}

func record(entry string) {
	path := os.Getenv("FAKE_CLAUDE_RECORD")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	_, _ = file.WriteString(entry + "\n")
}

func logf(format string, args ...any) {
	if os.Getenv("FAKE_CLAUDE_DEBUG") == "1" {
		fmt.Fprintf(os.Stderr, "[fakeclaude] "+format+"\n", args...)
	}
}
