package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/names"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/runtime"
)

// CreateLeader creates a leader agent, its per-agent MCP token, its agent config,
// its permanent leader room with boss (+ the cos when it exists) and its
// per-leader shared office room (M7). Returns the raw token once.
func (a *App) CreateLeader(ctx context.Context, in shared.CreateAgentInput) (shared.CreateAgentResult, error) {
	return a.CreateLeaderBy(ctx, shared.BossMemberID, in)
}

// CreateLeaderBy is CreateLeader with an explicit audit actor: "boss" for the
// HTTP API, or the cos id for the agent_create MCP tool. The actor only
// affects audit attribution (delegated_by is derived server-side).
func (a *App) CreateLeaderBy(ctx context.Context, actorID string, in shared.CreateAgentInput) (shared.CreateAgentResult, error) {
	if in.Role == shared.RoleCoS {
		return shared.CreateAgentResult{}, shared.BadArg("role=cos is not allowed; use POST /api/v1/cos")
	}
	if in.Role != "" && in.Role != shared.RoleLeader {
		return shared.CreateAgentResult{}, shared.BadArg("role must be leader|niuma")
	}
	if verr := agents.ValidateCreate(in); verr != nil {
		return shared.CreateAgentResult{}, verr
	}
	actorID = firstNonEmpty(strings.TrimSpace(actorID), shared.BossMemberID)
	now := nowString()
	// task-30/37: the agent id is the slug itself. A client-provided slug (setup
	// preview) is honored when valid and free; otherwise one is generated.
	agentID := strings.TrimSpace(in.Slug)
	if agentID != "" {
		if !names.ValidSlug(agentID) {
			return shared.CreateAgentResult{}, shared.BadArg("slug must match ^[a-z0-9]+(-[a-z0-9]+)*$")
		}
		if agentID == CoSAgentID {
			return shared.CreateAgentResult{}, shared.BadArg("agent id 'cos' is reserved for the cos")
		}
		if _, found, err := a.store.GetAgent(ctx, agentID); err != nil {
			return shared.CreateAgentResult{}, internal(err)
		} else if found {
			return shared.CreateAgentResult{}, shared.Conflict("agent id already exists: " + agentID)
		}
	} else {
		generatedID, idErr := a.newAgentID(ctx)
		if idErr != nil {
			return shared.CreateAgentResult{}, idErr
		}
		agentID = generatedID
	}
	nodeID := strings.TrimSpace(in.NodeID)
	var placementNode shared.Node
	if a.nodeExecution {
		node, nerr := a.resolveNodeForCreate(ctx, nodeID)
		if nerr != nil {
			return shared.CreateAgentResult{}, nerr
		}
		nodeID = node.ID
		placementNode = node
	}
	roomID := id.New("room")
	// M7: every leader owns one shared office room (leader + its niuma only;
	// boss/cos are never members). Niuma are added to it by CreateNiuma.
	officeRoomID := id.New("room")
	displayName := agentDisplayName(in.Name, agentID)
	if len(displayName) > agents.NameMaxLen {
		return shared.CreateAgentResult{}, shared.BadArg("name is too long (derived from slug; pass an explicit name)")
	}

	cfg, cfgErr := agents.DefaultLeaderConfig(in)
	if cfgErr != nil {
		return shared.CreateAgentResult{}, cfgErr
	}
	// Fail fast: a leader whose node does not advertise its effective runtime
	// or reported model cannot ever start (validateNodeForStart would reject it
	// later). Catch it at creation instead of failing on the first message.
	if a.nodeExecution {
		if vErr := validateNodeRuntimeModel(placementNode,
			firstNonEmpty(cfg.Runtime, in.Runtime), firstNonEmpty(cfg.Model, in.Model)); vErr != nil {
			return shared.CreateAgentResult{}, vErr
		}
	}
	// M9: resolve the leader's initial persona (prompt wins; explicit template
	// copies its body; "none" keeps the no-persona baseline; otherwise the
	// default leader template body) and record provenance only.
	if perr := a.applyLeaderCreationPersona(ctx, in, &cfg); perr != nil {
		return shared.CreateAgentResult{}, perr
	}
	// Skills v2: an omitted selection means the repo entries marked
	// defaultSelected (seeded from agents.DefaultLeaderSkillIDs); an explicit
	// empty array stays empty (the human deselected all).
	if len(cfg.Skills) == 0 && !in.SkillsProvided() {
		defaults, derr := a.defaultSkillSelection(ctx)
		if derr != nil {
			return shared.CreateAgentResult{}, internal(derr)
		}
		cfg.Skills = defaults
	}
	normalizedSkills, serr := a.validateSkillSelection(ctx, cfg.Skills)
	if serr != nil {
		return shared.CreateAgentResult{}, serr
	}
	cfg.Skills = normalizedSkills
	if verr := agents.Validate(cfg); verr != nil {
		return shared.CreateAgentResult{}, verr
	}
	cfgRaw := agents.Encode(cfg)

	rawToken, hash, gerr := token.Generate(token.KindAgent)
	if gerr != nil {
		return shared.CreateAgentResult{}, internal(gerr)
	}

	agent := shared.Agent{
		ID:        agentID,
		Role:      shared.RoleLeader,
		Name:      displayName,
		Status:    shared.AgentCreated,
		Runtime:   in.Runtime,
		Model:     in.Model,
		NodeID:    nodeID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	room := shared.Room{
		ID:        roomID,
		Kind:      shared.RoomLeader,
		Title:     displayName + " 直聊",
		Status:    shared.RoomOpen,
		CreatedAt: now,
	}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: roomID, AgentID: agentID, Role: shared.RoleLeader, DisplayName: displayName, JoinedAt: now},
	}
	officeRoom := shared.Room{
		ID:        officeRoomID,
		Kind:      shared.RoomOffice,
		Title:     displayName + " 的办公室",
		Status:    shared.RoomOpen,
		CreatedAt: now,
	}
	officeMembers := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: officeRoomID, AgentID: agentID, Role: shared.RoleLeader, DisplayName: displayName, JoinedAt: now},
	}

	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.CreateAgent(ctx, agent, string(cfgRaw)); err != nil {
			return err
		}
		// M7: new leader rooms automatically include the cos when it
		// already exists (otherwise POST /cos backfills later).
		if sec, hasSec, serr := q.GetAgentByRole(ctx, shared.RoleCoS); serr != nil {
			return serr
		} else if hasSec {
			members = append(members, shared.RoomMember{
				ID: id.New("mbr"), RoomID: roomID, AgentID: sec.ID,
				Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now,
			})
		}
		if err := q.CreateRoom(ctx, room, members); err != nil {
			return err
		}
		if err := q.CreateRoom(ctx, officeRoom, officeMembers); err != nil {
			return err
		}
		if err := q.ReplaceAgentToken(ctx, agentID, hash, now); err != nil {
			return err
		}
		// Site: a new leader starts sited in its leader room. Boss has no site.
		if err := q.SetSite(ctx, agentID, roomID, now); err != nil {
			return err
		}
		return a.auditWith(ctx, q, actorID, "agent.create", agentID, "", "",
			map[string]any{"role": shared.RoleLeader, "runtime": cfg.Runtime, "model": cfg.Model, "roleTemplate": cfg.RoleTemplate, "nodeId": nodeID, "roomId": roomID, "officeRoomId": officeRoomID})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.CreateAgentResult{}, e
		}
		if sqlite.IsUniqueViolation(err) {
			return shared.CreateAgentResult{}, shared.Conflict("agent id already exists: " + agentID)
		}
		return shared.CreateAgentResult{}, internal(err)
	}

	if err := a.writeAgentFile(agent, rawToken); err != nil {
		return shared.CreateAgentResult{}, internal(err)
	}
	a.publish("agent.status", map[string]any{"agent": agent, "reason": "created"})
	a.gitTrigger("onboarding", agent.Name)
	return shared.CreateAgentResult{Agent: agent, Token: rawToken, RoomID: roomID, Config: cfgRaw}, nil
}

