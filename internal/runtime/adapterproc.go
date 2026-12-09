package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// ---------------------------------------------------------------------------
// codex / claude / pi adapters: the manager spawns the same binary with
// `adapter --runtime <rt> --config <path>` and speaks D2 §1.2 stdio JSONL.
// ---------------------------------------------------------------------------

// prepareAdapter writes the per-agent config file (D2 §4) before spawning.
func (s *agentSupervisor) prepareAdapter() error {
	for _, dir := range []string{s.dir, s.workDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return newError(CodeSpawnFailed, true, "create agent dir %s: %v", dir, err)
		}
	}
	cfg := adapterproto.Config{
		AgentID:        s.spec.AgentID,
		Runtime:        s.spec.Runtime,
		Model:          s.spec.Model,
		Provider:       s.spec.Provider,
		Cwd:            s.workDir,
		SessionID:      s.currentSessionID(),
		PermissionMode: s.spec.PermissionMode,
		MCP:            adapterproto.MCP{URL: s.spec.MCPURL, TokenEnv: s.spec.TokenEnv},
		Limits:         adapterproto.Limits{TurnIdleTimeoutMs: 170000, FollowupQueueMax: 20},
		TokenEnv:       s.spec.TokenEnv,
	}
	path := filepath.Join(s.dir, "adapter-config.json")
	if err := writeJSONLine(path, cfg); err != nil {
		return newError(CodeSpawnFailed, false, "write adapter config: %v", err)
	}
	return nil
}

// adapterArgv builds the adapter process argv. The production shape is
// `<exe> adapter --runtime <rt> --config <path>` (D2 §1.1); tests and packaging
// may override the prefix through ManagerDeps.AdapterCommand.
func (s *agentSupervisor) adapterArgv(configPath string) ([]string, error) {
	if len(s.m.deps.AdapterCommand) > 0 {
		argv := append([]string{}, s.m.deps.AdapterCommand...)
		return append(argv, "--runtime", s.spec.Runtime, "--config", configPath), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, newError(CodeSpawnFailed, false, "resolve own executable for adapter: %v", err)
	}
	return []string{exe, "adapter", "--runtime", s.spec.Runtime, "--config", configPath}, nil
}

func (s *agentSupervisor) adapterEnv() []string {
	extra := map[string]string{
		"AG_AGENT_ID":    s.spec.AgentID,
		"AG_AGENT_DIR":   s.dir,
		"AG_AGENT_TOKEN": s.token,
		"AG_PROTOCOL":    "1",
		"AG_CWD":         s.workDir,
		"AG_PLUGIN_LOG":  filepath.Join(s.dir, "adapter.log"),
	}
	for key, value := range s.spec.Env {
		if key == "" || key == s.spec.TokenEnv || key == "AG_AGENT_TOKEN" {
			continue
		}
		extra[key] = value
	}
	if s.spec.Model != "" {
		extra["AG_MODEL"] = s.spec.Model
	}
	if s.spec.Provider != "" {
		extra["AG_PROVIDER"] = s.spec.Provider
	}
	if s.spec.PermissionMode != "" {
		extra["AG_PERMISSION_MODE"] = s.spec.PermissionMode
	}
	if s.spec.MCPURL != "" {
		extra["AG_MCP_URL"] = s.spec.MCPURL
	}
	return sanitizedEnv(extra)
}

// runOnceAdapter starts one adapter subprocess and supervises it until exit.
func (s *agentSupervisor) runOnceAdapter() error {
	if err := s.prepareAdapter(); err != nil {
		return err
	}
	cfgPath := filepath.Join(s.dir, "adapter-config.json")
	argv, err := s.adapterArgv(cfgPath)
	if err != nil {
		return err
	}
	logPath := filepath.Join(s.dir, "adapter.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return newError(CodeSpawnFailed, true, "open adapter log: %v", err)
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = s.workDir
	cmd.Env = s.adapterEnv()
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return newError(CodeSpawnFailed, true, "adapter stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return newError(CodeSpawnFailed, true, "adapter stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return newError(CodeSpawnFailed, true, "start %s adapter: %v", s.spec.Runtime, err)
	}
	pid := cmd.Process.Pid
	s.mu.Lock()
	s.adapterIn = stdin
	s.mu.Unlock()
	s.setProc(cmd.Process, "adapter.pid")
	s.log.Info("adapter process started", "runtime", s.spec.Runtime, "pid", pid)

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		s.readAdapterFrames(stdout)
	}()

	finish := func() {
		s.mu.Lock()
		s.adapterIn = nil
		s.mu.Unlock()
		_ = stdin.Close()
		select {
		case <-readerDone:
		case <-time.After(time.Second):
		}
		s.clearProc("adapter.pid")
	}

	select {
	case err := <-waitCh:
		finish()
		if s.isStopping() || s.m.isClosed() {
			return errStopped
		}
		return newError(CodeSpawnFailed, true, "%s adapter for agent %s exited: %v%s", s.spec.Runtime, s.spec.AgentID, err, adapterLogTail(logPath))
	case <-s.stopCh:
		_ = s.writeAdapterFrame(&adapterproto.Inbound{Type: "stop"})
		select {
		case <-waitCh:
		case <-time.After(s.m.deps.StopTimeout):
			signalProcess(pid, syscall.SIGTERM)
			select {
			case <-waitCh:
			case <-time.After(2 * time.Second):
				signalProcess(pid, syscall.SIGKILL)
				select {
				case <-waitCh:
				case <-time.After(2 * time.Second):
				}
			}
		}
		finish()
		return errStopped
	case <-s.m.rootCtx.Done():
		s.terminateProcessGroup(pid, waitCh, s.m.deps.StopTimeout)
		finish()
		return errStopped
	}
}

