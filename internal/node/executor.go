package node

// M6.3 Node execution plane (D8 §6–§8).
//
// The Executor is the Node-local bridge between the Hub control channel
// (hub.agent.start/deliver/stop/cancel) and the runtime.Manager. It keeps the
// WebSocket read loop non-blocking: every command is queued per agent and
// executed by a FIFO worker, while acks are correlated by command id and kept
// in a small bounded done-cache so retried commands are idempotent across
// reconnects (M6.3 minimal ack semantics; persistent seq/replay is M6.5).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/dshconfig"
	"agent-groups/internal/runtime"
)

const (
	// ackCacheSize bounds how many command acks are remembered for idempotent
	// retries (FIFO eviction). The Hub retries recent command ids only.
	ackCacheSize = 512
	// defaultAgentTokenEnv is the runtime env variable that carries the agent's
	// own MCP token (matches runtime.Manager's default).
	defaultAgentTokenEnv = "AG_AGENT_TOKEN"
	// maxAgentIDLen keeps workspace directory names short.
	maxAgentIDLen = 128
	// maxAckErrorLen caps a sanitized ack error message.
	maxAckErrorLen = 400
)

// ReplyFunc writes one frame back to the Hub connection that carried a
// command. It is connection-scoped: a nil error means the frame was written.
type ReplyFunc func(nodewire.Frame) error

// executorBackend is the subset of *runtime.Manager the Executor needs. It is
// an interface only so tests can inject a blocking/stub manager.
type executorBackend interface {
	Spawn(ctx context.Context, spec runtime.AgentSpec) error
	SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
	Cancel(ctx context.Context, agentID string) error
	Stop(ctx context.Context, agentID string) error
	Events() <-chan runtime.Event
	SessionID(agentID string) string
	RuntimeVersion(agentID string) string
	State(agentID string) (runtime.State, error)
	Agents() []string
	Close() error
}

// Executor runs Hub-dispatched agent commands on this Node through a
// runtime.Manager and exposes the manager's normalized event stream.
type Executor struct {
	backend       executorBackend
	workspaceRoot string
	dataDir       string
	version       string
	log           *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	queues map[string]*agentQueue
	closed bool
	wg     sync.WaitGroup

	done *ackCache
}

// NewExecutor creates the Node execution plane. dataDir is the Node data
// directory (never the Hub's); workspaceRoot is where agent working
// directories are created (<workspaceRoot>/<agentId>, 0700).
func NewExecutor(dataDir, workspaceRoot, version string, logger *slog.Logger) (*Executor, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("node executor: data dir is required")
	}
	if strings.TrimSpace(workspaceRoot) == "" {
		return nil, errors.New("node executor: workspace root is required")
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("node executor: resolve data dir: %w", err)
	}
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("node executor: resolve workspace root: %w", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("node executor: create workspace root: %w", err)
	}
	mgr := runtime.NewManager(runtime.ManagerDeps{
		DataDir: absData,
		Version: version,
		Logger:  logger,
		// W3C traceparent arrives in hub.agent.deliver; the runtime manager
		// echoes it on the turn events it emits so the Hub can join records.
		TraceparentFromContext: traceparentFromContext,
	})
	if err := mgr.Err(); err != nil {
		_ = mgr.Close()
		return nil, fmt.Errorf("node executor: init runtime manager: %w", err)
	}
	return newExecutor(mgr, root, absData, version, logger), nil
}

func newExecutor(backend executorBackend, workspaceRoot, dataDir, version string, logger *slog.Logger) *Executor {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Executor{
		backend:       backend,
		workspaceRoot: workspaceRoot,
		dataDir:       dataDir,
		version:       version,
		log:           logger,
		ctx:           ctx,
		cancel:        cancel,
		queues:        make(map[string]*agentQueue),
		done:          newAckCache(ackCacheSize),
	}
}

