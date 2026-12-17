// Command fakeopencode is a test double for `opencode run` (v2.0.32 JSONL
// output). It is spawned by the opencode adapter tests and records argv/env/
// stdin so the tests can assert config isolation, model/session flags and
// message delivery without touching the real CLI or the network.
//
// Env knobs:
//
//	FAKE_OPENCODE_RECORD=<path>   append one JSON record per invocation
//	FAKE_OPENCODE_SLEEP_MS=<n>    sleep before emitting the reply
//	FAKE_OPENCODE_HANG_FIRST=1    first invocation hangs (for cancel/timeout)
//	FAKE_OPENCODE_ERROR=<kind>    quota|auth|model|crash (once or every time)
//	FAKE_OPENCODE_ERROR_ONCE=1    only the first invocation returns the error
//	FAKE_OPENCODE_TOOL=1          emit a tool_use event before the text
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type record struct {
	Args       []string          `json:"args"`
	Session    string            `json:"session"`
	Model      string            `json:"model"`
	Format     string            `json:"format"`
	Auto       bool              `json:"auto"`
	Standalone bool              `json:"standalone"`
	Message    string            `json:"message"`
	Cwd        string            `json:"cwd"`
	Env        map[string]string `json:"env"`
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println("opencode v2.0.32 (fake)")
		return
	}
	args := os.Args[1:]
	var session, model, format string
	var auto, standalone bool
	var rest []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "run":
		case "--session", "-s":
			if i+1 < len(args) {
				session = args[i+1]
				i++
			}
		case "--model", "-m":
			if i+1 < len(args) {
				model = args[i+1]
				i++
			}
		case "--format":
			if i+1 < len(args) {
				format = args[i+1]
				i++
			}
		case "--auto":
			auto = true
		case "--standalone":
			standalone = true
		default:
			rest = append(rest, args[i])
		}
	}
	msg, _ := io.ReadAll(os.Stdin)
	message := strings.TrimSpace(string(msg))
	home := os.Getenv("HOME")
	// Like real OpenCode, a run without --session creates a fresh session id
	// and reports it in every JSONL event (and in a startup error).
	if session == "" {
		session = fmt.Sprintf("ses_fake_gen_%d", os.Getpid())
	}

	rec := record{
		Args: args, Session: session, Model: model, Format: format,
		Auto: auto, Standalone: standalone, Message: message, Cwd: cwd(),
		Env: map[string]string{},
	}
	for _, key := range []string{
		"HOME", "PWD", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
		"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_DISABLE_PROJECT_CONFIG",
		"OPENCODE_DISABLE_AUTOUPDATE", "AG_AGENT_TOKEN", "AG_AGENT_DIR",
	} {
		rec.Env[key] = os.Getenv(key)
	}
	appendRecord(rec)

	// Session persistence is simulated in the per-agent HOME so a new adapter
	// invocation with the same --session sees the previous turns, exactly like
	// OpenCode's session DB.
	sessionLog := filepath.Join(home, "fake-opencode", safe(session)+".jsonl")
	prior := readLines(sessionLog)
	turnNo := len(prior) + 1
	appendLine(sessionLog, message)

	// "hang first invocation" counter lives in HOME.
	hang := os.Getenv("FAKE_OPENCODE_HANG_FIRST") == "1" && bumpCounter(filepath.Join(home, "fake-opencode-hang"))
	trace("session=%s turn=%d hang=%v pid=%d ppid=%d home=%s trace=%q", session, turnNo, hang, os.Getpid(), os.Getppid(), home, os.Getenv("FAKE_OPENCODE_TRACE"))
	if hang {
		time.Sleep(30 * time.Second)
	}
	if ms, _ := strconv.Atoi(os.Getenv("FAKE_OPENCODE_SLEEP_MS")); ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	if errKind := os.Getenv("FAKE_OPENCODE_ERROR"); errKind != "" {
		once := os.Getenv("FAKE_OPENCODE_ERROR_ONCE") == "1"
		if !once || bumpCounter(filepath.Join(home, "fake-opencode-error")) {
			emitError(errKind, session)
			return
		}
	}

	if strings.Contains(message, "USE_TOOL") {
		fmt.Printf("{\"type\":\"step_start\",\"sessionID\":%q,\"part\":{\"type\":\"step-start\"}}\n", session)
		fmt.Printf("{\"type\":\"tool_use\",\"sessionID\":%q,\"part\":{\"id\":\"call-1\",\"tool\":\"platform_room_say\",\"state\":{\"status\":\"completed\"}}}\n", session)
	}
	reply := fmt.Sprintf("session=%s turn=%d echo=%s", session, turnNo, message)
	if strings.Contains(message, "RECALL") && len(prior) > 0 {
		reply = fmt.Sprintf("recall=%s session=%s turn=%d", prior[0], session, turnNo)
	}
	fmt.Printf("{\"type\":\"step_start\",\"sessionID\":%q,\"part\":{\"type\":\"step-start\"}}\n", session)
	fmt.Printf("{\"type\":\"text\",\"sessionID\":%q,\"part\":{\"type\":\"text\",\"text\":%q}}\n", session, reply)
	fmt.Printf("{\"type\":\"step_finish\",\"sessionID\":%q,\"part\":{\"type\":\"step-finish\",\"reason\":\"stop\"}}\n", session)
}

func emitError(kind, session string) {
	switch kind {
	case "quota":
		fmt.Printf("{\"type\":\"error\",\"sessionID\":%q,\"error\":{\"type\":\"provider.quota\",\"message\":\"Free usage limit reached. Subscribe to OpenCode Go to keep going.\",\"status\":429}}\n", session)
		os.Exit(1)
	case "auth":
		fmt.Printf("{\"type\":\"error\",\"sessionID\":%q,\"error\":{\"type\":\"provider.auth\",\"message\":\"unauthorized: missing api key\",\"status\":401}}\n", session)
		os.Exit(1)
	case "model":
		fmt.Printf("{\"type\":\"error\",\"sessionID\":%q,\"error\":{\"type\":\"provider.error\",\"message\":\"model not found\",\"status\":404}}\n", session)
		os.Exit(1)
	default: // crash: no JSON error event, only stderr + non-zero exit
		fmt.Fprintln(os.Stderr, "fake opencode crashes: panel exploded")
		os.Exit(2)
	}
}

func appendRecord(rec record) {
	path := os.Getenv("FAKE_OPENCODE_RECORD")
	if path == "" {
		return
	}
	data, _ := json.Marshal(rec)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}

func readLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func appendLine(path, line string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line + "\n")
	_ = f.Close()
}

// bumpCounter returns true on the first call and false afterwards.
func bumpCounter(path string) bool {
	data, err := os.ReadFile(path)
	if err == nil && strings.TrimSpace(string(data)) != "" {
		return false
	}
	_ = os.WriteFile(path, []byte("1\n"), 0o600)
	return true
}

func safe(s string) string {
	if s == "" {
		return "none"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func cwd() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// trace appends diagnostics when FAKE_OPENCODE_TRACE is set (test debugging).
func trace(format string, args ...any) {
	path := os.Getenv("FAKE_OPENCODE_TRACE")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	fmt.Fprintf(f, format+"\n", args...)
	_ = f.Close()
}