// newAgentID returns a globally unique slug id for a new agent (task-30). It
// checks the current agent ids and retries on collision inside the generator.
func (a *App) newAgentID(ctx context.Context) (string, error) {
	list, err := a.store.ListAgents(ctx)
	if err != nil {
		return "", internal(err)
	}
	taken := make([]string, 0, len(list))
	for _, agent := range list {
		taken = append(taken, agent.ID)
	}
	return names.New(func() []string { return taken }).Next(), nil
}

// agentDisplayName returns the requested display name or the title-cased slug.
func agentDisplayName(provided, slug string) string {
	if name := strings.TrimSpace(provided); name != "" {
		return name
	}
	return names.DisplayName(slug)
}

// ListAgents implements GET /api/v1/agents. Each leader carries its permanent
// direct room id so the UI does not need an N+1 /rooms call.
func (a *App) ListAgents(ctx context.Context) ([]shared.Agent, error) {
	list, err := a.store.ListAgents(ctx)
	if err != nil {
		return nil, internal(err)
	}
	for i := range list {
		list[i] = a.decorateAgent(ctx, list[i])
	}
	return list, nil
}

// GetAgentDetail implements GET /api/v1/agents/{id}.
func (a *App) GetAgentDetail(ctx context.Context, agentID string) (shared.AgentDetail, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	if !found {
		return shared.AgentDetail{}, mapNotFound("agent not found")
	}
	cfg, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	agent = a.decorateAgent(ctx, agent)
	detail := shared.AgentDetail{Agent: agent, Config: cfg, RoomID: agent.RoomID,
		CurrentRoomID: agent.CurrentRoomID, CurrentRoom: agent.CurrentRoom,
		ProcessState: agent.ProcessState, SessionState: agent.SessionState,
		NodeStatus: agent.NodeStatus, NodeName: agent.NodeName}
	// M6.3b F11: AgentDetail.Workspace/Worktree/Branch are legacy read-only
	// shape fields; the hub no longer manages a workspace/worktree, so they
	// stay empty (omitted on the wire).
	if agent.EffectiveConfig != nil {
		detail.EffectiveConfig = agent.EffectiveConfig
	}
	if len(agent.Inherited) > 0 {
		detail.Inherited = agent.Inherited
	}
	return detail, nil
}

