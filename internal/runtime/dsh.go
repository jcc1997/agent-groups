package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"agent-groups/internal/platform/dshconfig"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// dshFrame is one frame on the hub ↔ DSH plugin unix socket (D2 §1.2 + §3.1).
// It is a superset of every frame type; fields are omitted when empty.
type dshFrame struct {
	Type string `json:"type"`

	Protocol int    `json:"protocol,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	Token    string `json:"token,omitempty"`

	SessionID string `json:"sessionId,omitempty"`
	Resumed   bool   `json:"resumed,omitempty"`
	Status    string `json:"status,omitempty"`

	RequestID     string `json:"requestId,omitempty"`
	Text          string `json:"text,omitempty"`
	Mode          string `json:"mode,omitempty"`
	AppliedMode   string `json:"appliedMode,omitempty"`
	Applied       string `json:"applied,omitempty"`
	Degraded      *bool  `json:"degraded,omitempty"`
	DegradeReason string `json:"degradeReason,omitempty"`
	Cancelled     *bool  `json:"cancelled,omitempty"`

	OK *bool `json:"ok,omitempty"`

	Event       string         `json:"event,omitempty"`
	Data        map[string]any `json:"data,omitempty"`
	Traceparent string         `json:"traceparent,omitempty"`
	Reason      any            `json:"reason,omitempty"`
	Turn        any            `json:"turn,omitempty"`
	DurationMs  int64          `json:"durationMs,omitempty"`

	Error *adapterproto.Error `json:"error,omitempty"`

	Plugin        string `json:"plugin,omitempty"`
	PluginVersion string `json:"pluginVersion,omitempty"`
	PID           int    `json:"pid,omitempty"`
}

func (f *dshFrame) okValue() bool { return f.OK != nil && *f.OK }

// applied returns the applied delivery mode, preferring the v1 field and
// falling back to the MVP alias.
func (f *dshFrame) applied() string {
	if f.AppliedMode != "" {
		return f.AppliedMode
	}
	return f.Applied
}

func (f *dshFrame) eventName() string {
	if f.Event != "" {
		return f.Event
	}
	// Some plugins put the event name in type (D2 §3.1 mermaid writes event
	// frames as type:turn.started in one reading); accept both.
	return f.Type
}

// dshReader decodes JSONL frames from the plugin connection.
type dshReader struct {
	decoder *adapterproto.LineDecoder
}

func newDSHReader(r io.Reader) *dshReader {
	dec := adapterproto.NewLineDecoder(r)
	return &dshReader{decoder: dec}
}

func (r *dshReader) next() (*dshFrame, error) {
	for {
		raw, err := r.decoder.NextRaw()
		if err != nil {
			return nil, err
		}
		var frame dshFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			continue // diagnostics on the socket must not break the channel
		}
		if frame.Type == "" {
			continue
		}
		return &frame, nil
	}
}

// handleDSHFrame routes one plugin frame. It returns true when the connection
// must be dropped (protocol violation or no longer the active connection).
// Frames are serialized per agent across connections so a replaced
// connection's late frame cannot interleave with the live connection's state.
func (s *agentSupervisor) handleDSHFrame(conn *dshConn, frame *dshFrame) bool {
	s.dshFrameMu.Lock()
	defer s.dshFrameMu.Unlock()
	if frame.Type == "ready" {
		return s.handleDSHReadyFrame(conn, frame)
	}
	if !s.connIsCurrent(conn) {
		s.log.Debug("ignoring dsh frame from non-current connection", "agent", s.spec.AgentID, "type", frame.Type)
		return true
	}
	switch frame.Type {
	case "hello":
		// Re-hello on an already bound connection after reconnect: acknowledge.
		_ = conn.write(&dshFrame{Type: "hello_result", OK: boolPtr(true)})
	case "deliver_result":
		rep := reply{ok: frame.okValue(), appliedMode: Mode(frame.applied()), degraded: frame.Degraded != nil && *frame.Degraded, degradeReason: strings.TrimSpace(frame.DegradeReason)}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "cancel_result":
		rep := reply{ok: frame.okValue(), cancelled: frame.Cancelled != nil && *frame.Cancelled}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "event":
		s.handleRuntimeEvent(frame.eventName(), frame.Data, frame, frame.Traceparent)
	case "fatal":
		err := errorFromProto(frame.Error)
		s.log.Error("dsh plugin reported a fatal error", "error", err)
		// Same shared classification as driver fatals: process-exit crash codes
		// stay recoverable because the supervision loop restarts the Host.
		s.handleRuntimeEvent("error", map[string]any{
			"code": err.Code, "message": err.Message, "retryable": err.Retryable,
		}, nil, "")
		s.recordFatal(err)
		// Per plugin contract the Host stays alive on fatal; the hub decides.
		// Restart the Host so the supervision loop can retry/resume.
		s.terminateHost()
	case "pong":
		// keepalive acknowledgement; nothing to do
	case "error":
		if frame.Error != nil {
			s.log.Warn("dsh plugin reported an error frame", "error", frame.Error)
		}
	default:
		s.log.Debug("ignoring unknown dsh plugin frame", "type", frame.Type)
	}
	return false
}

// handleDSHReadyFrame processes a ready handshake. A fresh authenticated
// connection may attach and replace the previous connection; a connection that
// was attached before and later replaced or detached is stale and must never
// reclaim the agent (nor emit ready/overwrite the session).
func (s *agentSupervisor) handleDSHReadyFrame(conn *dshConn, frame *dshFrame) bool {
	if !s.connCanAttach(conn) {
		s.log.Debug("ignoring dsh ready from stale connection", "agent", s.spec.AgentID)
		return true
	}
	if !s.canAcceptReady() {
		// A stopping or terminal supervisor must never attach a plugin
		// connection or publish ready: a late ready from a dying host is
		// dropped instead (RT-11).
		s.log.Debug("ignoring dsh ready for stopping or terminal supervisor", "agent", s.spec.AgentID)
		return true
	}
	if frame.Protocol != 0 && frame.Protocol != adapterproto.Protocol {
		_ = conn.write(&dshFrame{Type: "ready_result", OK: boolPtr(false), Error: &adapterproto.Error{
			Code:    CodeProtocolMismatch,
			Message: fmt.Sprintf("plugin protocol %d, hub protocol %d", frame.Protocol, adapterproto.Protocol),
		}})
		s.recordFatal(newError(CodeProtocolMismatch, false, "plugin protocol mismatch"))
		s.terminateHost()
		return true
	}
	// Reply ready_result first: the plugin only accepts deliveries after it
	// has seen ready_result. Wake queued deliveries (attachConn) afterwards so
	// a deliver cannot race ahead of the acknowledgement.
	_ = conn.write(&dshFrame{Type: "ready_result", OK: boolPtr(true)})
	if !s.attachConn(conn) {
		return true
	}
	s.handleReady(frame.SessionID, frame.Resumed, "dsh")
	return false
}

// recordFatal stores the last fatal runtime error for the supervision loop.
func (s *agentSupervisor) recordFatal(err error) {
	s.mu.Lock()
	s.lastErr = err
	s.mu.Unlock()
}

// terminateHost stops the DSH Host process tree (restart is handled by run loop).
func (s *agentSupervisor) terminateHost() {
	s.mu.Lock()
	proc := s.proc
	s.mu.Unlock()
	if proc != nil {
		signalProcess(proc.Pid, syscall.SIGTERM)
	}
}

// sendDSH delivers one message over the plugin socket and waits for the
// deliver_result acknowledgement.
func (s *agentSupervisor) sendDSH(ctx context.Context, text string, mode Mode) (DeliveryResult, error) {
	state := s.currentState()
	if state == StateStopping || state == StateStopped || state == StateCrashed || state == StateSpawning {
		return DeliveryResult{}, newError(CodeNotReady, true, "agent %s runtime is %s", s.spec.AgentID, state)
	}
	if s.getConn() == nil {
		// D2 §5: queue deliveries while the plugin is disconnected; bound the
		// queue and fail with DELIVER_TIMEOUT + status=stalled after the grace.
		s.mu.Lock()
		s.queued++
		queued := s.queued
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.queued--
			s.mu.Unlock()
		}()
		if queued > s.m.deps.DSHDisconnectQueueMax {
			return DeliveryResult{}, newError(CodeBusy, true, "dsh plugin disconnected and delivery queue is full (%d)", s.m.deps.DSHDisconnectQueueMax)
		}
		s.log.Warn("dsh plugin disconnected; queuing delivery", "queued", queued)
		if err := s.waitForConn(ctx, s.m.deps.DSHReconnectGrace); err != nil {
			s.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "stalled", Error: err.Error()})
			return DeliveryResult{}, err
		}
		s.log.Info("dsh plugin reconnected; flushing queued delivery", "queued", queued)
	}
	rid, ch := s.addPending()
	defer s.removePending(rid)
	traceparent := traceparentFromContextValue(ctx)
	err := s.writeConnFrame(ctx, &dshFrame{Type: "deliver", RequestID: rid, Text: text, Mode: string(mode), Traceparent: traceparent})
	if err != nil {
		return DeliveryResult{}, err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return DeliveryResult{}, err
	}
	if !rep.ok {
		return DeliveryResult{}, rep.err
	}
	applied := rep.appliedMode
	if applied == "" {
		applied = mode
	}
	if applied != ModeSteer && applied != ModeFollowup {
		return DeliveryResult{}, newError(CodeProtocolMismatch, false, "plugin returned unknown applied mode %q", string(applied))
	}
	if rep.degraded && applied != mode {
		s.log.Warn("dsh plugin degraded delivery mode", "requested", mode, "applied", applied, "reason", rep.degradeReason)
	}
	return DeliveryResult{Applied: applied, Degraded: rep.degraded, DegradeReason: rep.degradeReason}, nil
}

// cancelDSH interrupts the agent's active turn through the plugin.
func (s *agentSupervisor) cancelDSH(ctx context.Context) error {
	rid, ch := s.addPending()
	defer s.removePending(rid)
	if err := s.writeConnFrame(ctx, &dshFrame{Type: "cancel", RequestID: rid}); err != nil {
		return err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return err
	}
	if !rep.ok {
		return rep.err
	}
	if !rep.cancelled {
		s.log.Debug("cancel had no active turn", "agent", s.spec.AgentID)
	}
	return nil
}

func (s *agentSupervisor) writeConnFrame(ctx context.Context, frame *dshFrame) error {
	conn := s.getConn()
	if conn == nil {
		return newError(CodeNotReady, true, "agent %s has no connected dsh plugin", s.spec.AgentID)
	}
	return conn.writeContext(ctx, frame)
}

// ---------------------------------------------------------------------------
// DSH Host supervision
// ---------------------------------------------------------------------------

func (s *agentSupervisor) runOnceDSH() error {
	if err := s.prepareDSH(); err != nil {
		return err
	}
	dshBin, err := s.m.dshBinary()
	if err != nil {
		return err
	}
	// Stage 4 remediation lead ruling Q5: probe and pin the DSH minor version;
	// an incompatible minor is rejected with a structured error (fail fast) so a
	// profile/MCP-incompatible dsh cannot silently misbehave.
	version, verr := s.m.dshVersion()
	if verr != nil {
		return verr
	}
	s.setRuntimeVersion(version)
	for _, dir := range []string{s.dir, s.workDir, s.dshHome, filepath.Join(s.dshHome, "agents-home")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return newError(CodeSpawnFailed, true, "create agent dir %s: %v", dir, err)
		}
	}
	_ = os.Remove(filepath.Join(s.dir, "ready.json")) // stale marker from a previous Host
	_ = s.writeDSHProfilePatch()

	logPath := s.m.dshLogPath(s.spec.AgentID)
	logWriter, err := obs.NewRotatingWriterWithRotation(logPath, obs.LogRotation{})
	if err != nil {
		return newError(CodeSpawnFailed, true, "open dsh log: %v", err)
	}
	defer func() { _ = logWriter.Close() }()

	cmd := exec.Command(dshBin, "--profile", s.m.deps.DSHProfile)
	cmd.Dir = s.runtimeCwd()
	cmd.Env = s.dshEnv()
	cmd.Stdout = logWriter
	cmd.Stderr = logWriter
	adapterutil.ConfigureAgentProcess(cmd)
	procReady := s.beginProcRecord()
	if err := cmd.Start(); err != nil {
		s.finishProcRecord(procReady)
		return newError(CodeSpawnFailed, true, "start dsh host: %v", err)
	}
	pid := cmd.Process.Pid
	s.setProc(cmd.Process, "host.pid")
	// host.pid is on disk now: a ready frame may be published from here on.
	s.finishProcRecord(procReady)
	s.log.Info("dsh host started", "pid", pid, "socket", s.m.socketPath)

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	select {
	case err := <-waitCh:
		s.clearProc("host.pid")
		if s.isStopping() || s.m.isClosed() {
			return errStopped
		}
		return newError(CodeSpawnFailed, true, "dsh host for agent %s exited: %v%s", s.spec.AgentID, err, hostLogTail(logPath))
	case <-s.stopCh:
		s.terminateProcessGroup(pid, waitCh, s.m.deps.StopTimeout)
		s.clearProc("host.pid")
		return errStopped
	case <-s.m.rootCtx.Done():
		s.terminateProcessGroup(pid, waitCh, s.m.deps.StopTimeout)
		s.clearProc("host.pid")
		return errStopped
	}
}

// dshEnv builds the child environment. Credentials are inherited from the hub
// process (D2 §4/§6: secrets only through env, never config/logs).
func (s *agentSupervisor) dshEnv() []string {
	session := s.currentSessionID()
	extra := map[string]string{
		"DSH_HOME":           s.dshHome,
		"DSH_AGENTS_HOME":    filepath.Join(s.dshHome, "agents-home"),
		"AG_HUB_SOCKET":      s.m.socketPath,
		"AG_AGENT_ID":        s.spec.AgentID,
		"AG_AGENT_DIR":       s.dir,
		"AG_AGENT_TOKEN":     s.token,
		"AG_PROTOCOL":        strconv.Itoa(adapterproto.Protocol),
		"AG_CWD":             s.runtimeCwd(),
		"AG_PROMPT_DIR":      s.promptDir(),
		"AG_READY_FILE":      filepath.Join(s.dir, "ready.json"),
		"AG_PLUGIN_LOG":      filepath.Join(s.dir, "plugin.log"),
		"AG_PLUGIN_QUIET":    "1",
		"AG_RESUME_FALLBACK": "1",
	}
	for key, value := range s.spec.Env {
		if key != "" && !strings.HasPrefix(key, "AG_") && key != "DSH_HOME" && key != "DSH_AGENTS_HOME" {
			extra[key] = value
		}
	}
	if session != "" {
		extra["AG_SESSION_ID"] = session
	}
	if s.spec.Model != "" {
		extra["AG_MODEL"] = s.spec.Model
	}
	if s.spec.Provider != "" {
		extra["AG_PROVIDER"] = s.spec.Provider
	}
	if s.spec.PermissionMode != "" {
		// The dsh headless/sandbox rows read this name. Manager defaults the
		// spec to danger-full-access when empty; explicit restricted modes pass
		// through unchanged.
		extra["DSH_PERMISSION_MODE"] = s.spec.PermissionMode
	}
	if s.m.deps.EmitAssistantText {
		extra["AG_EMIT_TEXT"] = "1"
	}
	// Stage 4 remediation B1/B2: identity/workspace metadata for the DSH plugin
	// and any future runtime-side prompt handling. The composed prompt itself is
	// delivered through <DSH_HOME>/AGENTS.md (see syncPromptArtifacts).
	if s.spec.Role != "" {
		extra["AG_AGENT_ROLE"] = s.spec.Role
	}
	if s.spec.LeaderID != "" {
		extra["AG_AGENT_LEADER_ID"] = s.spec.LeaderID
	}
	if s.spec.RoleTemplate != "" {
		extra["AG_AGENT_ROLE_TEMPLATE"] = s.spec.RoleTemplate
	}
	if s.spec.ProjectID != "" {
		extra["AG_AGENT_PROJECT_ID"] = s.spec.ProjectID
	}
	if s.spec.WorktreePath != "" {
		extra["AG_AGENT_WORKTREE"] = s.spec.WorktreePath
	}
	if s.spec.Branch != "" {
		extra["AG_AGENT_BRANCH"] = s.spec.Branch
	}
	if s.spec.MaxNiuma > 0 {
		extra["AG_AGENT_MAX_NIUMA"] = strconv.Itoa(s.spec.MaxNiuma)
	}
	return sanitizedEnv(extra)
}

// dshProxyEnv is the minimal environment used for host-side dsh CLI commands
// (profile init / plugin install). It must never carry another agent's AG_*.
func (s *agentSupervisor) dshCLIEnv() []string {
	return sanitizedEnv(map[string]string{
		"DSH_HOME":        s.dshHome,
		"DSH_AGENTS_HOME": filepath.Join(s.dshHome, "agents-home"),
	})
}

// ---------------------------------------------------------------------------
// DSH profile preparation (D2 §3.1: per-agent DSH_HOME + profile ag)
// ---------------------------------------------------------------------------

func (s *agentSupervisor) prepareDSH() error {
	if s.isPrepared() {
		return nil
	}
	// The preparation commands run with cmd.Dir = workDir, so the agent dirs
	// must exist before the first `dsh plugin ...` invocation.
	for _, dir := range []string{s.dir, s.workDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return newError(CodeSpawnFailed, true, "create agent dir %s: %v", dir, err)
		}
	}
	profileDir := filepath.Join(s.dshHome, "profiles", s.m.deps.DSHProfile)
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return newError(CodeSpawnFailed, true, "create dsh profile dir: %v", err)
	}
	// Inherit the local DSH CLI credentials into the isolated per-agent home so
	// provider logins work without putting secrets into config or the hub env.
	// A missing host credentials file is fine (provider env fallback remains).
	if err := dshconfig.CopyCredentials(s.dshHome); err != nil {
		s.log.Warn("copy local DSH credentials failed", "error", err)
	}
	// The patch must be seeded before `dsh plugin ...` initializes the profile
	// (initialization writes a default empty cordis.patch.yml and will not
	// overwrite an existing one), mirroring the MVP launcher (S1 spike).
	if err := s.writeDSHProfilePatch(); err != nil {
		return err
	}
	if s.m.deps.SkipDSHInstall {
		s.setPrepared()
		return nil
	}
	if _, err := s.m.dshBinary(); err != nil {
		return err
	}
	declared, enabled, installedVersion := s.profilePluginState(profileDir)
	desiredVersion := s.m.pluginVersion
	needInstall := !declared || !enabled
	needUpgrade := !needInstall && desiredVersion != "" && installedVersion != "" && installedVersion != desiredVersion
	if needInstall || needUpgrade {
		if s.m.pluginDir == "" {
			return newError(CodeRuntimeNotFound, false,
				"DSH plugin bundle ag-dsh-host is not installed for agent %s and could not be located (set AG_PLUGIN_DIR or ship plugins/dsh next to the binary)", s.spec.AgentID)
		}
		if needUpgrade {
			s.log.Info("dsh plugin version differs, reinstalling", "installed", installedVersion, "desired", desiredVersion)
			if err := s.runDSHPluginCommand(profileDir, "remove", s.m.pluginName); err != nil {
				s.log.Warn("dsh plugin remove before upgrade failed", "error", err)
			}
		}
		if err := s.runDSHPluginCommand(profileDir, "add", s.m.pluginDir); err != nil {
			return err
		}
		_, enabled, installedVersion = s.profilePluginState(profileDir)
		if !enabled {
			return newError(CodePluginVersionMismatch, false, "dsh plugin %s was added but is not enabled in profile %s", s.m.pluginName, s.m.deps.DSHProfile)
		}
		s.log.Info("dsh plugin installed", "plugin", s.m.pluginName, "version", installedVersion)
	}
	s.setPrepared()
	return nil
}

// runDSHPluginCommand runs `dsh plugin --profile <p> <args...>` against the
// per-agent DSH_HOME.
func (s *agentSupervisor) runDSHPluginCommand(profileDir string, args ...string) error {
	dshBin, err := s.m.dshBinary()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.m.rootCtx, s.m.deps.PrepareTimeout)
	defer cancel()
	argv := append([]string{"plugin", "--profile", s.m.deps.DSHProfile}, args...)
	cmd := exec.CommandContext(ctx, dshBin, argv...)
	cmd.Dir = s.workDir
	cmd.Env = s.dshCLIEnv()
	adapterutil.ConfigureAgentProcess(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return newError(CodeSpawnFailed, true, "dsh %s failed: %v: %s", strings.Join(argv, " "), err, tailString(redactSecrets(out), 1500))
	}
	s.log.Debug("dsh plugin command ok", "args", strings.Join(argv, " "))
	return nil
}

// profilePluginState reads the profile manifest and the installed package copy
// to decide whether the plugin must be (re)installed (S1 spike §3.2).
func (s *agentSupervisor) profilePluginState(profileDir string) (declared, enabled bool, installedVersion string) {
	manifestPath := filepath.Join(profileDir, "package.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return false, false, ""
	}
	var manifest struct {
		Dependencies map[string]string `json:"dependencies"`
		DSH          struct {
			Profile struct {
				Bundles []string `json:"bundles"`
			} `json:"profile"`
		} `json:"dsh"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return false, false, ""
	}
	_, declared = manifest.Dependencies[s.m.pluginName]
	for _, bundle := range manifest.DSH.Profile.Bundles {
		if bundle == s.m.pluginName {
			enabled = true
			break
		}
	}
	pkgPath := filepath.Join(profileDir, "node_modules", s.m.pluginName, "package.json")
	if data, err := os.ReadFile(pkgPath); err == nil {
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			installedVersion = pkg.Version
		}
	}
	return declared, enabled, installedVersion
}

