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
	writeMu   sync.Mutex
	sessionID = "pi-sess-default"
	modelID   = "deepseek-v4.1-flash"
	provider  = "opencode-go"
	sessDir   = "/tmp"
	streaming bool
	steers    []string
	aborted   bool
)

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
			"sessionFile":  sessDir + "/" + sessionID + ".jsonl",
			"messageCount": 0,
			"isStreaming":  streaming,
		})
	case "prompt":
		respond(cmd.ID, "prompt", true, map[string]any{"disposition": "started"})
		runPrompt(cmd.Message)
	case "steer":
		if streaming {
			steers = append(steers, cmd.Message)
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

func runPrompt(text string) {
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
				if aborted {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		if aborted {
			return
		}
		final := text
		if len(steers) > 0 {
			final = steers[len(steers)-1]
		}
		emit(map[string]any{
			"type": "turn_end",
			"message": map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"type": "text", "text": final}},
			},
		})
		emit(map[string]any{"type": "agent_end", "willRetry": false})
		finishRun()
	}()
}

func finishRun() {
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
