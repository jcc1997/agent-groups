// Command fakecodex is a test double for `codex app-server` (JSON-RPC over
// stdio). It implements just enough of codex-cli 0.134.0 for the adapter
// contract tests: initialize, thread/start, thread/resume, turn/start,
// turn/steer, turn/interrupt, plus turn/started, item/completed and
// turn/completed notifications.
//
// Env knobs:
//
//	FAKE_CODEX_RESUME_FAIL=1   thread/resume returns a JSON-RPC error
//	FAKE_CODEX_HOLD_MS=<n>     keep a turn open <=n ms (0 = complete at once)
//	FAKE_CODEX_HOLD_FILE=<path> per-turn hold ms, re-read on every turn
//	                           (overrides FAKE_CODEX_HOLD_MS while readable)
//	FAKE_CODEX_ERROR_WILLRETRY=1 emit a turn `error` notification with
//	                           willRetry:true before completing the turn
//	FAKE_CODEX_ERROR_WILLRETRY=0 emit a turn `error` notification with
//	                           willRetry:false and finish the turn as failed
//	FAKE_CODEX_RECORD=<path>   append "turn:<id>"/"steer:<text>" records
//	FAKE_CODEX_CRASH_FILE=<path> + FAKE_CODEX_CRASH_TIMES=<n>
//	                           exit(1) right after the first n thread/start
//	                           responses (drives manager restart/backoff tests)
//	FAKE_CODEX_CRASH_ON_TURN=<n> exit(1) during turn/start for the first n
//	                           starts (uses FAKE_CODEX_CRASH_FILE as counter)
//	FAKE_CODEX_DUMP_ENV=<path> write selected child env vars as JSON (test evidence)
//	FAKE_CODEX_TOKEN_USAGE_TURNS=<json>
//	                           JSON array of thread-cumulative TokenUsageBreakdown
//	                           totals ({"inputTokens","cachedInputTokens","outputTokens",
//	                           "reasoningOutputTokens"}); process-local turn N emits
//	                           thread/tokenUsage/updated with total=element N-1
//	                           and a fixed sentinel `last` breakdown
//	FAKE_CODEX_USAGE_DUPLICATE=1 emit the token usage notification twice per turn
//	FAKE_CODEX_CHILD_PID_FILE=<path> spawn a long-lived `sleep` child (inherits
//	                           the process group) and record its pid there
//	FAKE_CODEX_HOLD_AFTER_EOF=1 keep running after stdin EOF instead of
//	                           exiting, so a stop kills it via signal/group
//	FAKE_CODEX_COMPACT_FAIL=1  thread/compact/start returns a JSON-RPC error
//	FAKE_CODEX_COMPACT_NO_EVENT=1 accept thread/compact/start but never send
//	                           thread/compacted (drives the adapter timeout)
//	FAKE_CODEX_COMPACT_HOLD_MS=<n> delay thread/compacted by n ms after the
//	                           start request is accepted
//	FAKE_CODEX_COMPACT_ITEM=1  emit item/completed with a contextCompaction
//	                           item instead of the deprecated thread/compacted
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

var (
	writeMu    sync.Mutex
	turnSeq    int
	activeTurn string
	holdUntil  time.Time
	steered    bool
	startCount int
	compactSeq int
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println("codex-cli 0.134.0")
		return
	}
	dumpEnv()
	startCount = crashTick()
	logf("fakecodex app-server started args=%v start=%d", os.Args[1:], startCount)
	spawnTestChild()
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.Method == "" {
			continue // response frame from the client
		}
		handle(req)
	}
	if os.Getenv("FAKE_CODEX_HOLD_AFTER_EOF") == "1" {
		// Simulate an app-server that does not exit on stdin EOF so tests can
		// exercise kill(-pid) on the process group instead of self-exit.
		for {
			time.Sleep(time.Hour)
		}
	}
}

// spawnTestChild starts a long-lived tool-like subprocess and records its pid
// in FAKE_CODEX_CHILD_PID_FILE. The child inherits fakecodex's process group,
// so a process-group signal (kill(-pid)) must reach it too.
func spawnTestChild() {
	path := os.Getenv("FAKE_CODEX_CHILD_PID_FILE")
	if path == "" {
		return
	}
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(strconv.Itoa(child.Process.Pid)+"\n"), 0o600)
	go func() { _ = child.Wait() }()
}

