package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/runtime"
)

// CreateLeader creates a leader agent, its per-agent MCP token, its agent config
// and its permanent direct room with boss (M1). Returns the raw token once.
func (a *App) CreateLeader(ctx context.Context, in shared.CreateAgentInput) (shared.CreateAgentResult, error) {
	if verr := agents.ValidateCreate(in); verr != nil {
		return shared.CreateAgentResult{}, verr
	}
	now := nowString()
	agentID := id.New("ag")
	roomID := id.New("room")

	defaultConfig := map[string]any{
		"role":    shared.RoleLeader,
		"runtime": in.Runtime,
		"model":   in.Model,
	}
	baseRaw, _ := json.Marshal(defaultConfig)
	cfg, cerr := agents.MergeConfig(baseRaw, in.Config)
	if cerr != nil {
		return shared.CreateAgentResult{}, cerr
	}

	rawToken, hash := token.Generate(token.KindAgent)

	agent := shared.Agent{
		ID:        agentID,
		Role:      shared.RoleLeader,
		Name:      in.Name,
		Status:    shared.AgentCreated,
		Runtime:   in.Runtime,
		Model:     in.Model,
		CreatedAt: now,
		UpdatedAt: now,
	}
	room := shared.Room{
		ID:        roomID,
		Kind:      shared.RoomDirect,
		Title:     in.Name + " 直聊",
		Status:    shared.RoomOpen,
		CreatedAt: now,
	}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: roomID, AgentID: agentID, Role: shared.RoleLeader, DisplayName: in.Name, JoinedAt: now},
	}

	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.CreateAgent(ctx, agent, string(cfg)); err != nil {
			return err
		}
		if err := q.CreateRoom(ctx, room, members); err != nil {
			return err
		}
		if err := q.ReplaceAgentToken(ctx, agentID, hash, now); err != nil {
			return err
		}
		return q.InsertAudit(ctx, "boss", "agent.create", agentID,
			jsonString(map[string]any{"role": shared.RoleLeader, "runtime": in.Runtime, "model": in.Model}), now)
	})
	if err != nil {
		return shared.CreateAgentResult{}, internal(err)
	}

	if err := a.writeAgentFile(agent, rawToken); err != nil {
		return shared.CreateAgentResult{}, internal(err)
	}
	a.publish("agent.status", map[string]any{"agent": agent, "reason": "created"})
	a.gitTrigger("onboarding", agent.Name)
	return shared.CreateAgentResult{Agent: agent, Token: rawToken, RoomID: roomID}, nil
}

// ListAgents implements GET /api/v1/agents. Each leader carries its permanent
// direct room id so the UI does not need an N+1 /rooms call.
func (a *App) ListAgents(ctx context.Context) ([]shared.Agent, error) {
	list, err := a.store.ListAgents(ctx)
	if err != nil {
		return nil, internal(err)
	}
	for i := range list {
		if room, ok, err := a.store.DirectRoomForAgent(ctx, list[i].ID); err == nil && ok {
			list[i].RoomID = room.ID
		}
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
	detail := shared.AgentDetail{Agent: agent, Config: cfg}
	if room, ok, rerr := a.store.DirectRoomForAgent(ctx, agentID); rerr == nil && ok {
		detail.RoomID = room.ID
	}
	return detail, nil
}

// StartAgent spawns the runtime for an agent (M1) and updates its status.
func (a *App) StartAgent(ctx context.Context, agentID string) (shared.Agent, error) {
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

	workDir := filepath.Join(a.dataDir, "agents", agentID, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return shared.Agent{}, shared.InternalErr("create agent work dir: " + err.Error())
	}

	// The per-agent MCP token is minted once at creation and kept in
	// agents/<id>/agent.json (0600, not in git); only its hash lives in the DB
	// (D3 §1.2, ADR-0008). The raw value is handed to the runtime via env.
	rawToken, ok := a.readAgentToken(agentID)
	if !ok || rawToken == "" {
		newToken, hash := token.Generate(token.KindAgent)
		rawToken = newToken
		if err := a.store.ReplaceAgentToken(ctx, agentID, hash, nowString()); err != nil {
			return shared.Agent{}, internal(err)
		}
		if err := a.writeAgentFile(agent, rawToken); err != nil {
			return shared.Agent{}, internal(err)
		}
	}
	now := nowString()
	if err := a.store.UpdateAgentStatus(ctx, agentID, shared.AgentStarting, "", now); err != nil {
		return shared.Agent{}, internal(err)
	}

	cfg, _ := a.store.GetAgentConfig(ctx, agentID)
	permissionMode := stringField(cfg, "permissionMode")
	provider := stringField(cfg, "provider")

	spec := runtime.AgentSpec{
		AgentID:        agentID,
		Runtime:        agent.Runtime,
		Model:          agent.Model,
		Provider:       provider,
		Cwd:            workDir,
		SessionID:      agent.SessionID,
		PermissionMode: permissionMode,
		MCPURL:         a.mcpURL,
		TokenEnv:       "AG_AGENT_TOKEN",
		Env: map[string]string{
			"AG_AGENT_TOKEN": rawToken,
			"AG_AGENT_ID":    agentID,
		},
	}
	if err := a.runtime.Spawn(ctx, spec); err != nil {
		_ = a.store.UpdateAgentStatus(ctx, agentID, shared.AgentError, "", nowString())
		a.publishAgentStatus(ctx, agentID, "spawn failed")
		if e, ok := shared.AsError(err); ok {
			return shared.Agent{}, e
		}
		return shared.Agent{}, shared.NewError(shared.CodeRuntimeUnavailable, "spawn runtime: "+err.Error())
	}

	agent.Status = shared.AgentIdle
	agent.UpdatedAt = nowString()
	if err := a.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "", agent.UpdatedAt); err != nil {
		return shared.Agent{}, internal(err)
	}
	a.publishAgentStatus(ctx, agentID, "started")
	return agent, nil
}