// Close stops all agent workers and the underlying runtime manager. It is
// idempotent.
func (e *Executor) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	queues := make([]*agentQueue, 0, len(e.queues))
	for _, q := range e.queues {
		queues = append(queues, q)
	}
	e.mu.Unlock()

	e.cancel()
	for _, q := range queues {
		q.close()
	}
	e.wg.Wait()
	if e.backend != nil {
		return e.backend.Close()
	}
	return nil
}

// Events exposes the runtime manager's normalized event stream for the
// connection-scoped event pump (node.agent.event).
func (e *Executor) Events() <-chan runtime.Event {
	if e == nil || e.backend == nil {
		return nil
	}
	return e.backend.Events()
}

// Snapshot returns the Node-local agent view advertised in node.hello.
// lastAppliedSeq stays 0 in M6.3 (persistent seq is M6.5).
func (e *Executor) Snapshot() []nodewire.AgentSnapshot {
	if e == nil || e.backend == nil {
		return nil
	}
	ids := e.backend.Agents()
	out := make([]nodewire.AgentSnapshot, 0, len(ids))
	for _, agentID := range ids {
		snap := nodewire.AgentSnapshot{
			AgentID:   agentID,
			SessionID: e.backend.SessionID(agentID),
		}
		if state, err := e.backend.State(agentID); err == nil {
			snap.Status = string(state)
		}
		out = append(out, snap)
	}
	return out
}

// StopAll stops every agent known to the runtime manager (used when the Hub
// revokes this node). Stops are best effort; errors are logged.
func (e *Executor) StopAll(ctx context.Context) {
	if e == nil || e.backend == nil {
		return
	}
	for _, agentID := range e.backend.Agents() {
		if err := e.backend.Stop(ctx, agentID); err != nil {
			e.log.Warn("node stop agent failed", "agentId", agentID, "code", runtime.CodeOf(err),
				"error", e.sanitizeError(err.Error(), ""))
		}
	}
}

// Dispatch routes one Hub command frame to the per-agent serial worker. It
// never blocks on Spawn/Send: parsing/enqueue only. Malformed payloads are
// acknowledged immediately with BAD_ARG.
func (e *Executor) Dispatch(frame nodewire.Frame, reply ReplyFunc) {
	switch frame.Type {
	case nodewire.TypeAgentStart:
		var p nodewire.AgentStart
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.start payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		agentID := strings.TrimSpace(p.AgentID)
		if agentID == "" {
			agentID = strings.TrimSpace(p.Spec.AgentID)
		}
		e.enqueue(agentID, commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleStart(ctx, commandID, p)
		})

	case nodewire.TypeAgentDeliver:
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.deliver payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleDeliver(ctx, commandID, p)
		})

	case nodewire.TypeAgentStop:
		var p nodewire.AgentStop
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.stop payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleStop(ctx, commandID, p)
		})

	case nodewire.TypeAgentCancel:
		var p nodewire.AgentCancel
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.cancel payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleCancel(ctx, commandID, p)
		})

	default:
		e.log.Debug("node executor ignoring unknown frame", "type", frame.Type)
	}
}

// ---------------------------------------------------------------------------
// Per-agent FIFO workers
// ---------------------------------------------------------------------------

type executorJob struct {
	commandID string
	reply     ReplyFunc
	run       func(context.Context) nodewire.Ack
}

// agentQueue is an unbounded FIFO fed by the WebSocket read loop and drained
// sequentially by one worker goroutine per agent. Cond-based because the queue
// must never block (or drop) a Dispatch from the read loop.
type agentQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	jobs   []executorJob
	closed bool
}

func newAgentQueue() *agentQueue {
	q := &agentQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *agentQueue) push(job executorJob) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	q.jobs = append(q.jobs, job)
	q.cond.Signal()
	return true
}

func (q *agentQueue) pop() (executorJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.jobs) == 0 && !q.closed {
		q.cond.Wait()
	}
	if q.closed {
		return executorJob{}, false
	}
	job := q.jobs[0]
	q.jobs[0] = executorJob{}
	q.jobs = q.jobs[1:]
	return job, true
}