func handle(req rpcRequest) {
	switch req.Method {
	case "initialize":
		respond(req.ID, map[string]any{"userAgent": "fakecodex/0.134.0", "codexHome": "/tmp/fake-codex-home", "platformFamily": "unix", "platformOs": "macos"})
	case "thread/start", "thread/resume":
		if req.Method == "thread/resume" && os.Getenv("FAKE_CODEX_RESUME_FAIL") == "1" {
			respondError(req.ID, -32602, "no rollout found for the given thread id")
			return
		}
		var params struct {
			ThreadID string `json:"threadId"`
			Model    string `json:"model"`
		}
		_ = json.Unmarshal(req.Params, &params)
		threadID := params.ThreadID
		if threadID == "" {
			threadID = "thread-1"
		}
		recordParams(req.Method, req.Params)
		respond(req.ID, map[string]any{
			"thread":        map[string]any{"id": threadID, "path": "/tmp/fake-rollout.jsonl"},
			"model":         defaultString(params.Model, "gpt-5.6-luna"),
			"modelProvider": "custom",
		})
		if n := crashTimes(); n > 0 && startCount <= n {
			logf("simulated crash after ready (start %d/%d)", startCount, n)
			os.Exit(1)
		}
	case "turn/start":
		turnSeq++
		turnID := fmt.Sprintf("turn-%d", turnSeq)
		activeTurn = turnID
		steered = false
		record("turn:" + turnID)
		respond(req.ID, map[string]any{"turn": map[string]any{"id": turnID}})
		notify("turn/started", map[string]any{"threadId": "thread-1", "turn": map[string]any{"id": turnID}})
		if n := crashOnTurnTimes(); n > 0 && startCount <= n {
			logf("simulated crash during turn (start %d/%d)", startCount, n)
			time.Sleep(20 * time.Millisecond)
			os.Exit(1)
		}
		if val, ok := os.LookupEnv("FAKE_CODEX_ERROR_WILLRETRY"); ok {
			willRetry := val == "1"
			notify("error", map[string]any{
				"threadId":  "thread-1",
				"turnId":    turnID,
				"willRetry": willRetry,
				"error": map[string]any{
					"message":        "transient stream error",
					"codexErrorInfo": map[string]any{"streamDisconnected": map[string]any{}},
				},
			})
			if !willRetry {
				finishTurn(turnID, "failed")
				return
			}
		}
		hold := holdDuration()
		seq := turnSeq
		go completeTurn(turnID, seq, hold)
	case "turn/steer":
		steered = true
		var params struct {
			ExpectedTurnID string `json:"expectedTurnId"`
			Input          []struct {
				Text string `json:"text"`
			} `json:"input"`
		}
		_ = json.Unmarshal(req.Params, &params)
		if params.ExpectedTurnID != activeTurn {
			respondError(req.ID, -32602, "expectedTurnId does not match the active turn")
			return
		}
		text := ""
		if len(params.Input) > 0 {
			text = params.Input[0].Text
		}
		record("steer:" + text)
		respond(req.ID, map[string]any{"turnId": activeTurn})
	case "turn/interrupt":
		respond(req.ID, map[string]any{})
		if activeTurn != "" {
			finishTurn(activeTurn, "interrupted")
		}
	case "thread/compact/start":
		recordParams(req.Method, req.Params)
		record("compact:start")
		if os.Getenv("FAKE_CODEX_COMPACT_FAIL") == "1" {
			respondError(req.ID, -32602, "compact failed")
			return
		}
		respond(req.ID, map[string]any{})
		if os.Getenv("FAKE_CODEX_COMPACT_NO_EVENT") == "1" {
			return
		}
		compactSeq++
		cid := compactSeq
		turnID := fmt.Sprintf("compact-%d", cid)
		notify("turn/started", map[string]any{
			"threadId": "thread-1",
			"turn":     map[string]any{"id": turnID},
		})
		go func() {
			if ms, err := strconv.Atoi(os.Getenv("FAKE_CODEX_COMPACT_HOLD_MS")); err == nil && ms > 0 {
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
			if os.Getenv("FAKE_CODEX_COMPACT_ITEM") == "1" {
				notify("item/started", map[string]any{
					"threadId":    "thread-1",
					"turnId":      turnID,
					"startedAtMs": 1,
					"item":        map[string]any{"id": fmt.Sprintf("cmp-%d", cid), "type": "contextCompaction"},
				})
				notify("item/completed", map[string]any{
					"threadId":      "thread-1",
					"turnId":        turnID,
					"completedAtMs": 1,
					"item":          map[string]any{"id": fmt.Sprintf("cmp-%d", cid), "type": "contextCompaction"},
				})
				return
			}
			notify("thread/compacted", map[string]any{
				"threadId": "thread-1",
				"turnId":   turnID,
			})
		}()
	default:
		respondError(req.ID, -32601, "method not found: "+req.Method)
	}
}

func completeTurn(turnID string, seq int, hold time.Duration) {
	if hold > 0 {
		deadline := time.Now().Add(hold)
		for time.Now().Before(deadline) {
			if activeTurn != turnID {
				return // interrupted
			}
			time.Sleep(20 * time.Millisecond)
		}
		if activeTurn != turnID {
			return
		}
	}
	emitTokenUsage(turnID, seq)
	text := "PONG"
	if steered {
		text = "STEERED"
	}
	notify("item/completed", map[string]any{
		"threadId": "thread-1",
		"turnId":   turnID,
		"item":     map[string]any{"type": "agentMessage", "id": "msg-1", "text": text, "phase": "final_answer"},
	})
	notify("thread/status/changed", map[string]any{"threadId": "thread-1", "status": map[string]any{"type": "idle"}})
	finishTurn(turnID, "completed")
}

type tokenUsageBreakdown struct {
	TotalTokens           int64 `json:"totalTokens"`
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
}

// emitTokenUsage sends thread/tokenUsage/updated for the seq-th turn when
// FAKE_CODEX_TOKEN_USAGE_TURNS is configured. The element is the thread-
// cumulative `total`; `last` is a fixed sentinel so the adapter cannot pass by
// reading `last` instead of `total`.
func emitTokenUsage(turnID string, seq int) {
	raw := strings.TrimSpace(os.Getenv("FAKE_CODEX_TOKEN_USAGE_TURNS"))
	if raw == "" {
		return
	}
	var turns []tokenUsageBreakdown
	if err := json.Unmarshal([]byte(raw), &turns); err != nil || seq < 1 || seq > len(turns) {
		return
	}
	total := turns[seq-1]
	if total.TotalTokens == 0 {
		total.TotalTokens = total.InputTokens + total.OutputTokens
	}
	params := map[string]any{
		"threadId": "thread-1",
		"turnId":   turnID,
		"tokenUsage": map[string]any{
			"total": total,
			"last": tokenUsageBreakdown{
				TotalTokens: 2, InputTokens: 1, CachedInputTokens: 0,
				OutputTokens: 1, ReasoningOutputTokens: 0,
			},
			"modelContextWindow": 258400,
		},
	}
	notify("thread/tokenUsage/updated", params)
	if os.Getenv("FAKE_CODEX_USAGE_DUPLICATE") == "1" {
		notify("thread/tokenUsage/updated", params)
	}
}

func finishTurn(turnID, status string) {
	if activeTurn != turnID {
		return
	}
	activeTurn = ""
	notify("turn/completed", map[string]any{
		"threadId": "thread-1",
		"turn":     map[string]any{"id": turnID, "status": status, "durationMs": 1},
	})
}

func respond(id json.RawMessage, result any) {
	write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result})
}

