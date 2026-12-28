// Command fakepi is a test double for `pi --mode rpc` (strict JSONL: commands on
// stdin, responses + events on stdout).
//
// Env knobs:
//
//	FAKE_PI_HOLD_MS=<n>    keep a run open <=n ms (so steer/abort can arrive)
//	FAKE_PI_HOLD_FILE=<path> per-run hold ms, re-read on every prompt
//	                         (overrides FAKE_PI_HOLD_MS while readable)
//	FAKE_PI_RECORD=<path>  append "prompt:"/"steer:" records
//	FAKE_PI_DUMP_ENV=<path> write selected child env vars as JSON (test evidence)
//	FAKE_PI_USAGE_TURNS=<json> per-prompt usage script (see usageTurn below)
//
// The fake models Pi's session-file behavior: a session file is a JSONL file
// whose first line is {"type":"session","id":"<sessionId>"}. --session-id
// creates/reuses that id's file under --session-dir; --session <file> resumes
// the session recorded in the file header.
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
	writeMu     sync.Mutex
	sessionID   = "pi-sess-default"
	sessionFile string
	modelID     = "deepseek-v4.1-flash"
	provider    = "opencode-go"
	sessDir     = "/tmp"
	streaming   bool
	steers      []string
	aborted     bool

	runMu     sync.Mutex
	runSeq    int
	activeRun *fakeRun

	usageTurns     []usageTurn
	usageTurnIndex int
)

// usageTurn is one prompt's simulated usage shape:
//
//	{"steps":[usage...]}                 one attempt with these assistant steps
//	{"attempts":[{"steps":[usage...]}]}  several low-level runs separated by
//	                                     agent_end{willRetry:true}/agent_start
//	{"toolResults":[usage...]}           usage on the first step's toolResults
//
// Each usage object uses the Pi AssistantMessage Usage field names
// (input/output/cacheRead/cacheWrite/reasoning).
type usageTurn struct {
	Steps       []map[string]any `json:"steps"`
	Attempts    []usageAttempt   `json:"attempts"`
	ToolResults []map[string]any `json:"toolResults"`
}

type usageAttempt struct {
	Steps []map[string]any `json:"steps"`
}

// fakeRun is one prompt run. abort and the run's own goroutine coordinate on
// ended so an aborted/held run can never emit late turn_end/agent_settled
// lines after a new prompt has started.
type fakeRun struct {
	id     int
	mu     sync.Mutex
	ended  bool
	steers []string
}

type command struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func main() {
	args := os.Args[1:]
	dumpEnv()
	if path := os.Getenv("FAKE_PI_DUMP_ARGS"); path != "" {
		data, _ := json.Marshal(args)
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, append(data, '\n'), 0o600)
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--provider":
			if i+1 < len(args) {
				provider = args[i+1]
				i++
			}
		case "--model":
			if i+1 < len(args) {
				modelID = args[i+1]
				i++
			}
		case "--session-dir":
			if i+1 < len(args) {
				sessDir = args[i+1]
				i++
			}
		case "--session-id":
			if i+1 < len(args) {
				sessionID = args[i+1]
				i++
			}
		case "--session":
			if i+1 < len(args) {
				sessionFile = args[i+1]
				i++
			}
		}
	}
	if sessionFile != "" {
		resumeSessionFile(sessionFile)
	} else {
		sessionFile = filepath.Join(sessDir, sessionID+".jsonl")
	}
	ensureSessionFile()
	if raw := os.Getenv("FAKE_PI_USAGE_TURNS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &usageTurns); err != nil {
			logf("bad FAKE_PI_USAGE_TURNS: %v", err)
		}
	}
	logf("fakepi started session=%s model=%s provider=%s", sessionID, modelID, provider)

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var cmd command
		if err := json.Unmarshal([]byte(line), &cmd); err != nil {
			continue
		}
		handle(cmd)
	}
	logf("stdin closed")
}

func handle(cmd command) {
	switch cmd.Type {
	case "get_state":
		respond(cmd.ID, "get_state", true, map[string]any{
			"model":        map[string]any{"id": modelID, "provider": provider, "api": "openai-completions"},
			"sessionId":    sessionID,
			"sessionFile":  sessionFile,
			"messageCount": 0,
			"isStreaming":  streaming,
		})
	case "prompt":
		respond(cmd.ID, "prompt", true, map[string]any{"disposition": "started"})
		runPrompt(cmd.Message, nextUsageTurn())
	case "steer":
		if streaming {
			steers = append(steers, cmd.Message)
			runMu.Lock()
			if activeRun != nil {
				activeRun.mu.Lock()
				activeRun.steers = append(activeRun.steers, cmd.Message)
				activeRun.mu.Unlock()
			}
			runMu.Unlock()
		}
		record("steer:" + cmd.Message)
		respond(cmd.ID, "steer", true, map[string]any{"disposition": "queued"})
	case "abort":
		respond(cmd.ID, "abort", true, map[string]any{})
		if streaming {
			aborted = true
			finishRun()
		}
	default:
		respond(cmd.ID, cmd.Type, false, nil)
	}
}

func nextUsageTurn() usageTurn {
	if usageTurnIndex >= len(usageTurns) {
		return usageTurn{}
	}
	turn := usageTurns[usageTurnIndex]
	usageTurnIndex++
	return turn
}