func (s *agentSupervisor) readAdapterFrames(r io.Reader) {
	reader := adapterproto.NewReader(r)
	reader.SetOnBadLine(func(line string, err error) {
		s.log.Debug("discarding non-frame adapter stdout line", "error", err)
	})
	for {
		frame, err := reader.Next()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.log.Debug("adapter stdout closed", "error", err)
			}
			return
		}
		s.handleAdapterFrame(frame)
	}
}

func (s *agentSupervisor) handleAdapterFrame(frame *adapterproto.Frame) {
	switch frame.Type {
	case "ready":
		if frame.Protocol != 0 && frame.Protocol != adapterproto.Protocol {
			s.recordFatal(newError(CodeProtocolMismatch, false, "adapter protocol %d, hub protocol %d", frame.Protocol, adapterproto.Protocol))
			s.terminateHost()
			return
		}
		if frame.Runtime != "" && frame.Runtime != s.spec.Runtime {
			s.log.Warn("adapter runtime mismatch", "ready", frame.Runtime, "spec", s.spec.Runtime)
		}
		s.handleReady(frame.SessionID, false, s.spec.Runtime)
	case "send_result", "deliver_result":
		rep := reply{ok: frame.OKValue(), appliedMode: Mode(frame.Mode()), degraded: frame.Degraded != nil && *frame.Degraded}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "cancel_result":
		rep := reply{ok: frame.OKValue(), cancelled: frame.Cancelled != nil && *frame.Cancelled}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "event":
		var data map[string]any
		if len(frame.Data) > 0 {
			_ = json.Unmarshal(frame.Data, &data)
		}
		s.handleRuntimeEvent(frame.Event, data, nil)
	case "fatal":
		err := errorFromProto(frame.Error)
		s.log.Error("adapter reported a fatal error", "error", err)
		s.m.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "error", Error: err.Error()})
		s.recordFatal(err)
		s.terminateHost()
	default:
		s.log.Debug("ignoring unknown adapter frame", "type", frame.Type)
	}
}

func (s *agentSupervisor) writeAdapterFrame(frame *adapterproto.Inbound) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	stdin := s.adapterIn
	s.mu.Unlock()
	if stdin == nil {
		return newError(CodeNotReady, true, "agent %s adapter process is not running", s.spec.AgentID)
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return newError(CodeInternal, false, "encode adapter frame: %v", err)
	}
	data = append(data, '\n')
	if _, err := stdin.Write(data); err != nil {
		return newError(CodeNotReady, true, "write adapter frame: %v", err)
	}
	return nil
}

func (s *agentSupervisor) sendAdapter(ctx context.Context, text string, mode Mode) (Mode, error) {
	state := s.currentState()
	if state == StateSpawning || state == StateStopping || state == StateStopped || state == StateCrashed {
		return "", newError(CodeNotReady, true, "agent %s adapter is %s", s.spec.AgentID, state)
	}
	rid, ch := s.addPending()
	defer s.removePending(rid)
	if err := s.writeAdapterFrame(&adapterproto.Inbound{Type: "send", RequestID: rid, Text: text, Mode: string(mode)}); err != nil {
		return "", err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return "", err
	}
	if !rep.ok {
		return "", rep.err
	}
	applied := rep.appliedMode
	if applied == "" {
		applied = mode
	}
	if applied != ModeSteer && applied != ModeFollowup {
		return "", newError(CodeProtocolMismatch, false, "adapter returned unknown applied mode %q", string(applied))
	}
	s.setState(StateRunning)
	return applied, nil
}

func (s *agentSupervisor) cancelAdapter(ctx context.Context) error {
	rid, ch := s.addPending()
	defer s.removePending(rid)
	if err := s.writeAdapterFrame(&adapterproto.Inbound{Type: "cancel", RequestID: rid}); err != nil {
		return err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return err
	}
	if !rep.ok {
		return rep.err
	}
	return nil
}

func adapterLogTail(path string) string {
	return hostLogTail(path)
}