// errNiumaQuotaExceeded rolls back the atomic max_niuma check paired with the
// starting status transition in startAgent when the leader has no free slot.
var errNiumaQuotaExceeded = errors.New("max_niuma reached")

// StartAgent spawns the runtime for an agent (M1) and updates its status.
func (a *App) StartAgent(ctx context.Context, agentID string) (shared.Agent, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	return a.startAgent(ctx, agentID, recoveryActionRetry, false)
}

// startBeforeStatusHook is a test-only seam invoked right before startAgent
// writes status=starting; nil in production.
var startBeforeStatusHook func(agentID string)

// startAgent is the shared start path for /start, retry, restart and
// reset-session. attemptFromStopped forces the caller's recovery action to be
// recorded even when the intermediate status is stopped (restart/retry after
// stopping an errored agent). Callers must hold the per-agent lifecycle lock.
func (a *App) startAgent(ctx context.Context, agentID, recoveryAction string, attemptFromStopped bool) (shared.Agent, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, mapNotFound("agent not found")
	}
	if agent.Status == shared.AgentArchived {
		return shared.Agent{}, shared.Conflict("agent is archived")
	}
	if agent.Status == shared.AgentIdle || agent.Status == shared.AgentRunning {
		return agent, nil
	}
	// A stalled agent whose node process is already active (for example an
	// implicit delivery/reconciler auto-wake just completed) must not be
	// spawned a second time: converge it to idle like an idempotent start.
	if agent.Status == shared.AgentStalled && a.nodeExecution && a.broker != nil && a.broker.agentProcessActive(agentID) {
		now := nowString()
		moved, uerr := a.store.UpdateAgentStatusFrom(ctx, agentID, shared.AgentIdle, "", now, []string{shared.AgentStalled})
		if uerr != nil {
			return shared.Agent{}, internal(uerr)
		}
		if moved {
			a.updateLastErrorForStatus(ctx, agentID, shared.AgentIdle,
				runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentIdle}, "")
			if recoveryAction != "" {
				a.recordRecoveryAttempt(ctx, agentID, recoveryAction, recoveryResultOK, true)
			}
			a.publishAgentStatus(ctx, agentID, "started")
			a.scheduleNoticeCheck(ctx, agentID)
			// A queued when-idle restart still applies to the converged process
			// (its active process may predate a config change); run it async
			// after this call releases the lifecycle lock.
			a.triggerPendingRestart(ctx, agentID)
			agent.Status = shared.AgentIdle
			agent.UpdatedAt = now
			return agent, nil
		}
		current, found, gerr := a.store.GetAgent(ctx, agentID)
		if gerr != nil {
			return shared.Agent{}, internal(gerr)
		}
		if !found {
			return shared.Agent{}, mapNotFound("agent not found")
		}
		if current.Status == shared.AgentArchived {
			return shared.Agent{}, shared.Conflict("agent is archived").
				WithHint("archived agents cannot be started; create a new agent instead")
		}
		if current.Status == shared.AgentIdle || current.Status == shared.AgentRunning {
			return current, nil
		}
		agent = current
	}
	hasOpenEpisode := a.hasUnresolvedErrorEpisode(ctx, agentID)
	recovering := agent.Status == shared.AgentError || attemptFromStopped || hasOpenEpisode
	failPreStart := func(err error) (shared.Agent, error) {
		if recovering && err != nil {
			code := errorCodeOf(err)
			msg := strings.TrimSpace(err.Error())
			if msg == "" {
				msg = "agent start failed"
			}
			// A retry/restart stopped an errored agent before validation; on a
			// pre-start failure restore status=error and publish so failed
			// recovery stays visibly errored (never stranded as stopped). Only
			// transition from stopped/error so a concurrent archive/stop is not
			// overwritten.
			restored, uerr := a.store.UpdateAgentStatusFrom(ctx, agentID, shared.AgentError, "", nowString(),
				[]string{shared.AgentStopped, shared.AgentError})
			if uerr != nil {
				a.log.Warn("restore agent error status failed", "agentId", agentID, "error", uerr)
			} else if restored {
				a.setLastErrorWithCode(agentID, msg, code)
				a.recordRecoveryFailure(ctx, agentID, msg, code)
				a.recordRecoveryAttempt(ctx, agentID, recoveryAction, recoveryResultFailed, false)
				a.publishAgentStatus(ctx, agentID, "start failed")
			}
		}
		return shared.Agent{}, err
	}

	// max_niuma caps concurrently running niuma processes per leader (boss
	// ruling 2026-12-19). Restarting a stopped/errored niuma must not push the
	// leader over the limit either; the niuma being started is excluded from
	// the count. Leaders themselves are not capped here.
	//
	// This early check is only a fast fail; the authoritative check runs in
	// the same immediate transaction as the starting transition below, so
	// concurrent starts can never both take the last slot.
	niumaQuotaChecked := false
	niumaQuotaMax := 0
	if agent.Role == shared.RoleNiuma && agent.LeaderID != "" {
		leader, lfound, lerr := a.store.GetAgent(ctx, agent.LeaderID)
		if lerr != nil {
			return failPreStart(internal(lerr))
		}
		if lfound && leader.Role == shared.RoleLeader {
			leaderEff, _, _, derr := a.effectiveConfigFor(ctx, leader)
			if derr != nil {
				return failPreStart(derr)
			}
			niumaQuotaChecked = true
			niumaQuotaMax = leaderEff.MaxNiuma
			count, cerr := a.activeNiumaCount(ctx, agent.LeaderID, agent.ID)
			if cerr != nil {
				return failPreStart(internal(cerr))
			}
			if count >= niumaQuotaMax {
				return failPreStart(maxNiumaReached(niumaQuotaMax))
			}
		}
	}

	// M6.3 placement check: before the hub writes "starting", the target node
	// must be online and advertise the agent's effective runtime. Injected
	// in-process runtime tests (nodeExecution=false) skip this block.
	if a.nodeExecution {
		eff, _, _, derr := a.effectiveConfigFor(ctx, agent)
		if derr != nil {
			return failPreStart(derr)
		}
		targetRuntime := firstNonEmpty(eff.Runtime, agent.Runtime)
		node, nerr := a.validateNodeForStart(ctx, agent, targetRuntime)
		if nerr != nil {
			return failPreStart(nerr)
		}
		if agent.NodeID == "" {
			// Pin legacy rows (created before placement) to the resolved default
			// so broker routing does not drift between calls.
			if err := a.store.UpdateAgentNode(ctx, agent.ID, node.ID, nowString()); err != nil {
				return failPreStart(internal(err))
			}
			agent.NodeID = node.ID
		}
	}

	// M6.3b F11: the hub no longer prepares a workspace/worktree before Spawn;
	// the node owns the local per-agent working directory. Missing DSH
	// model/provider values are forwarded as-is and resolved by the node from
	// its own local DSH config — the hub never fills execution defaults from
	// its local dshconfig. If the node has no default either, it acks
	// RUNTIME_CONFIG_REQUIRED and Spawn surfaces that error here.
	spec, serr := a.buildAgentSpec(ctx, agent)
	if serr != nil {
		return failPreStart(serr)
	}
	// 8-T3: the Spawn injected the current effective instructions/skills;
	// seed the delivered version after successful Start (never on failure).
	finishStarted := func(started shared.Agent) (shared.Agent, error) {
		a.recordDeliveredInstructionVersion(agentID, spec.InstructionDigest)
		a.clearLastError(agentID)
		started.LastError, started.LastErrorKind, started.LastErrorCode, started.LastErrorAt = "", "", "", ""
		if recoveryAction != "" {
			a.recordRecoveryAttempt(ctx, agentID, recoveryAction, recoveryResultOK, true)
		}
		a.publishAgentStatus(ctx, agentID, "started")
		a.scheduleNoticeCheck(ctx, agentID)
		// A "restart when idle" request that arrived while this start was in
		// flight is a real queued intent: apply it now that the agent is idle
		// (async; the lifecycle lock is still held here for a moment).
		a.triggerPendingRestart(ctx, agentID)
		return started, nil
	}
	now := nowString()
	if startBeforeStatusHook != nil {
		startBeforeStatusHook(agentID)
	}
	moved := false
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		m, uerr := q.UpdateAgentStatusFrom(ctx, agentID, shared.AgentStarting, "", now, []string{agent.Status})
		if uerr != nil {
			return uerr
		}
		if !m {
			return nil
		}
		// Atomic max_niuma reservation: roll back the status transition when
		// the leader has no slot left (this niuma excluded from the count).
		if niumaQuotaChecked {
			count, cerr := activeNiumaCountQ(ctx, q, agent.LeaderID, agent.ID)
			if cerr != nil {
				return cerr
			}
			if count >= niumaQuotaMax {
				return errNiumaQuotaExceeded
			}
		}
		moved = true
		return nil
	})
	if err != nil {
		if errors.Is(err, errNiumaQuotaExceeded) {
			return failPreStart(maxNiumaReached(niumaQuotaMax))
		}
		return failPreStart(internal(err))
	}
	if !moved {
		current, found, gerr := a.store.GetAgent(ctx, agentID)
		if gerr != nil {
			return failPreStart(internal(gerr))
		}
		if !found {
			return failPreStart(mapNotFound("agent not found"))
		}
		if current.Status == shared.AgentIdle || current.Status == shared.AgentRunning {
			// A ready event / another start already brought the agent up while
			// this start was in pre-flight: treat it as the same idempotent
			// success as the post-Spawn ready-already-arrived branch.
			return finishStarted(current)
		}
		if current.Status == shared.AgentArchived {
			return failPreStart(shared.Conflict("agent is archived").
				WithHint("archived agents cannot be started; create a new agent instead"))
		}
		return failPreStart(shared.Conflict("agent is " + current.Status + "; start did not apply"))
	}
	// This start applies the latest config itself, so it consumes a pending
	// when-idle intent queued before the Spawn. A request arriving during the
	// Spawn is recorded after this clear and is triggered by finishStarted once
	// the agent is idle.
	a.clearPendingRestart(ctx, agentID)
	if err := a.runtime.Spawn(ctx, spec); err != nil {
		code := errorCodeOf(err)
		msg := strings.TrimSpace(err.Error())
		if msg == "" {
			msg = "runtime spawn failed"
		}
		a.log.Warn("agent spawn failed", "agentId", agentID, "error", err, "errorCode", code)
		// Only a still-starting row may move to error: never overwrite a
		// concurrent stop/archive or an error already recorded by a runtime event.
		failed, ferr := a.store.UpdateAgentStatusFrom(ctx, agentID, shared.AgentError, "", nowString(), []string{shared.AgentStarting})
		if ferr != nil {
			a.log.Warn("update agent status error failed", "agentId", agentID, "error", ferr)
		}
		if failed {
			a.setLastErrorWithCode(agentID, msg, code)
			if recovering {
				a.recordRecoveryFailure(ctx, agentID, msg, code)
				a.recordRecoveryAttempt(ctx, agentID, recoveryAction, recoveryResultFailed, false)
			} else {
				a.recordErrorEpisode(ctx, agentID, msg, code)
			}
			a.publishAgentStatus(ctx, agentID, "spawn failed")
		} else {
			a.log.Warn("spawn failure not applied: agent status changed concurrently", "agentId", agentID)
			// A runtime EventFatal may already have moved starting->error and
			// opened the episode before this failure returned; count this
			// recovery attempt without duplicating lastError/episode/notice.
			if current, found, gerr := a.store.GetAgent(ctx, agentID); gerr == nil && found && current.Status == shared.AgentError {
				a.recordRecoveryAttempt(ctx, agentID, recoveryAction, recoveryResultFailed, false)
			}
		}
		if e, ok := shared.AsError(err); ok {
			return shared.Agent{}, e
		}
		return shared.Agent{}, shared.NewError(shared.CodeRuntimeUnavailable, "spawn runtime: "+err.Error())
	}

	startedAt := nowString()
	moved, uerr := a.store.UpdateAgentStatusFrom(ctx, agentID, shared.AgentIdle, "", startedAt, []string{shared.AgentStarting})
	if uerr != nil {
		return shared.Agent{}, internal(uerr)
	}
	if !moved {
		// The ready event may have already moved starting->idle/running; accept
		// that. Any other state (notably archived/stopped/error) must never be
		// overwritten by a late start completion.
		current, found, gerr := a.store.GetAgent(ctx, agentID)
		if gerr != nil {
			return shared.Agent{}, internal(gerr)
		}
		if !found {
			return shared.Agent{}, mapNotFound("agent not found")
		}
		switch current.Status {
		case shared.AgentIdle, shared.AgentRunning:
			agent = current
		case shared.AgentArchived:
			return shared.Agent{}, shared.Conflict("agent is archived").
				WithHint("archived agents cannot be started; create a new agent instead")
		default:
			return shared.Agent{}, shared.Conflict("agent is " + current.Status + "; start did not complete").
				WithHint("check the agent status and start/restart it explicitly")
		}
	} else {
		agent.Status = shared.AgentIdle
		agent.UpdatedAt = startedAt
	}
	return finishStarted(agent)
}

