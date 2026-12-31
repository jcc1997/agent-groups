package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// agentFile is agents/<id>.json: token only (lead ruling Q9: DB agent_configs
// is the config source; this file carries identity + raw MCP token needed for
// runtime env injection). It lives under <data>/agents/ (auto-git ignored) but
// as a flat file, so the hub never creates a per-agent runtime directory.
// Not in git.
type agentFile struct {
	AgentID string `json:"agentId"`
	Role    string `json:"role"`
	Token   string `json:"token"`
}

func (a *App) agentFile(agentID string) string {
	return filepath.Join(a.dataDir, "agents", agentID+".json")
}

func (a *App) writeAgentFile(agent shared.Agent, rawToken string) error {
	dir := filepath.Join(a.dataDir, "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(agentFile{AgentID: agent.ID, Role: agent.Role, Token: rawToken})
	if err != nil {
		return err
	}
	return os.WriteFile(a.agentFile(agent.ID), raw, 0o600)
}

func (a *App) readAgentToken(agentID string) (string, bool) {
	raw, err := os.ReadFile(a.agentFile(agentID))
	if err != nil {
		return "", false
	}
	var f agentFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", false
	}
	return f.Token, f.Token != ""
}

// loadAgentConfig reads the DB config (single config source) as a typed Config.
func (a *App) loadAgentConfig(ctx context.Context, agentID string) (agents.Config, *shared.Error) {
	raw, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return agents.Config{}, internal(err)
	}
	return agents.Decode(raw)
}

// effectiveConfigFor resolves the effective config of one agent:
// leaders and the cos against platform defaults (role selected from
// agent.Role, with the M9 persona resolved in-memory); niuma against leader →
// role template → platform defaults (D1 §3.2 inheritance order; never the
// leader's persona). Persona fallback is not written back to the DB.
func (a *App) effectiveConfigFor(ctx context.Context, agent shared.Agent) (agents.Effective, agents.Config, agents.Config, *shared.Error) {
	selfCfg, derr := a.loadAgentConfig(ctx, agent.ID)
	if derr != nil {
		return agents.Effective{}, agents.Config{}, agents.Config{}, derr
	}
	var eff agents.Effective
	var leaderCfg agents.Config
	if agent.Role != shared.RoleNiuma || agent.LeaderID == "" {
		eff = agents.EffectiveLeader(selfCfg)
		// EffectiveLeader resolves the leader platform defaults; the role used
		// for the fixed workflow / persona block must be the agent's real role —
		// a cos is not a leader.
		eff.Role = agent.Role
	} else {
		leaderRaw, err := a.store.GetAgentConfig(ctx, agent.LeaderID)
		if err != nil {
			return agents.Effective{}, agents.Config{}, agents.Config{}, internal(err)
		}
		leaderCfg, derr = agents.Decode(leaderRaw)
		if derr != nil {
			return agents.Effective{}, agents.Config{}, agents.Config{}, derr
		}
		eff = agents.EffectiveNiuma(leaderCfg, selfCfg)
	}
	// M9: resolve the persona that will actually be injected (stored prompt,
	// explicit no-persona baseline, persona template fallback, or role default).
	a.fillEffectivePersona(ctx, &eff)
	if derr := a.hydrateEffectiveSkills(ctx, &eff); derr != nil {
		return agents.Effective{}, agents.Config{}, agents.Config{}, derr
	}
	return eff, selfCfg, leaderCfg, nil
}

// effectiveSkillMode mirrors buildAgentSpec's skill injection mode: DSH reads
// materialized skill files natively; every other runtime folds the skills block
// into the prompt.
func effectiveSkillMode(eff agents.Effective, agent shared.Agent) agents.SkillMode {
	if firstNonEmpty(eff.Runtime, agent.Runtime) == shared.RuntimeDSH {
		return agents.SkillModeNative
	}
	return agents.SkillModePrompt
}