// writeDSHProfilePatch writes the manager-owned profile patch layer: model /
// provider defaults and the platform MCP server (D2 §3.1, §4). The file is
// rewritten on every spawn so a changed hub MCP port is picked up; a
// user-modified patch file (no marker) is left untouched.
func (s *agentSupervisor) writeDSHProfilePatch() error {
	path := filepath.Join(s.dshHome, "profiles", s.m.deps.DSHProfile, "cordis.patch.yml")
	if existing, err := os.ReadFile(path); err == nil {
		if !strings.HasPrefix(string(existing), dshPatchHeader) {
			s.log.Warn("dsh profile patch exists and is not manager-owned; leaving it untouched", "path", path)
			return nil
		}
	}
	var b strings.Builder
	b.WriteString(dshPatchHeader)
	if s.spec.Model != "" && yamlSafe(s.spec.Model) {
		provider := s.spec.Provider
		if provider == "" {
			provider = "deepseek-official"
		}
		if yamlSafe(provider) {
			fmt.Fprintf(&b, "- id: agent-default-model\n  config:\n    provider: %s\n    model: %s\n", provider, s.spec.Model)
		}
	}
	if s.spec.Provider != "" && yamlSafe(s.spec.Provider) {
		keyEnv := providerAPIKeyEnv(s.spec.Provider)
		if keyEnv != "" {
			fmt.Fprintf(&b, "- id: llm-pi-ai\n  config:\n    providers:\n      %s:\n        apiKeyEnv: %s\n", s.spec.Provider, keyEnv)
		}
	}
	if s.spec.MCPURL != "" && urlSafe(s.spec.MCPURL) {
		fmt.Fprintf(&b, `- insert:
    - id: mcp-platform
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: platform
        transport: streamable-http
        url: %q
        headers:
          Authorization: !!js '`+"`"+`Bearer ${process.env.AG_AGENT_TOKEN}`+"`"+`'
        toolCallTimeoutMs: 60000
`, s.spec.MCPURL)
	}
	return writeFileAtomic(path, []byte(b.String()), 0o600)
}