func (q *agentQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.jobs = nil
	q.cond.Broadcast()
	q.mu.Unlock()
}

func (e *Executor) enqueue(agentID, commandID string, reply ReplyFunc, run func(context.Context) nodewire.Ack) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: runtime.CodeStopped, Error: "node executor is shutting down"})
		return
	}
	q := e.queues[agentID]
	if q == nil {
		q = newAgentQueue()
		e.queues[agentID] = q
		e.wg.Add(1)
		go e.worker(q)
	}
	e.mu.Unlock()
	if !q.push(executorJob{commandID: commandID, reply: reply, run: run}) {
		e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: runtime.CodeStopped, Error: "node executor is shutting down"})
	}
}

func (e *Executor) worker(q *agentQueue) {
	defer e.wg.Done()
	for {
		job, ok := q.pop()
		if !ok {
			return
		}
		// A retried command may have been queued before the first attempt
		// finished: re-check the done cache when the job reaches the head.
		if ack, cached := e.done.get(job.commandID); cached {
			e.reply(job.reply, ack)
			continue
		}
		ack := job.run(e.ctx)
		if ack.CommandID == "" {
			ack.CommandID = job.commandID
		}
		if job.commandID != "" {
			e.done.put(job.commandID, ack)
		}
		e.reply(job.reply, ack)
	}
}

func (e *Executor) reply(reply ReplyFunc, ack nodewire.Ack) {
	if reply == nil {
		return
	}
	payload, err := json.Marshal(ack)
	if err != nil {
		e.log.Warn("node ack encode failed", "commandId", ack.CommandID, "error", err)
		return
	}
	frame := nodewire.Frame{ID: ack.CommandID, Type: nodewire.TypeNodeAck, Payload: payload}
	if err := reply(frame); err != nil {
		e.log.Debug("node ack send failed", "commandId", ack.CommandID, "error", err)
	}
}

// ---------------------------------------------------------------------------
// Command handlers
// ---------------------------------------------------------------------------

func (e *Executor) handleStart(ctx context.Context, commandID string, p nodewire.AgentStart) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	fail := func(code, msg string) nodewire.Ack {
		ack.ErrorCode = code
		ack.Error = msg
		return ack
	}

	agentID := strings.TrimSpace(p.AgentID)
	spec := p.Spec
	specAgentID := strings.TrimSpace(spec.AgentID)
	if agentID == "" {
		agentID = specAgentID
	}
	if agentID == "" {
		return fail(shared.CodeBadArg, "agentId is required")
	}
	if specAgentID != "" && specAgentID != agentID {
		return fail(shared.CodeBadArg, "agentId does not match spec.agentId")
	}
	if err := validateAgentID(agentID); err != nil {
		return fail(shared.CodeBadArg, e.sanitizeError(err.Error(), spec.Token))
	}
	spec.AgentID = agentID

	rspec, code, err := e.runtimeSpec(spec)
	if err != nil {
		if code == "" {
			code = shared.CodeInternal
		}
		e.log.Warn("agent start rejected", "agentId", agentID, "code", code, "commandId", commandID)
		return fail(code, e.sanitizeError(err.Error(), spec.Token))
	}
	if err := e.backend.Spawn(ctx, rspec); err != nil {
		code := ackErrorCode(err, "start")
		e.log.Warn("agent spawn failed", "agentId", agentID, "code", code, "commandId", commandID)
		return fail(code, e.sanitizeError(err.Error(), spec.Token))
	}
	ack.SessionID = e.backend.SessionID(agentID)
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	e.log.Info("agent started", "agentId", agentID, "runtime", rspec.Runtime,
		"sessionId", ack.SessionID, "commandId", commandID)
	return ack
}