// inheritedFlags reports which fields currently come from the parent layer.
func inheritedFlags(self agents.Config, leader agents.Config) map[string]bool {
	flags := map[string]bool{}
	inherit := self.InheritLeaderConfig == nil || *self.InheritLeaderConfig
	if !inherit {
		return flags
	}
	if self.Runtime == "" {
		flags["runtime"] = leader.Runtime != ""
	}
	if self.Model == "" {
		flags["model"] = leader.Model != ""
	}
	if self.RoleTemplate == "" {
		flags["roleTemplate"] = true
	}
	if self.Prompt == "" {
		flags["prompt"] = leader.Prompt != ""
	}
	if self.DefaultProjectID == "" && leader.DefaultProjectID != "" {
		flags["defaultProjectId"] = true
	}
	if self.Language == "" {
		flags["language"] = true
	}
	if self.Permissions.RequireApproval == nil {
		flags["permissions.requireApproval"] = true
	}
	if self.Permissions.WorkspaceAccess == nil {
		flags["permissions.workspaceAccess"] = true
	}
	if self.Permissions.NetworkAccess == nil {
		flags["permissions.networkAccess"] = true
	}
	return flags
}

// inheritedLeaderFlags marks leader fields that fall back to the platform/role
// template defaults (frontend config page "继承" markers).
func inheritedLeaderFlags(self agents.Config) map[string]bool {
	flags := map[string]bool{}
	if self.Prompt == "" {
		flags["prompt"] = true
	}
	if len(self.Skills) == 0 {
		flags["skills"] = true
	}
	if len(self.CustomSkills) == 0 {
		flags["customSkills"] = true
	}
	if self.DefaultProjectID == "" {
		flags["defaultProjectId"] = true
	}
	if self.Language == "" {
		flags["language"] = true
	}
	return flags
}