const dshPatchHeader = "# generated by agent-groups runtime manager; rewritten on every spawn. Do not edit.\n"

var yamlSafeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@/+-]*$`)

func yamlSafe(value string) bool { return len(value) <= 128 && yamlSafeRe.MatchString(value) }

func urlSafe(value string) bool {
	if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		return false
	}
	return !strings.ContainsAny(value, " \t\r\n'\"\\")
}

// providerAPIKeyEnv maps a pi-ai provider route to the environment variable
// that holds its credential (the env var name is referenced by the profile
// patch; the value is inherited by the Host process, never written to disk).
func providerAPIKeyEnv(provider string) string {
	switch provider {
	case "opencode-go":
		return "OPENCODE_GO_API_KEY"
	case "opencode":
		return "OPENCODE_API_KEY"
	case "deepseek", "deepseek-official":
		return "DEEPSEEK_API_KEY"
	case "openai":
		return "OPENAI_API_KEY"
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "google", "gemini":
		return "GEMINI_API_KEY"
	}
	upper := strings.ToUpper(provider)
	upper = strings.NewReplacer("-", "_", ".", "_", "/", "_").Replace(upper)
	if !yamlSafe(upper) {
		return ""
	}
	return upper + "_API_KEY"
}

// hostLogTail returns an actionable (redacted) tail of the Host log for errors.
func hostLogTail(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return ""
	}
	const maxTail = 2048
	offset := info.Size() - maxTail
	if offset < 0 {
		offset = 0
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return ""
	}
	tail := strings.TrimSpace(string(redactSecrets(data)))
	if tail == "" {
		return ""
	}
	return " (dsh log tail: " + tail + ")"
}

var secretRe = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9_-]{6,}|aga_[A-Za-z0-9_-]{6,}|agb_[A-Za-z0-9_-]{6,}|bearer\s+[A-Za-z0-9._~+/-]{8,}|token=[^\s&"']+)`)

// redactSecrets strips likely credentials from logs surfaced in errors.
func redactSecrets(data []byte) []byte {
	return secretRe.ReplaceAll(data, []byte("<redacted>"))
}
