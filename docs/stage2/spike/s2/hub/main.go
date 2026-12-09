// S2 spike hub：spawn adapter 进程，走 stdio JSONL 契约；提供最小 HTTP 测试 API。
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Config struct {
	AgentID   string `json:"agentId"`
	Runtime   string `json:"runtime"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Cwd       string `json:"cwd"`
	SessionID string `json:"sessionId"`
}

type Agent struct {
	ID        string
	Runtime   string
	Model     string
	Provider  string
	Cmd       *exec.Cmd
	Stdin     io.WriteCloser
	mu        sync.Mutex
	Ready     map[string]any
	Events    []map[string]any
	Pending   map[string]chan map[string]any
	ReadyCh   chan struct{}
	ExitCh    chan struct{}
	Fatal     map[string]any
	readyOnce sync.Once
}

var (
	agents   = map[string]*Agent{}
	agentsMu sync.Mutex
	adaptersDir string
)

func newID(prefix string) string {
	b := make([]byte, 4)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func spawnAgent(runtime, provider, model string) (*Agent, error) {
	bin := filepath.Join(adaptersDir, runtime, "adapter")
	if _, err := os.Stat(bin); err != nil {
		return nil, fmt.Errorf("adapter not built: %s", bin)
	}
	id := newID(runtime + "-")
	dir := filepath.Join(os.TempDir(), "ag-s2-hub", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cfg := Config{AgentID: id, Runtime: runtime, Provider: provider, Model: model, Cwd: filepath.Join(dir, "agent")}
	if err := os.MkdirAll(cfg.Cwd, 0o700); err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(dir, "config.json")
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "--config", cfgPath)
	cmd.Dir = cfg.Cwd
	cmd.Env = os.Environ()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	a := &Agent{ID: id, Runtime: runtime, Model: model, Provider: provider, Cmd: cmd, Stdin: stdin,
		ReadyCh: make(chan struct{}), ExitCh: make(chan struct{}), Pending: map[string]chan map[string]any{}}
	go a.readStdout(stdout)
	go func() { cmd.Wait(); close(a.ExitCh) }()
	agentsMu.Lock()
	agents[id] = a
	agentsMu.Unlock()
	return a, nil
}

func (a *Agent) readStdout(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4*1024*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		typ, _ := msg["type"].(string)
		switch typ {
		case "ready":
			a.mu.Lock()
			a.Ready = msg
			a.mu.Unlock()
			a.readyOnce.Do(func() { close(a.ReadyCh) })
		case "send_result":
			rid, _ := msg["requestId"].(string)
			a.mu.Lock()
			ch := a.Pending[rid]
			delete(a.Pending, rid)
			a.mu.Unlock()
			if ch != nil {
				ch <- msg
			}
		case "event":
			a.mu.Lock()
			a.Events = append(a.Events, msg)
			a.mu.Unlock()
		case "fatal":
			a.mu.Lock()
			a.Fatal = msg
			a.mu.Unlock()
			a.readyOnce.Do(func() { close(a.ReadyCh) })
		}
	}
}

func (a *Agent) waitReady(timeout time.Duration) error {
	select {
	case <-a.ReadyCh:
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.Fatal != nil {
			return fmt.Errorf("adapter fatal: %v", a.Fatal)
		}
		if a.Ready == nil {
			return fmt.Errorf("adapter exited before ready")
		}
		return nil
	case <-a.ExitCh:
		return fmt.Errorf("adapter exited before ready")
	case <-time.After(timeout):
		return fmt.Errorf("ready timeout")
	}
}

func (a *Agent) send(text, mode string, timeout time.Duration) (map[string]any, error) {
	rid := newID("r")
	ch := make(chan map[string]any, 1)
	a.mu.Lock()
	a.Pending[rid] = ch
	a.mu.Unlock()
	payload, _ := json.Marshal(map[string]any{"type": "send", "requestId": rid, "text": text, "mode": mode})
	if _, err := a.Stdin.Write(append(payload, '\n')); err != nil {
		return nil, err
	}
	select {
	case res := <-ch:
		return res, nil
	case <-time.After(timeout):
		return nil, fmt.Errorf("send_result timeout")
	}
}

func (a *Agent) eventsAfter(after int) ([]map[string]any, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if after < 0 {
		after = 0
	}
	if after > len(a.Events) {
		after = len(a.Events)
	}
	out := append([]map[string]any{}, a.Events[after:]...)
	return out, len(a.Events)
}

func (a *Agent) stop() {
	a.Stdin.Write([]byte(`{"type":"stop"}` + "\n"))
	select {
	case <-a.ExitCh:
	case <-time.After(5 * time.Second):
		a.Cmd.Process.Kill()
	}
}

func main() {
	port := flag.Int("port", 18099, "http port")
	adapters := flag.String("adapters", "../adapters", "adapters dir")
	flag.Parse()
	adaptersDir = *adapters

	http.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	http.HandleFunc("/api/agents", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			writeJSON(w, 405, map[string]any{"ok": false})
			return
		}
		var body struct{ Runtime, Provider, Model string }
		json.NewDecoder(r.Body).Decode(&body)
		if body.Runtime == "" {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "runtime required"})
			return
		}
		a, err := spawnAgent(body.Runtime, body.Provider, body.Model)
		if err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := a.waitReady(180 * time.Second); err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "agentId": a.ID, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "agentId": a.ID, "ready": a.Ready})
	})

	http.HandleFunc("/api/agents/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")
		id := parts[0]
		agentsMu.Lock()
		a := agents[id]
		agentsMu.Unlock()
		if a == nil {
			writeJSON(w, 404, map[string]any{"ok": false, "error": "unknown agent"})
			return
		}
		action := ""
		if len(parts) > 1 {
			action = parts[1]
		}
		switch {
		case action == "send" && r.Method == "POST":
			var body struct{ Text, Mode string }
			json.NewDecoder(r.Body).Decode(&body)
			if body.Mode == "" {
				body.Mode = "followup"
			}
			res, err := a.send(body.Text, body.Mode, 120*time.Second)
			if err != nil {
				writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "result": res})
		case action == "events" && r.Method == "GET":
			after := 0
			fmt.Sscanf(r.URL.Query().Get("after"), "%d", &after)
			events, next := a.eventsAfter(after)
			writeJSON(w, 200, map[string]any{"ok": true, "events": events, "next": next})
		case action == "stop" && r.Method == "POST":
			a.stop()
			writeJSON(w, 200, map[string]any{"ok": true})
		case action == "" && r.Method == "GET":
			a.mu.Lock()
			defer a.mu.Unlock()
			writeJSON(w, 200, map[string]any{"ok": true, "agentId": a.ID, "runtime": a.Runtime, "ready": a.Ready, "events": len(a.Events), "fatal": a.Fatal})
		default:
			writeJSON(w, 404, map[string]any{"ok": false})
		}
	})

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	fmt.Printf("READY http://%s\n", addr)
	if err := http.ListenAndServe(addr, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