// StopAgent stops the agent runtime and marks the agent stopped (M1).
func (a *App) StopAgent(ctx context.Context, agentID string) (shared.Agent, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	return a.stopAgentLocked(ctx, agentID)
}

// stopAgentLocked is StopAgent under the caller-held per-agent lifecycle lock.
func (a *App) stopAgentLocked(ctx context.Context, agentID string) (shared.Agent, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, mapNotFound("agent not found")
	}
	if agent.Status == shared.AgentArchived {
		return shared.Agent{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be stopped; create a new agent instead")
	}
	// An explicit stop (direct or inside restart/reset/retry) consumes any
	// queued "restart when idle" intent; clear on every exit so a queue set
	// while the runtime stop was in flight cannot revive a stopped agent. The
	// deferred clear runs under the lifecycle lock.
	defer a.clearPendingRestart(ctx, agentID)
	if err := a.runtime.Stop(ctx, agentID); err != nil && !isStopIdempotentError(err) {
		a.log.Warn("runtime stop failed", "agentId", agentID, "error", err)
		if se, ok := shared.AsError(err); ok {
			return shared.Agent{}, se
		}
		return shared.Agent{}, shared.NewError(shared.CodeRuntimeUnavailable, "stop runtime: "+err.Error())
	}
	now := nowString()
	moved, uerr := a.store.UpdateAgentStatusFrom(ctx, agentID, shared.AgentStopped, "", now, agents.AllowedFrom(shared.AgentStopped))
	if uerr != nil {
		return shared.Agent{}, internal(uerr)
	}
	if !moved {
		current, found, gerr := a.store.GetAgent(ctx, agentID)
		if gerr != nil {
			return shared.Agent{}, internal(gerr)
		}
		if !found {
			return shared.Agent{}, mapNotFound("agent not found")
		}
		if current.Status == shared.AgentArchived {
			return shared.Agent{}, shared.Conflict("agent is archived").
				WithHint("archived agents cannot be stopped; create a new agent instead")
		}
		return shared.Agent{}, shared.Conflict("agent is " + current.Status + "; stop did not apply")
	}
	agent.Status = shared.AgentStopped
	agent.UpdatedAt = now
	a.publishAgentStatus(ctx, agentID, "stopped")
	return agent, nil
}