// StopAgent stops the agent runtime and marks the agent stopped (M1).
func (a *App) StopAgent(ctx context.Context, agentID string) (shared.Agent, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, mapNotFound("agent not found")
	}
	if err := a.runtime.Stop(ctx, agentID); err != nil {
		if _, ok := shared.AsError(err); !ok {
			a.log.Warn("runtime stop failed", "agentId", agentID, "error", err)
		}
	}
	now := nowString()
	if err := a.store.UpdateAgentStatus(ctx, agentID, shared.AgentStopped, "", now); err != nil {
		return shared.Agent{}, internal(err)
	}
	agent.Status = shared.AgentStopped
	agent.UpdatedAt = now
	a.publishAgentStatus(ctx, agentID, "stopped")
	return agent, nil
}

// UpdateAgentConfig implements PATCH /api/v1/agents/{id}/config. The body is a
// JSON merge-patch applied to the agent config; top-level runtime/model changes
// are mirrored onto the agents row (effective on the next turn, D3 §3.2).
func (a *App) UpdateAgentConfig(ctx context.Context, agentID string, patch json.RawMessage) (shared.AgentDetail, error) {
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
	before, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	after, cerr := agents.MergeConfig(before, patch)
	if cerr != nil {
		return shared.AgentDetail{}, cerr
	}
	now := nowString()
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.PutAgentConfig(ctx, agentID, string(after), "boss", string(before), string(after), now); err != nil {
			return err
		}
		newRuntime, newModel := agent.Runtime, agent.Model
		if raw, ok := p["runtime"]; ok {
			_ = json.Unmarshal(raw, &newRuntime)
		}
		if raw, ok := p["model"]; ok {
			_ = json.Unmarshal(raw, &newModel)
		}
		if newRuntime != agent.Runtime || newModel != agent.Model {
			if err := q.UpdateAgentRuntimeModel(ctx, agentID, newRuntime, newModel, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	return a.GetAgentDetail(ctx, agentID)
}

func (a *App) publishAgentStatus(ctx context.Context, agentID, reason string) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return
	}
	a.publish("agent.status", map[string]any{"agent": agent, "reason": reason})
}

// stopNiuma stops all niuma agents owned by leaderID (acceptance accepted, D1
// §3.4 todos→agents). Errors are logged, not propagated: the decision stands.
func (a *App) stopNiuma(ctx context.Context, leaderID string) {
	children, err := a.store.AgentsByLeader(ctx, leaderID)
	if err != nil {
		a.log.Warn("list niuma failed", "leaderId", leaderID, "error", err)
		return
	}
	for _, child := range children {
		if child.Role != shared.RoleNiuma {
			continue
		}
		switch child.Status {
		case shared.AgentIdle, shared.AgentRunning, shared.AgentStarting, shared.AgentStalled:
		default:
			continue
		}
		if err := a.runtime.Stop(ctx, child.ID); err != nil {
			a.log.Warn("stop niuma runtime failed", "agentId", child.ID, "error", err)
		}
		if err := a.store.UpdateAgentStatus(ctx, child.ID, shared.AgentStopped, "", nowString()); err != nil {
			a.log.Warn("mark niuma stopped failed", "agentId", child.ID, "error", err)
			continue
		}
		a.publishAgentStatus(ctx, child.ID, "acceptance accepted")
	}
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

// agentFile is agents/<id>/agent.json: identity/config snapshot (D4 §1, not in
// git). It keeps the raw MCP token so the runtime can receive it via env.
type agentFile struct {
	AgentID string `json:"agentId"`
	Role    string `json:"role"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
	Model   string `json:"model,omitempty"`
	Token   string `json:"token"`
}

func (a *App) agentDir(agentID string) string {
	return filepath.Join(a.dataDir, "agents", agentID)
}

func (a *App) writeAgentFile(agent shared.Agent, rawToken string) error {
	dir := a.agentDir(agent.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(agentFile{
		AgentID: agent.ID,
		Role:    agent.Role,
		Name:    agent.Name,
		Runtime: agent.Runtime,
		Model:   agent.Model,
		Token:   rawToken,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "agent.json"), raw, 0o600)
}

func (a *App) readAgentToken(agentID string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(a.agentDir(agentID), "agent.json"))
	if err != nil {
		return "", false
	}
	var f agentFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", false
	}
	return f.Token, f.Token != ""
}