// effectiveConfigJSON renders the resolved config for read APIs.
func effectiveConfigJSON(role string, eff agents.Effective) json.RawMessage {
	perms := map[string]any{
		"allowCreateNiuma": eff.AllowCreateNiuma,
		"requireApproval":  eff.RequireApproval,
		"workspaceAccess":  eff.WorkspaceAccess,
		"networkAccess":    eff.NetworkAccess,
		// UI aliases (same values, frontend field names).
		"allowWorkspaceOps":      eff.WorkspaceAccess,
		"allowNetwork":           eff.NetworkAccess,
		"dangerousNeedsApproval": eff.RequireApproval,
	}
	if role == shared.RoleLeader {
		perms["maxNiuma"] = eff.MaxNiuma
	}
	skills := make([]string, 0, len(eff.Skills))
	for _, s := range eff.Skills {
		skills = append(skills, s.ID)
	}
	payload := map[string]any{
		"role":           role,
		"runtime":        eff.Runtime,
		"model":          eff.Model,
		"permissionMode": eff.PermissionMode,
		"roleTemplate":   eff.RoleTemplate,
		"prompt":         eff.Prompt,
		"skills":         skills,
		// Skills v2: customSkills are legacy-only and no longer rendered.
		"customSkills":     []any{},
		"permissions":      perms,
		"defaultProjectId": eff.DefaultProjectID,
		"language":         eff.Language,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

// roomForAgent returns the canonical room projection for an agent:
// leader → leader room; niuma → its office; cos → boss room.
func (a *App) roomForAgent(ctx context.Context, agent shared.Agent) (shared.Room, bool, error) {
	switch agent.Role {
	case shared.RoleNiuma:
		return a.teamRoomForAgent(ctx, agent.ID)
	case shared.RoleCoS:
		if r, ok, err := a.store.BossRoom(ctx); err != nil {
			return shared.Room{}, false, err
		} else if ok {
			return r, true, nil
		}
		if roomID, _, ok, err := a.resolveSiteRoomID(ctx, a.store, agent.ID); err == nil && ok {
			if r, found, rerr := a.store.GetRoom(ctx, roomID); rerr == nil && found {
				return r, true, nil
			}
		}
		return shared.Room{}, false, nil
	default:
		return a.store.LeaderRoomForAgent(ctx, agent.ID)
	}
}

// teamOrDirectRoom returns the agent's canonical room (niuma office / leader leader room).
func (a *App) teamOrDirectRoom(ctx context.Context, agent shared.Agent) (shared.Room, bool, error) {
	return a.roomForAgent(ctx, agent)
}

// teamRoomForAgent finds the office room the agent belongs to (M7: one office
// per leader shared by its niuma; niuma fall back to the leader's office).
func (a *App) teamRoomForAgent(ctx context.Context, agentID string) (shared.Room, bool, error) {
	rooms, err := a.store.ListRoomsByAgent(ctx, agentID)
	if err != nil {
		return shared.Room{}, false, err
	}
	for _, room := range rooms {
		if room.Kind == shared.RoomOffice {
			return room, true, nil
		}
	}
	if ag, found, gerr := a.store.GetAgent(ctx, agentID); gerr == nil && found && ag.LeaderID != "" {
		return a.store.OfficeRoomForLeader(ctx, ag.LeaderID)
	}
	return shared.Room{}, false, nil
}

// currentTaskFor returns the agent's latest non-terminal owned task.
func (a *App) currentTaskFor(ctx context.Context, agentID string) (shared.Task, bool, error) {
	tasks, err := a.store.ListTasksByOwner(ctx, agentID)
	if err != nil {
		return shared.Task{}, false, err
	}
	for _, task := range tasks {
		if task.Status == shared.TaskInProgress || task.Status == shared.TaskBlocked {
			return task, true, nil
		}
	}
	return shared.Task{}, false, nil
}

// decorateAgent fills read-only projection fields for APIs (list/detail/worker).
func messageSummary(msg shared.Message) string {
	if text := strings.TrimSpace(msg.Content.PlainText()); text != "" {
		return text
	}
	var data map[string]any
	if len(msg.Data) > 0 && json.Unmarshal(msg.Data, &data) == nil {
		for _, key := range []string{"title", "text", "summary", "action"} {
			if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func (a *App) decorateAgent(ctx context.Context, agent shared.Agent) shared.Agent {
	// M6.4 runtime projections: processState/sessionState + nodeStatus/nodeName.
	a.decorateRuntimeProjection(ctx, &agent)
	// Site projection (M7): currentRoomId / currentRoom replace activeRoomId.
	if site, err := a.CurrentSite(ctx, agent.ID); err == nil {
		agent.CurrentRoomID = site.CurrentRoomID
		rc := site.Room
		agent.CurrentRoom = &rc
	}
	if working, roomID, since := a.workingProjection(agent.ID); working {
		agent.Working = true
		agent.WorkingRoomID = roomID
		agent.WorkingSince = since
	}
	if room, ok, err := a.roomForAgent(ctx, agent); err == nil && ok {
		agent.RoomID = room.ID
		if latest, found, lerr := a.store.LatestMessage(ctx, room.ID); lerr == nil && found {
			decorated := a.DecorateMessageForAgent(ctx, agent, latest)
			agent.LastMessage = messageSummary(decorated)
			agent.LastMessageKind = decorated.Kind
			agent.LastCard = decorated.Card
		}
		if agent.Role == shared.RoleNiuma {
			// Niuma unread is its own visibility-filtered count (main addressed
			// to it + threads it participates in).
			agent.UnreadCount, _ = a.inbox.UnreadCount(ctx, a.store, Viewer{Agent: agent, Room: room})
		} else {
			// Leader/CoS Agent.UnreadCount stays the Boss-side projection: how
			// many room messages (including thread replies) the Boss has not
			// read yet, using the Boss read cursor.
			if cursor, cerr := a.store.CursorGet(ctx, shared.BossMemberID, rooms.RoomScope(room.ID)); cerr == nil {
				if unread, uerr := a.store.CountMessagesAfter(ctx, room.ID, cursor); uerr == nil {
					agent.UnreadCount = unread
				}
			}
		}
	}
	if task, ok, err := a.currentTaskFor(ctx, agent.ID); err == nil && ok {
		agent.CurrentTaskID = task.ID
		agent.CurrentTaskTitle = task.Title
	}
	eff, selfCfg, leaderCfg, derr := a.effectiveConfigFor(ctx, agent)
	if derr == nil {
		agent.EffectiveConfig = effectiveConfigJSON(agent.Role, eff)
		agent.RoleTemplate = eff.RoleTemplate
		agent.Language = eff.Language
		if agent.Role == shared.RoleNiuma {
			agent.Inherited = inheritedFlags(selfCfg, leaderCfg)
		} else {
			agent.Inherited = inheritedLeaderFlags(selfCfg)
		}
	}
	if lt := a.lastTurn(agent.ID); lt != nil {
		agent.LastTurn = lt
	}
	if info, ok := a.lastErrorInfoFor(agent.ID); ok {
		agent.LastError = info.Message
		agent.LastErrorKind = info.Kind
		agent.LastErrorCode = info.Code
		agent.LastErrorAt = info.At
	}
	// #54 C4: additive compact intent projection (in-memory; omitted when the
	// agent has no compact intent). The reason is scrubbed defensively.
	if intent, ok := a.compactStateFor(agent.ID); ok {
		agent.CompactState = intent.State
		agent.CompactAt = intent.UpdatedAt
		agent.CompactReason = compactViewReason(intent.Reason)
	}
	if id := a.interruptedTurnIDFor(agent.ID); id != "" {
		agent.InterruptedTurnID = id
	}
	return agent
}

// buildAgentSpec maps the agent's DB config to a runtime.AgentSpec including the
// composed FinalInstructions prompt, skills and team identity (A+B contract).
// M6.3b F11: the hub does not resolve execution defaults from its local DSH
// CLI config and does not pass any workspace/worktree path or branch. Missing
// DSH model/provider and the agent's working directory are node-local concerns
// (the node's executor resolves dshconfig.Read() and owns <workspaceRoot>/<id>).
func (a *App) buildAgentSpec(ctx context.Context, agent shared.Agent) (runtime.AgentSpec, error) {
	// The per-agent MCP token is minted once at creation and kept in
	// agents/<id>.json (0600); only its hash lives in the DB.
	rawToken, ok := a.readAgentToken(agent.ID)
	if !ok || rawToken == "" {
		newToken, hash, gerr := token.Generate(token.KindAgent)
		if gerr != nil {
			return runtime.AgentSpec{}, internal(gerr)
		}
		rawToken = newToken
		if err := a.store.ReplaceAgentToken(ctx, agent.ID, hash, nowString()); err != nil {
			return runtime.AgentSpec{}, internal(err)
		}
		if err := a.writeAgentFile(agent, rawToken); err != nil {
			return runtime.AgentSpec{}, internal(err)
		}
	}

	eff, _, _, derr := a.effectiveConfigFor(ctx, agent)
	if derr != nil {
		return runtime.AgentSpec{}, derr
	}
	rawCfg, err := a.store.GetAgentConfig(ctx, agent.ID)
	if err != nil {
		return runtime.AgentSpec{}, internal(err)
	}
	provider := stringField(rawCfg, "provider")
	permissionMode := firstNonEmpty(eff.PermissionMode, stringField(rawCfg, "permissionMode"))
	effectiveRuntime := firstNonEmpty(eff.Runtime, agent.Runtime)
	effectiveModel := firstNonEmpty(eff.Model, agent.Model)
	effectiveProvider := firstNonEmpty(eff.Provider, provider)

	skillIDs := eff.SkillIDs()
	skillsJSON, _ := json.Marshal(skillIDs)
	skillMode := effectiveSkillMode(eff, agent)
	finalPrompt := agents.FinalInstructionsFor(eff, skillMode)
	// 8-T3: digest of the effective instructions/skills injected by this
	// Spawn, seeded as delivered after a successful Start.
	instructionDigest := instructionRefreshOf(eff).Digest
	gitName, gitEmail := agentGitIdentity(agent)
	env := map[string]string{
		"GIT_AUTHOR_NAME":        gitName,
		"GIT_AUTHOR_EMAIL":       gitEmail,
		"GIT_COMMITTER_NAME":     gitName,
		"GIT_COMMITTER_EMAIL":    gitEmail,
		"AG_AGENT_TOKEN":         rawToken,
		"AG_AGENT_ID":            agent.ID,
		"AG_AGENT_PROVIDER":      effectiveProvider,
		"AG_AGENT_ROLE":          agent.Role,
		"AG_AGENT_ROLE_TEMPLATE": eff.RoleTemplate,
		"AG_AGENT_PROJECT_ID":    eff.DefaultProjectID,
		"AG_AGENT_SYSTEM_PROMPT": finalPrompt,
		// Legacy fixed-guidance env (transition fallback): the shared common
		// prompt; role/persona/skills are in the final SystemPrompt above.
		"AG_AGENT_GUIDANCE": agents.CommonPrompt(),
		"AG_AGENT_SKILLS":   string(skillsJSON),
		// Advisory only: AG_AGENT_LANGUAGE is just an env hint for runtimes;
		// built-in prompts, skills and tool descriptions stay Chinese.
		"AG_AGENT_LANGUAGE": eff.Language,
	}
	if agent.Role == shared.RoleNiuma {
		env["AG_AGENT_LEADER_ID"] = agent.LeaderID
	}
	if agent.Role == shared.RoleLeader {
		env["AG_AGENT_MAX_NIUMA"] = itoa(eff.MaxNiuma)
	}

	skills := make([]runtime.Skill, 0, len(eff.Skills))
	for _, s := range eff.Skills {
		skills = append(skills, runtime.Skill{ID: s.ID, Title: s.Title, Description: s.Description, Content: s.Content})
	}
	spec := runtime.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:        agent.ID,
			Runtime:        effectiveRuntime,
			Model:          effectiveModel,
			Provider:       effectiveProvider,
			SessionID:      agent.SessionID,
			PermissionMode: permissionMode,
			MCPURL:         a.mcpURL,
			TokenEnv:       "AG_AGENT_TOKEN",
			// M6.3b F11: no Hub workspace/worktree or branch reaches the runtime;
			// the node's executor creates its own per-agent working directory.
			Branch: "",
			// B1 identity/team + resolved prompt (runtime injects; A+B contract).
			Role:         agent.Role,
			LeaderID:     agent.LeaderID,
			RoleTemplate: eff.RoleTemplate,
			ProjectID:    eff.DefaultProjectID,
			MaxNiuma:     maxNiumaOrZero(agent.Role, eff.MaxNiuma),
			SystemPrompt: finalPrompt,
			Skills:       skills,
			SkillMode:    string(skillMode),
			Guidance:     agents.CommonPrompt(),
		},
		Env:               env,
		WorktreePath:      "",
		InstructionDigest: instructionDigest,
	}
	return spec, nil
}

// agentGitIdentity returns the per-agent git commit identity: display name
// (falling back to agent ID, then the literal "agent" for an illegal blank
// row) and a stable unique ASCII email. It is passed only through the child
// process environment, never written to gitconfig.
func agentGitIdentity(agent shared.Agent) (name, email string) {
	id := strings.TrimSpace(agent.ID)
	if id == "" {
		// Defensive fallback for an illegal row with no ID: always emit a
		// valid, non-empty git identity instead of an invalid "<empty>@..." email.
		id = "agent"
	}
	name = strings.TrimSpace(agent.Name)
	if name == "" {
		name = strings.TrimSpace(agent.ID)
	}
	if name == "" {
		name = id
	}
	return name, id + "@agents.local"
}

// maxNiumaOrZero exposes the leader team limit to the runtime; niuma get 0.
func maxNiumaOrZero(role string, max int) int {
	if role != shared.RoleLeader {
		return 0
	}
	return max
}

// refreshAgentFileToken regenerates the agent MCP token (missing/corrupt token).
func (a *App) refreshAgentFileToken(ctx context.Context, agent shared.Agent) (string, error) {
	rawToken, hash, gerr := token.Generate(token.KindAgent)
	if gerr != nil {
		return "", internal(gerr)
	}
	if err := a.store.ReplaceAgentToken(ctx, agent.ID, hash, nowString()); err != nil {
		return "", err
	}
	if err := a.writeAgentFile(agent, rawToken); err != nil {
		return "", err
	}
	return rawToken, nil
}

var _ = id.New
var _ = strings.TrimSpace