func runPrompt(text string, turn usageTurn) {
	// A new prompt supersedes any still-held previous run (for example one
	// whose hub turn already timed out before its agent_start was processed).
	run := &fakeRun{id: nextRunID()}
	runMu.Lock()
	previous := activeRun
	activeRun = run
	runMu.Unlock()
	if previous != nil {
		previous.mu.Lock()
		previous.ended = true
		previous.mu.Unlock()
	}
	streaming = true
	aborted = false
	steers = nil
	emit(map[string]any{"type": "agent_start"})
	emit(map[string]any{"type": "turn_start"})
	go func() {
		hold := holdDuration()
		if hold > 0 {
			deadline := time.Now().Add(hold)
			for time.Now().Before(deadline) {
				run.mu.Lock()
				ended := run.ended
				run.mu.Unlock()
				if ended {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		run.mu.Lock()
		defer run.mu.Unlock()
		if run.ended {
			return
		}
		final := text
		if len(run.steers) > 0 {
			final = run.steers[len(run.steers)-1]
		}
		emitTurnEnds(final, turn)
		emit(map[string]any{"type": "agent_end", "willRetry": false})
		run.ended = true
		streaming = false
		emit(map[string]any{"type": "agent_settled", "aborted": false})
	}()
}

func nextRunID() int {
	runMu.Lock()
	defer runMu.Unlock()
	runSeq++
	return runSeq
}

func emitTurnEnds(text string, turn usageTurn) {
	attempts := turn.Attempts
	if len(attempts) == 0 && len(turn.Steps) > 0 {
		attempts = []usageAttempt{{Steps: turn.Steps}}
	}
	if len(attempts) == 0 {
		emit(map[string]any{
			"type": "turn_end",
			"message": map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"type": "text", "text": text}},
			},
		})
		return
	}
	firstStep := true
	for i, attempt := range attempts {
		if i > 0 {
			emit(map[string]any{"type": "agent_start"})
		}
		for _, step := range attempt.Steps {
			msg := map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"type": "text", "text": text}},
			}
			if step != nil {
				msg["usage"] = step
			}
			event := map[string]any{"type": "turn_end", "message": msg}
			if firstStep && len(turn.ToolResults) > 0 {
				results := make([]any, 0, len(turn.ToolResults))
				for _, usage := range turn.ToolResults {
					results = append(results, map[string]any{
						"role":       "toolResult",
						"toolCallId": "call-1",
						"toolName":   "bash",
						"content":    []any{},
						"usage":      usage,
					})
				}
				event["toolResults"] = results
			}
			firstStep = false
			emit(event)
		}
		emit(map[string]any{"type": "agent_end", "willRetry": i < len(attempts)-1})
	}
}

func finishRun() {
	runMu.Lock()
	run := activeRun
	runMu.Unlock()
	if run != nil {
		run.mu.Lock()
		defer run.mu.Unlock()
		if run.ended {
			streaming = false
			aborted = false
			return
		}
		run.ended = true
		streaming = false
		emit(map[string]any{"type": "agent_settled", "aborted": aborted})
		aborted = false
		return
	}
	streaming = false
	emit(map[string]any{"type": "agent_settled", "aborted": aborted})
	aborted = false
}

func respond(id, command string, success bool, data map[string]any) {
	emit(map[string]any{
		"id":      id,
		"type":    "response",
		"command": command,
		"success": success,
		"data":    data,
	})
}

func emit(v any) {
	writeMu.Lock()
	defer writeMu.Unlock()
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = os.Stdout.Write(append(data, '\n'))
}

func holdDuration() time.Duration {
	if path := os.Getenv("FAKE_PI_HOLD_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if ms, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return time.Duration(ms) * time.Millisecond
			}
		}
	}
	ms, err := strconv.Atoi(os.Getenv("FAKE_PI_HOLD_MS"))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// dumpEnv writes a small, explicit allowlist of child environment variables so
// conformance tests can assert credential delivery without printing the whole
// environment.
func dumpEnv() {
	path := os.Getenv("FAKE_PI_DUMP_ENV")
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

// resumeSessionFile reads the migrated session header from a --session file.
func resumeSessionFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		logf("resume session file %s: %v", path, err)
		return
	}
	first := strings.SplitN(string(data), "\n", 2)[0]
	var header struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(first)), &header); err != nil {
		logf("resume session header %s: %v", path, err)
		return
	}
	if strings.TrimSpace(header.ID) != "" {
		sessionID = strings.TrimSpace(header.ID)
	}
}

// ensureSessionFile emulates Pi writing the session file when a new session
// starts (existing files are left untouched, like a resumed session).
func ensureSessionFile() {
	if sessionFile == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(sessionFile), 0o700); err != nil {
		logf("ensure session dir: %v", err)
		return
	}
	if _, err := os.Stat(sessionFile); err == nil {
		return
	}
	header, err := json.Marshal(map[string]any{"type": "session", "id": sessionID})
	if err != nil {
		return
	}
	if err := os.WriteFile(sessionFile, append(header, '\n'), 0o600); err != nil {
		logf("write session file %s: %v", sessionFile, err)
	}
}

func record(entry string) {
	path := os.Getenv("FAKE_PI_RECORD")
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
	if os.Getenv("FAKE_PI_DEBUG") == "1" {
		fmt.Fprintf(os.Stderr, "[fakepi] "+format+"\n", args...)
	}
}
