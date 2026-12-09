// S2 DSH adapter（spike）：通过 `dsh headless --json` 驱动真实 DSH 回合。
// 说明：steer 需要 DSH Host 插件路径（MVP 已验证）；本 spike 用 headless 保证
// 4 runtime 同契约下先跑通真实回合，steer 能力声明为 false，S3 再接插件路径。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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

type Send struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Text      string `json:"text"`
	Mode      string `json:"mode"`
}

var (
	cfg      Config
	emitMu   sync.Mutex
	childMu  sync.Mutex
	child    *exec.Cmd
	session  string
	readyCap = map[string]bool{"followup": true, "steer": false, "resume": true, "cancel": true}
	dshHome  string
	patchFile string
)

func emit(v any) {
	emitMu.Lock()
	defer emitMu.Unlock()
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func emitEvent(event string, data map[string]any) {
	emit(map[string]any{"type": "event", "event": event, "data": data})
}

func fail(format string, args ...any) {
	emit(map[string]any{"type": "fatal", "error": map[string]any{"code": "ADAPTER_FAILED", "message": fmt.Sprintf(format, args...)}})
	os.Exit(1)
}

func readConfig(path string) Config {
	b, err := os.ReadFile(path)
	if err != nil {
		fail("read config: %v", err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		fail("parse config: %v", err)
	}
	return c
}

func runDsh(args []string, env []string) (string, string, error) {
	cmd := exec.Command("dsh", args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), "", err
}

func main() {
	configPath := flag.String("config", "", "adapter config json")
	flag.Parse()
	if *configPath == "" {
		fail("missing --config")
	}
	cfg = readConfig(*configPath)
	if cfg.Provider == "" {
		cfg.Provider = "opencode-go"
	}
	if cfg.Model == "" {
		cfg.Model = "deepseek-v4.1-flash"
	}
	if cfg.Cwd == "" {
		cfg.Cwd = filepath.Join(os.TempDir(), "ag-s2-"+cfg.AgentID)
	}
	dshHome = filepath.Join(cfg.Cwd, "dsh-home")
	os.MkdirAll(dshHome, 0o700)

	env := append(os.Environ(), "DSH_HOME="+dshHome)
	if os.Getenv("OPENCODE_GO_API_KEY") == "" && os.Getenv("OPENCODE_API_KEY") != "" {
		env = append(env, "OPENCODE_GO_API_KEY="+os.Getenv("OPENCODE_API_KEY"))
	}
	// 初始化 headless profile（幂等）
	if _, err := os.Stat(filepath.Join(dshHome, "profiles", "headless", "package.json")); err != nil {
		if out, _, err := runDsh([]string{"plugin", "--profile", "headless", "list"}, env); err != nil {
			fail("init headless profile failed: %v: %s", err, out)
		}
	}
	// provider/model patch
	patchFile = filepath.Join(cfg.Cwd, "model-patch.yml")
	patch := fmt.Sprintf("- id: llm-pi-ai\n  name: \"@deepseek-ai/dsh-llm-pi-ai\"\n  config:\n    providers:\n      %s:\n        apiKeyEnv: OPENCODE_GO_API_KEY\n- id: agent-default-model\n  name: \"@deepseek-ai/dsh-agent-default-model\"\n  config:\n    provider: %s\n    model: %s\n    reasoningEffort: low\n", cfg.Provider, cfg.Provider, cfg.Model)
	if err := os.WriteFile(patchFile, []byte(patch), 0o600); err != nil {
		fail("write patch: %v", err)
	}
	session = cfg.SessionID

	emit(map[string]any{"type": "ready", "runtime": "dsh", "sessionId": session, "capabilities": readyCap, "model": cfg.Model, "provider": cfg.Provider})
	go handleInput(env)
	select {}
}

func handleInput(env []string) {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var in Send
		if err := json.Unmarshal([]byte(line), &in); err != nil {
			continue
		}
		switch in.Type {
		case "send":
			go runTurn(env, in)
		case "stop":
			killChild()
			os.Exit(0)
		}
	}
}

func killChild() {
	childMu.Lock()
	defer childMu.Unlock()
	if child != nil && child.Process != nil {
		_ = child.Process.Kill()
		child = nil
	}
}

func runTurn(env []string, in Send) {
	childMu.Lock()
	if child != nil {
		childMu.Unlock()
		emit(map[string]any{"type": "send_result", "requestId": in.RequestID, "ok": false, "error": map[string]any{"code": "BUSY", "message": "turn already running"}})
		return
	}
	args := []string{"headless", "--patch", patchFile, "--json"}
	if session != "" {
		args = append(args, "--session-id", session)
	}
	args = append(args, in.Text)
	cmd := exec.Command("dsh", args...)
	cmd.Env = env
	cmd.Dir = cfg.Cwd
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		childMu.Unlock()
		emit(map[string]any{"type": "send_result", "requestId": in.RequestID, "ok": false, "error": map[string]any{"code": "SPAWN_FAILED", "message": err.Error()}})
		return
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		childMu.Unlock()
		emit(map[string]any{"type": "send_result", "requestId": in.RequestID, "ok": false, "error": map[string]any{"code": "SPAWN_FAILED", "message": err.Error()}})
		return
	}
	child = cmd
	childMu.Unlock()
	emit(map[string]any{"type": "send_result", "requestId": in.RequestID, "ok": true, "applied": "followup"})

	started := time.Now()
	turnEnded := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue
		}
		switch frame["type"] {
		case "session":
			if id, ok := frame["sessionId"].(string); ok && id != "" {
				session = id
				emitEvent("status", map[string]any{"sessionId": id})
			}
		case "status":
			phase, _ := frame["phase"].(string)
			if phase == "turn_start" {
				emitEvent("turn.start", map[string]any{"turn": frame["turn"]})
			} else if phase == "turn_end" {
				turnEnded = true
				emitEvent("turn.end", map[string]any{"reason": frame["reason"], "durationMs": time.Since(started).Milliseconds()})
			}
		case "text":
			if text, ok := frame["text"].(string); ok {
				emitEvent("text", map[string]any{"text": text})
			}
		case "final":
			if text, ok := frame["text"].(string); ok && text != "" {
				emitEvent("text", map[string]any{"text": text})
			}
			if !turnEnded {
				turnEnded = true
				reason := frame["reason"]
				emitEvent("turn.end", map[string]any{"reason": reason, "durationMs": time.Since(started).Milliseconds()})
			}
		}
	}
	err = cmd.Wait()
	childMu.Lock()
	child = nil
	childMu.Unlock()
	if !turnEnded {
		emitEvent("turn.end", map[string]any{"reason": map[string]any{"kind": "error", "error": errString(err)}, "durationMs": time.Since(started).Milliseconds()})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	if exit, ok := err.(*exec.ExitError); ok {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok {
			return fmt.Sprintf("exit code %d", status.ExitStatus())
		}
	}
	return err.Error()
}