func (e *Executor) handleDeliver(ctx context.Context, commandID string, p nodewire.AgentDeliver) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID, DeliveryID: p.DeliveryID, Seq: p.Seq}
	fail := func(code, msg string) nodewire.Ack {
		ack.ErrorCode = code
		ack.Error = msg
		return ack
	}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		return fail(shared.CodeBadArg, err.Error())
	}
	if p.Text == "" {
		return fail(shared.CodeBadArg, "delivery text is required")
	}
	mode := runtime.Mode(strings.TrimSpace(p.Mode))
	if mode == "" {
		mode = runtime.ModeFollowup
	}
	if mode != runtime.ModeSteer && mode != runtime.ModeFollowup {
		return fail(runtime.CodeUnsupportedMode, "unsupported delivery mode")
	}
	requestID := strings.TrimSpace(p.DeliveryID)
	if requestID == "" {
		requestID = commandID
	}
	ctx = withTraceparent(ctx, p.Traceparent)
	applied, err := e.backend.SendWithRequestID(ctx, agentID, p.Text, mode, requestID)
	if err != nil {
		code := ackErrorCode(err, "deliver")
		e.log.Warn("agent deliver failed", "agentId", agentID, "code", code, "deliveryId", p.DeliveryID)
		return fail(code, e.sanitizeError(err.Error(), ""))
	}
	ack.AppliedMode = string(applied)
	ack.SessionID = e.backend.SessionID(agentID)
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	return ack
}

func (e *Executor) handleStop(ctx context.Context, commandID string, p nodewire.AgentStop) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		ack.ErrorCode = shared.CodeBadArg
		ack.Error = err.Error()
		return ack
	}
	if err := e.backend.Stop(ctx, agentID); err != nil {
		ack.ErrorCode = ackErrorCode(err, "stop")
		ack.Error = e.sanitizeError(err.Error(), "")
		e.log.Warn("agent stop failed", "agentId", agentID, "code", ack.ErrorCode)
		return ack
	}
	ack.SessionID = e.backend.SessionID(agentID)
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	return ack
}

func (e *Executor) handleCancel(ctx context.Context, commandID string, p nodewire.AgentCancel) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		ack.ErrorCode = shared.CodeBadArg
		ack.Error = err.Error()
		return ack
	}
	if err := e.backend.Cancel(ctx, agentID); err != nil {
		ack.ErrorCode = ackErrorCode(err, "cancel")
		ack.Error = e.sanitizeError(err.Error(), "")
		e.log.Warn("agent cancel failed", "agentId", agentID, "code", ack.ErrorCode)
		return ack
	}
	ack.SessionID = e.backend.SessionID(agentID)
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	return ack
}