func respondError(id json.RawMessage, code int, message string) {
	write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "error": map[string]any{"code": code, "message": message}})
}

func notify(method string, params map[string]any) {
	write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func write(v any) {
	writeMu.Lock()
	defer writeMu.Unlock()
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = os.Stdout.Write(append(data, '\n'))
}

func holdDuration() time.Duration {
	if path := os.Getenv("FAKE_CODEX_HOLD_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if ms, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return time.Duration(ms) * time.Millisecond
			}
		}
	}
	ms, err := strconv.Atoi(os.Getenv("FAKE_CODEX_HOLD_MS"))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// dumpEnv writes a small, explicit allowlist of child environment variables so
// conformance tests can assert credential delivery without printing the whole
// environment.
func dumpEnv() {
	path := os.Getenv("FAKE_CODEX_DUMP_ENV")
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

// recordParams appends {"method":..,"params":..} JSONL when
// FAKE_CODEX_RECORD_PARAMS is set (prompt injection assertions).
func recordParams(method string, params json.RawMessage) {
	path := os.Getenv("FAKE_CODEX_RECORD_PARAMS")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	entry, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return
	}
	_, _ = file.Write(append(entry, '\n'))
}

func record(entry string) {
	path := os.Getenv("FAKE_CODEX_RECORD")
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

func crashTick() int {
	path := os.Getenv("FAKE_CODEX_CRASH_FILE")
	if path == "" {
		return 1
	}
	count := 0
	if data, err := os.ReadFile(path); err == nil {
		if strings.TrimSpace(string(data)) != "" {
			count = len(strings.Split(strings.TrimSpace(string(data)), "\n"))
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer func() { _ = file.Close() }()
	_, _ = file.WriteString("start\n")
	return count + 1
}

func crashTimes() int {
	value, err := strconv.Atoi(os.Getenv("FAKE_CODEX_CRASH_TIMES"))
	if err != nil {
		return 0
	}
	return value
}

func crashOnTurnTimes() int {
	value, err := strconv.Atoi(os.Getenv("FAKE_CODEX_CRASH_ON_TURN"))
	if err != nil {
		return 0
	}
	return value
}

func defaultString(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func logf(format string, args ...any) {
	if os.Getenv("FAKE_CODEX_DEBUG") == "1" {
		fmt.Fprintf(os.Stderr, "[fakecodex] "+format+"\n", args...)
	}
}