// stopRuntimeCodeStopped mirrors the runtime/node "STOPPED" error code.
const stopRuntimeCodeStopped = "STOPPED"

// isStopIdempotentError reports runtime/node stop failures that mean the agent
// is already not running. Those satisfy the desired stopped state; any other
// error (offline node, ack timeout, process still alive) is a failed stop.
func isStopIdempotentError(err error) bool {
	if err == nil {
		return false
	}
	se, ok := shared.AsError(err)
	if !ok {
		return false
	}
	switch se.Code {
	case shared.CodeAgentNotRunning, stopRuntimeCodeStopped:
		return true
	}
	return false
}

// effectiveRuntimeModelForConfig resolves the runtime/model a config would
// yield for agent, matching buildAgentSpec: niuma resolve through
// EffectiveNiuma (leader inheritance), leaders/CoS through EffectiveLeader,
// and rowRuntime/rowModel are the agent-row fallback values (before or after
// an update, depending on what is being validated).
func (a *App) effectiveRuntimeModelForConfig(ctx context.Context, agent shared.Agent, cfg agents.Config, rowRuntime, rowModel string) (string, string, *shared.Error) {
	var eff agents.Effective
	if agent.Role == shared.RoleNiuma && agent.LeaderID != "" {
		leaderCfg, lerr := a.loadAgentConfig(ctx, agent.LeaderID)
		if lerr != nil {
			return "", "", lerr
		}
		eff = agents.EffectiveNiuma(leaderCfg, cfg)
	} else {
		eff = agents.EffectiveLeader(cfg)
	}
	return firstNonEmpty(eff.Runtime, rowRuntime), firstNonEmpty(eff.Model, rowModel), nil
}