// runtimeSpec explicitly rebuilds the runtime.AgentSpec from the wire DTO.
// Only the Node knows local paths: Cwd is <workspaceRoot>/<agentId> (created
// 0700), WorktreePath is intentionally empty and Env carries only the agent's
// own MCP token. Branch is guidance metadata, never a worktree path.
func (e *Executor) runtimeSpec(w nodewire.AgentSpec) (runtime.AgentSpec, string, error) {
	if err := validateAgentID(w.AgentID); err != nil {
		return runtime.AgentSpec{}, shared.CodeBadArg, err
	}
	if strings.TrimSpace(w.Runtime) == "" {
		return runtime.AgentSpec{}, shared.CodeBadArg, errors.New("spec.runtime is required")
	}
	if w.Runtime == shared.RuntimeDSH && (strings.TrimSpace(w.Model) == "" || strings.TrimSpace(w.Provider) == "") {
		defaults := dshconfig.Read()
		if strings.TrimSpace(w.Model) == "" {
			w.Model = strings.TrimSpace(defaults.Model)
		}
		if strings.TrimSpace(w.Provider) == "" {
			w.Provider = strings.TrimSpace(defaults.Provider)
		}
		if w.Model == "" || w.Provider == "" {
			return runtime.AgentSpec{}, shared.CodeRuntimeConfigRequired,
				errors.New("runtime dsh requires model and provider (configure the agent or the node's local DSH default model)")
		}
	}

	dir, err := e.agentDir(w.AgentID)
	if err != nil {
		return runtime.AgentSpec{}, shared.CodeBadArg, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return runtime.AgentSpec{}, runtime.CodeSpawnFailed, fmt.Errorf("create agent workspace: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		e.log.Debug("agent workspace chmod failed", "agentId", w.AgentID, "error", err)
	}

	tokenEnv := strings.TrimSpace(w.TokenEnv)
	if tokenEnv == "" {
		tokenEnv = defaultAgentTokenEnv
	}
	out := runtime.AgentSpec{
		AgentID:          w.AgentID,
		Runtime:          w.Runtime,
		Model:            w.Model,
		Provider:         w.Provider,
		Cwd:              dir,
		SessionID:        w.SessionID,
		PermissionMode:   w.PermissionMode,
		MCPURL:           w.MCPURL,
		TokenEnv:         tokenEnv,
		Env:              map[string]string{tokenEnv: w.Token},
		Role:             w.Role,
		LeaderID:         w.LeaderID,
		RoleTemplate:     w.RoleTemplate,
		ProjectID:        w.ProjectID,
		MaxNiuma:         w.MaxNiuma,
		WorktreePath:     "",
		Branch:           w.Branch,
		SystemPrompt:     w.SystemPrompt,
		SkillMode:        w.SkillMode,
		Guidance:         w.Guidance,
		TurnTimeoutMs:    w.TurnTimeoutMs,
		FollowupQueueMax: w.FollowupQueueMax,
	}
	if len(w.Skills) > 0 {
		out.Skills = make([]runtime.Skill, 0, len(w.Skills))
		for _, skill := range w.Skills {
			out.Skills = append(out.Skills, runtime.Skill{
				ID:          skill.ID,
				Title:       skill.Title,
				Description: skill.Description,
				Content:     skill.Content,
			})
		}
	}
	return out, "", nil
}

// ---------------------------------------------------------------------------
// Workspace path safety
// ---------------------------------------------------------------------------

// safeAgentIDPattern accepts a single path-safe segment (agent slugs are
// lowercase; legacy/test ids may use uppercase, digits, dot, underscore, dash).
var safeAgentIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// validateAgentID rejects ids that could escape the workspace root.
func validateAgentID(agentID string) error {
	if agentID == "" {
		return errors.New("agentId is required")
	}
	if len(agentID) > maxAgentIDLen {
		return errors.New("agentId is too long")
	}
	if !safeAgentIDPattern.MatchString(agentID) {
		return errors.New("agentId must be a single safe path segment")
	}
	if filepath.Base(agentID) != agentID || filepath.Clean(agentID) != agentID {
		return errors.New("agentId must be a single safe path segment")
	}
	return nil
}

// agentDir resolves <workspaceRoot>/<agentId> and verifies it stays inside the
// workspace root.
func (e *Executor) agentDir(agentID string) (string, error) {
	if err := validateAgentID(agentID); err != nil {
		return "", err
	}
	dir := filepath.Join(e.workspaceRoot, agentID)
	rel, err := filepath.Rel(e.workspaceRoot, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("agent workspace escapes the workspace root")
	}
	return dir, nil
}

// ---------------------------------------------------------------------------
// Ack error mapping / sanitization
// ---------------------------------------------------------------------------

// ackErrorCode maps a runtime error onto the wire ack error code. Unknown
// runtime errors keep their structured code; a missing runtime becomes
// AGENT_NOT_RUNNING so the Hub can render an actionable state.
func ackErrorCode(err error, op string) string {
	if err == nil {
		return ""
	}
	if code := runtime.CodeOf(err); code != "" {
		switch code {
		case runtime.CodeAgentNotFound:
			return shared.CodeAgentNotRunning
		case runtime.CodeNotReady, runtime.CodeStopped:
			if op == "deliver" || op == "cancel" {
				return shared.CodeAgentNotRunning
			}
		}
		return code
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return runtime.CodeDeliverTimeout
	case errors.Is(err, context.Canceled):
		return runtime.CodeStopped
	}
	return shared.CodeInternal
}

var agentTokenPattern = regexp.MustCompile(`aga_[A-Za-z0-9_-]+`)

// sanitizeError returns a single-line, length-bounded error message with the
// agent token and Node-local paths removed. Ack errors go back to the Hub, so
// they must never carry credentials or filesystem layout.
func (e *Executor) sanitizeError(msg, token string) string {
	msg = strings.Join(strings.Fields(msg), " ")
	if token = strings.TrimSpace(token); token != "" {
		msg = strings.ReplaceAll(msg, token, "[redacted]")
	}
	msg = agentTokenPattern.ReplaceAllString(msg, "[redacted]")
	for _, p := range []struct{ path, repl string }{
		{e.workspaceRoot, "<workspace>"},
		{e.dataDir, "<node-data>"},
	} {
		if p.path != "" && p.path != "/" {
			msg = strings.ReplaceAll(msg, p.path, p.repl)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		msg = strings.ReplaceAll(msg, home, "<home>")
	}
	if runes := []rune(msg); len(runes) > maxAckErrorLen {
		msg = string(runes[:maxAckErrorLen]) + "…"
	}
	return msg
}

// ---------------------------------------------------------------------------
// Bounded command-id ack cache
// ---------------------------------------------------------------------------

// ackCache remembers the Ack produced for recent command ids so a Hub retry
// (same commandId) is acknowledged with the original result without running
// the command again. FIFO eviction bounds memory.
type ackCache struct {
	mu    sync.Mutex
	max   int
	items map[string]nodewire.Ack
	order []string
}

func newAckCache(max int) *ackCache {
	if max <= 0 {
		max = ackCacheSize
	}
	return &ackCache{max: max, items: make(map[string]nodewire.Ack)}
}

func (c *ackCache) get(commandID string) (nodewire.Ack, bool) {
	if c == nil || commandID == "" {
		return nodewire.Ack{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ack, ok := c.items[commandID]
	return ack, ok
}

func (c *ackCache) put(commandID string, ack nodewire.Ack) {
	if c == nil || commandID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[commandID]; ok {
		c.items[commandID] = ack
		return
	}
	for len(c.order) >= c.max {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.items, oldest)
	}
	c.items[commandID] = ack
	c.order = append(c.order, commandID)
}

// effectiveCommandID follows the wire rule: the ack commandId is the frame id
// the Hub sent (for deliveries the Hub uses the delivery id). Payload
// commandId is the fallback for frames without an id.
func effectiveCommandID(frameID, payloadCommandID string) string {
	if id := strings.TrimSpace(frameID); id != "" {
		return id
	}
	return strings.TrimSpace(payloadCommandID)
}

// agentEventFromRuntime maps runtime.Event to the wire node.agent.event DTO.
func agentEventFromRuntime(ev runtime.Event) nodewire.AgentEvent {
	return nodewire.AgentEvent{
		AgentID:        ev.AgentID,
		Type:           string(ev.Type),
		TurnID:         ev.TurnID,
		Text:           ev.Text,
		Status:         ev.Status,
		Error:          ev.Error,
		Traceparent:    ev.Traceparent,
		SessionID:      ev.SessionID,
		RuntimeVersion: ev.RuntimeVersion,
	}
}

// traceparentContextKey carries the W3C traceparent from a hub.agent.deliver
// frame into the runtime manager (ManagerDeps.TraceparentFromContext).
type traceparentContextKey struct{}

func withTraceparent(ctx context.Context, traceparent string) context.Context {
	if strings.TrimSpace(traceparent) == "" {
		return ctx
	}
	return context.WithValue(ctx, traceparentContextKey{}, traceparent)
}

func traceparentFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(traceparentContextKey{}).(string)
	return value
}