// UpdateAgentConfig implements PATCH /api/v1/agents/{id}/config. The body is a
// JSON merge-patch applied to the agent config; top-level runtime/model changes
// are mirrored onto the agents row (effective on the next turn, D3 §3.2).
func (a *App) UpdateAgentConfig(ctx context.Context, agentID string, patch json.RawMessage) (shared.AgentDetail, error) {
	return a.UpdateAgentConfigBy(ctx, shared.BossMemberID, agentID, patch)
}

// UpdateAgentConfigBy is UpdateAgentConfig with an explicit audit actor (boss
// over HTTP, or the cos via the agent_update MCP tool). When the runtime
// changes the persisted session id is cleared so the next start opens a new
// session (M7: 切 runtime 清 session).
func (a *App) UpdateAgentConfigBy(ctx context.Context, actorID, agentID string, patch json.RawMessage) (shared.AgentDetail, error) {
	actorID = firstNonEmpty(strings.TrimSpace(actorID), shared.BossMemberID)
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	if !found {
		return shared.AgentDetail{}, mapNotFound("agent not found")
	}
	if len(patch) == 0 {
		return shared.AgentDetail{}, shared.BadArg("config patch is required")
	}
	var p map[string]json.RawMessage
	if err := json.Unmarshal(patch, &p); err != nil {
		return shared.AgentDetail{}, shared.BadArg("config patch must be a JSON object")
	}
	if raw, ok := p["runtime"]; ok {
		var rt string
		if json.Unmarshal(raw, &rt) == nil && rt != "" && !shared.IsRuntime(rt) {
			return shared.AgentDetail{}, shared.BadArg("unsupported runtime " + rt)
		}
	}
	// name is an agents-row field, not agent config. Extract it and strip it
	// from the config merge patch so it is never persisted as an unknown key.
	rawName, hasName := p["name"]
	delete(p, "name")
	// M6.3 placement: nodeId is an agents-row field, not agent config. Strip it
	// from the merge patch; changing it is only allowed before the first start.
	changedNodeID := ""
	var targetNode shared.Node
	targetNodeResolved := false
	if rawNode, ok := p["nodeId"]; ok {
		var requested string
		if err := json.Unmarshal(rawNode, &requested); err != nil {
			return shared.AgentDetail{}, shared.BadArg("nodeId must be a string")
		}
		requested = strings.TrimSpace(requested)
		if a.nodeExecution {
			if requested == "" {
				resolved, derr := a.defaultNodeID(ctx)
				if derr != nil {
					return shared.AgentDetail{}, derr
				}
				requested = resolved
			}
			if requested != agent.NodeID {
				if agent.Status != shared.AgentCreated {
					return shared.AgentDetail{}, shared.NewError(shared.CodeNodeImmutable,
						"node cannot be changed after the agent has started").
						WithHint("stop or recreate the agent on the target node; running agents keep their node")
				}
				node, nerr := a.resolveNodeForCreate(ctx, requested)
				if nerr != nil {
					return shared.AgentDetail{}, nerr
				}
				if node.ID != agent.NodeID {
					changedNodeID = node.ID
					targetNode = node
					targetNodeResolved = true
				}
			}
		} else if requested != "" && requested != agent.NodeID {
			return shared.AgentDetail{}, shared.NewError(shared.CodeNodeImmutable,
				"node cannot be changed when using an in-process runtime")
		}
		delete(p, "nodeId")
	}
	configPatch, merr := json.Marshal(p)
	if merr != nil {
		return shared.AgentDetail{}, internal(merr)
	}
	before, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	after, cerr := agents.MergeConfig(before, configPatch)
	if cerr != nil {
		return shared.AgentDetail{}, cerr
	}
	mergedCfg, derr := agents.Decode(after)
	if derr != nil {
		return shared.AgentDetail{}, derr
	}
	if _, ok := p["skills"]; ok {
		normalized, serr := a.validateSkillSelection(ctx, mergedCfg.Skills)
		if serr != nil {
			return shared.AgentDetail{}, serr
		}
		mergedCfg.Skills = normalized
		skillsPatch, merr := json.Marshal(map[string]any{"skills": mergedCfg.Skills})
		if merr != nil {
			return shared.AgentDetail{}, internal(merr)
		}
		// Merge only the normalized skills selection so unknown legacy fields
		// already stored in the config are not dropped.
		after, cerr = agents.MergeConfig(after, skillsPatch)
		if cerr != nil {
			return shared.AgentDetail{}, cerr
		}
	}
	if verr := agents.Validate(mergedCfg); verr != nil {
		return shared.AgentDetail{}, verr
	}
	now := nowString()
	newName := agent.Name
	if hasName {
		var n string
		if json.Unmarshal(rawName, &n) == nil && strings.TrimSpace(n) != "" {
			newName = strings.TrimSpace(n)
		}
	}
	newRuntime, newModel := agent.Runtime, agent.Model
	if mergedCfg.Runtime != "" {
		newRuntime = mergedCfg.Runtime
	}
	if mergedCfg.Model != "" {
		newModel = mergedCfg.Model
	}
	runtimeChanged := newRuntime != agent.Runtime
	if a.nodeExecution {
		beforeCfg, berr := agents.Decode(before)
		if berr != nil {
			return shared.AgentDetail{}, berr
		}
		oldEffRuntime, oldEffModel, effErr := a.effectiveRuntimeModelForConfig(ctx, agent, beforeCfg, agent.Runtime, agent.Model)
		if effErr != nil {
			return shared.AgentDetail{}, effErr
		}
		effRuntime, effModel, effErr := a.effectiveRuntimeModelForConfig(ctx, agent, mergedCfg, newRuntime, newModel)
		if effErr != nil {
			return shared.AgentDetail{}, effErr
		}
		if changedNodeID != "" || oldEffRuntime != effRuntime || oldEffModel != effModel {
			if !targetNodeResolved {
				node, nerr := a.resolveNodeForCreate(ctx, agent.NodeID)
				if nerr != nil {
					return shared.AgentDetail{}, nerr
				}
				targetNode = node
			}
			if vErr := validateNodeRuntimeModel(targetNode, effRuntime, effModel); vErr != nil {
				return shared.AgentDetail{}, vErr
			}
		}
	}
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.PutAgentConfig(ctx, agentID, string(after), actorID, string(before), string(after), now); err != nil {
			return err
		}
		if newRuntime != agent.Runtime || newModel != agent.Model {
			if err := q.UpdateAgentRuntimeModel(ctx, agentID, newRuntime, newModel, now); err != nil {
				return err
			}
		}
		// M7: switching runtime invalidates the old runtime session.
		if runtimeChanged {
			if err := q.SetAgentSession(ctx, agentID, "", now); err != nil {
				return err
			}
		}
		if newName != agent.Name {
			if err := q.UpdateAgentName(ctx, agentID, newName, now); err != nil {
				return err
			}
			// Keep every room membership row in sync (the cos is a member
			// of many rooms: boss room, leader rooms, team office rooms).
			if memberRooms, rerr := q.ListRoomsByAgent(ctx, agentID); rerr == nil {
				for _, room := range memberRooms {
					if err := q.UpdateRoomMemberDisplayName(ctx, room.ID, agentID, newName); err != nil {
						return err
					}
				}
			}
		}
		if changedNodeID != "" {
			if err := q.UpdateAgentNode(ctx, agentID, changedNodeID, now); err != nil {
				return err
			}
			if err := a.auditWith(ctx, q, actorID, "agent.node", agentID, "", "",
				map[string]any{"from": agent.NodeID, "to": changedNodeID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	// The in-memory session cache is not covered by the DB transaction: drop it
	// too so a later auto-wake cannot resurrect the old runtime's session id.
	if runtimeChanged && a.runtime != nil {
		a.runtime.ForgetSession(agentID)
	}
	if newRuntime != agent.Runtime || newModel != agent.Model {
		a.recordSwitchModelAttempt(ctx, actorID, agent, agent.Runtime, agent.Model, newRuntime, newModel)
	}
	detail, detailErr := a.GetAgentDetail(ctx, agentID)
	if detailErr != nil {
		return shared.AgentDetail{}, detailErr
	}
	// 8-T3: skill/instruction changes are saved only here; running agents pick
	// them up on the next delivery refresh, without Stop→Start or interrupting
	// the current turn.
	return detail, nil
}

func (a *App) publishAgentStatus(ctx context.Context, agentID, reason string) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return
	}
	// Any non-running terminal/idle status always clears the ephemeral working
	// indicator (stop, archive/delete, node revoke, reconcile, spawn failure).
	if agent.Status != shared.AgentRunning {
		a.agentWorkingStopped(agentID, reason)
	}
	a.publish("agent.status", map[string]any{"agent": agent, "reason": reason})
}

func stringField(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	v, ok := m[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return ""
	}
	return s
}
