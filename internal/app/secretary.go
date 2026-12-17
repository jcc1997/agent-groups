package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

// Secretary singleton identity (M7 W3/W4/W5).
//
// The secretary is a globally unique agent (role=secretary) with a stable id
// "secretary" and a display name (default "Old Humpy"). The name is editable /
// refreshable without changing the id, role, site or audit identity.
const (
	// SecretaryAgentID is the fixed id/slug of the singleton secretary.
	SecretaryAgentID = "secretary"
	// DefaultSecretaryName is the default display name for a new secretary.
	DefaultSecretaryName = "Old Humpy"
)

// DefaultSecretarySkills is the default skill selection for a new secretary.
var DefaultSecretarySkills = []string{"boss-communication"}

// CreateSecretaryInput is the POST /api/v1/secretary body (M7 W3/W4).
type CreateSecretaryInput struct {
	Runtime string `json:"runtime"`
	Model   string `json:"model,omitempty"`
	// Provider is the model provider (e.g. for DSH).
	Provider string `json:"provider,omitempty"`
	// Name is the display name; omitted/empty → DefaultSecretaryName.
	Name string `json:"name,omitempty"`
	// Prompt and SystemPrompt are accepted aliases for the personal prompt.
	Prompt       string   `json:"prompt,omitempty"`
	SystemPrompt string   `json:"systemPrompt,omitempty"`
	Skills       []string `json:"skills,omitempty"`
	NodeID       string   `json:"nodeId,omitempty"`
}

// SecretaryInfo is GET /api/v1/secretary (no token/secrets).
type SecretaryInfo struct {
	Agent           shared.Agent    `json:"agent"`
	Config          json.RawMessage `json:"config,omitempty"`
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	Prompt          string          `json:"prompt"`
	Skills          []string        `json:"skills"`
	CurrentRoomID   string          `json:"currentRoomId"`
	CurrentRoom     *shared.RoomRef `json:"currentRoom,omitempty"`
	// RoomID is the boss room (the secretary's home / inbox); CurrentRoomID is
	// the secretary's live site, which always follows the boss.
	RoomID      string `json:"roomId"`
	UnreadCount int    `json:"unreadCount"`
}

// CreateSecretaryResult is the one-time POST /api/v1/secretary response. Token
// is returned exactly once (never readable again through the API).
type CreateSecretaryResult struct {
	Agent           shared.Agent    `json:"agent"`
	Token           string          `json:"token"`
	RoomID          string          `json:"roomId"`
	CurrentRoomID   string          `json:"currentRoomId"`
	CurrentRoom     *shared.RoomRef `json:"currentRoom,omitempty"`
	Config          json.RawMessage `json:"config,omitempty"`
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	Prompt          string          `json:"prompt"`
	Skills          []string        `json:"skills"`
	UnreadCount     int             `json:"unreadCount"`
}

// secretaryExistsError is the 409 SECRETARY_EXISTS domain error.
func secretaryExistsError() *shared.Error {
	return shared.NewError(shared.CodeSecretaryExists, "secretary already exists").
		WithHint("only one secretary is allowed; edit it via PATCH /api/v1/agents/{id}/config or Settings → Secretary")
}

// GetSecretary implements GET /api/v1/secretary. A missing secretary returns
// 404 SECRETARY_NOT_CREATED (never creates one implicitly).
func (a *App) GetSecretary(ctx context.Context) (SecretaryInfo, error) {
	ag, found, err := a.store.GetAgentByRole(ctx, shared.RoleSecretary)
	if err != nil {
		return SecretaryInfo{}, internal(err)
	}
	if !found {
		return SecretaryInfo{}, shared.NewError(shared.CodeSecretaryNotCreated, "secretary has not been created").
			WithHint("POST /api/v1/secretary to create the singleton secretary")
	}
	return a.secretaryInfo(ctx, ag)
}

// secretaryInfo builds the read projection for the singleton secretary.
func (a *App) secretaryInfo(ctx context.Context, ag shared.Agent) (SecretaryInfo, error) {
	decorated := a.decorateAgent(ctx, ag)
	rawCfg, err := a.store.GetAgentConfig(ctx, ag.ID)
	if err != nil {
		return SecretaryInfo{}, internal(err)
	}
	eff, _, _, derr := a.effectiveConfigFor(ctx, ag)
	if derr != nil {
		return SecretaryInfo{}, derr
	}
	skills := eff.SkillIDs()
	if skills == nil {
		skills = []string{}
	}
	roomID := decorated.RoomID
	if roomID == "" {
		if r, ok, rerr := a.store.BossRoom(ctx); rerr == nil && ok {
			roomID = r.ID
		}
	}
	currentRoomID := decorated.CurrentRoomID
	currentRoom := decorated.CurrentRoom
	if currentRoomID == "" {
		currentRoomID = roomID
		if currentRoom == nil {
			if r, ok, rerr := a.store.GetRoom(ctx, roomID); rerr == nil && ok {
				ref := shared.RoomRefOf(r)
				currentRoom = &ref
			}
		}
	}
	return SecretaryInfo{
		Agent:           decorated,
		Config:          rawCfg,
		EffectiveConfig: effectiveConfigJSON(ag.Role, eff),
		Prompt:          eff.Prompt,
		Skills:          skills,
		CurrentRoomID:   currentRoomID,
		CurrentRoom:     currentRoom,
		RoomID:          roomID,
		UnreadCount:     decorated.UnreadCount,
	}, nil
}

// CreateSecretary implements POST /api/v1/secretary: one-time, transactional
// creation of the global secretary, its boss room, membership backfill and
// site setup. It never starts the agent (onboarding step 06 calls start after).
//
// One transaction:
//   - insert the secretary agent + config + agent token (partial unique index on
//     agents(role) is the concurrency backstop → 409 SECRETARY_EXISTS);
//   - create the singleton boss room (boss + secretary; unique index backstop);
//   - add the secretary to every existing leader room, acceptance room and open
//     meeting room;
//   - set boss + secretary site = boss room (secretary follows boss);
//   - write the audit row `secretary.create` (actor boss).
func (a *App) CreateSecretary(ctx context.Context, in CreateSecretaryInput) (CreateSecretaryResult, error) {
	runtimeName := strings.TrimSpace(in.Runtime)
	if runtimeName == "" {
		return CreateSecretaryResult{}, shared.BadArg("runtime is required (dsh|codex|claude|pi|opencode)")
	}
	if !shared.IsRuntime(runtimeName) {
		return CreateSecretaryResult{}, shared.BadArg("unsupported runtime " + runtimeName + " (want dsh|codex|claude|pi|opencode; fake for dev/E2E)")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = DefaultSecretaryName
	}
	if len(name) > agents.NameMaxLen {
		return CreateSecretaryResult{}, shared.BadArg("name is too long")
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = strings.TrimSpace(in.SystemPrompt)
	}
	if prompt == "" {
		// M9: a new secretary starts from the embedded default persona; the boss
		// can edit it later (fixed layers are always injected separately).
		prompt = agents.DefaultSecretaryPersona()
	}
	skillIDs := append([]string{}, in.Skills...)
	if len(skillIDs) == 0 {
		skillIDs = append([]string{}, DefaultSecretarySkills...)
	}
	normalizedSkills, serr := a.validateSkillSelection(ctx, skillIDs)
	if serr != nil {
		return CreateSecretaryResult{}, serr
	}
	if len(normalizedSkills) == 0 {
		normalizedSkills = append([]string{}, DefaultSecretarySkills...)
	}

	nodeID := strings.TrimSpace(in.NodeID)
	if a.nodeExecution {
		node, nerr := a.resolveNodeForCreate(ctx, nodeID)
		if nerr != nil {
			return CreateSecretaryResult{}, nerr
		}
		nodeID = node.ID
	}

	// Fast-path existence check for a clean 409 before doing any work.
	if _, hasSec, serr := a.store.GetAgentByRole(ctx, shared.RoleSecretary); serr != nil {
		return CreateSecretaryResult{}, internal(serr)
	} else if hasSec {
		return CreateSecretaryResult{}, secretaryExistsError()
	}
	if existing, found, gerr := a.store.GetAgent(ctx, SecretaryAgentID); gerr != nil {
		return CreateSecretaryResult{}, internal(gerr)
	} else if found {
		if existing.Role == shared.RoleSecretary {
			return CreateSecretaryResult{}, secretaryExistsError()
		}
		return CreateSecretaryResult{}, shared.Conflict("agent id 'secretary' is reserved for the secretary")
	}

	now := nowString()
	cfg := agents.Config{
		Role:     shared.RoleSecretary,
		Runtime:  runtimeName,
		Model:    strings.TrimSpace(in.Model),
		Provider: strings.TrimSpace(in.Provider),
		Prompt:   prompt,
		Skills:   normalizedSkills,
		Language: "zh",
	}
	if verr := agents.Validate(cfg); verr != nil {
		return CreateSecretaryResult{}, verr
	}
	cfgRaw := agents.Encode(cfg)
	rawToken, hash := token.Generate(token.KindAgent)

	agent := shared.Agent{
		ID:        SecretaryAgentID,
		Role:      shared.RoleSecretary,
		Name:      name,
		Status:    shared.AgentCreated,
		Runtime:   runtimeName,
		Model:     cfg.Model,
		NodeID:    nodeID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	bossRoomID := id.New("room")
	bossRoom := shared.Room{
		ID:        bossRoomID,
		Kind:      shared.RoomBoss,
		Title:     "老板房",
		Status:    shared.RoomOpen,
		CreatedAt: now,
	}
	bossMembers := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: bossRoomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: bossRoomID, AgentID: SecretaryAgentID, Role: shared.RoleSecretary, DisplayName: name, JoinedAt: now},
	}

	var (
		changes         []SiteChange
		backfilledRooms []string
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		// Re-check inside the immediate transaction: concurrent creators serialize
		// on SQLite's write lock; the partial unique index is the final backstop.
		if _, has, gerr := q.GetAgentByRole(ctx, shared.RoleSecretary); gerr != nil {
			return gerr
		} else if has {
			return secretaryExistsError()
		}
		if _, hasRoom, rerr := q.BossRoom(ctx); rerr != nil {
			return rerr
		} else if hasRoom {
			return secretaryExistsError()
		}
		if err := q.CreateAgent(ctx, agent, string(cfgRaw)); err != nil {
			return err
		}
		if err := q.ReplaceAgentToken(ctx, SecretaryAgentID, hash, now); err != nil {
			return err
		}
		if err := q.CreateRoom(ctx, bossRoom, bossMembers); err != nil {
			return err
		}

		// Backfill: every existing leader room, acceptance room, and still-open
		// meeting room gets the secretary as a member (M7 D4 §9.7).
		allRooms, lerr := q.ListRooms(ctx)
		if lerr != nil {
			return lerr
		}
		for _, room := range allRooms {
			if room.ID == bossRoomID {
				continue
			}
			add := false
			switch room.Kind {
			case shared.RoomLeader, shared.RoomAcceptance:
				add = true
			case shared.RoomMeeting:
				add = room.Status == shared.RoomOpen
			}
			if !add {
				continue
			}
			if _, member, merr := q.GetRoomMemberByAgent(ctx, room.ID, SecretaryAgentID); merr != nil {
				return merr
			} else if member {
				continue
			}
			if err := q.AddRoomMember(ctx, shared.RoomMember{
				ID: id.New("mbr"), RoomID: room.ID, AgentID: SecretaryAgentID,
				Role: shared.RoleSecretary, DisplayName: name, JoinedAt: now,
			}); err != nil {
				return err
			}
			backfilledRooms = append(backfilledRooms, room.ID)
		}

		// Site setup: boss + secretary to the boss room. ApplySiteChangeTx moves
		// the boss and atomically carries the secretary along, auditing both and
		// returning the changes to publish after commit.
		cs, aerr := a.ApplySiteChangeTx(ctx, q, shared.BossMemberID, bossRoomID, SiteReasonRoomEnter, SecretaryAgentID, "")
		if aerr != nil {
			return aerr
		}
		changes = append(changes, cs...)
		// When the effective site already equalled the boss room (fresh instance:
		// boss home falls back to the newly created boss room) no change is
		// recorded; make sure both agent_sites rows still exist explicitly.
		if _, has, gerr := q.GetSite(ctx, shared.BossMemberID); gerr != nil {
			return gerr
		} else if !has {
			if err := q.SetSite(ctx, shared.BossMemberID, bossRoomID, now); err != nil {
				return err
			}
		}
		if _, has, gerr := q.GetSite(ctx, SecretaryAgentID); gerr != nil {
			return gerr
		} else if !has {
			if err := q.SetSite(ctx, SecretaryAgentID, bossRoomID, now); err != nil {
				return err
			}
		} else if row, h, rerr := q.GetSite(ctx, SecretaryAgentID); rerr == nil && h && row.CurrentRoomID != bossRoomID {
			if err := q.SetSite(ctx, SecretaryAgentID, bossRoomID, now); err != nil {
				return err
			}
		}

		return a.auditWith(ctx, q, shared.BossMemberID, "secretary.create", SecretaryAgentID, "", "",
			map[string]any{
				"name":            name,
				"runtime":         runtimeName,
				"model":           cfg.Model,
				"nodeId":          nodeID,
				"skills":          normalizedSkills,
				"roomId":          bossRoomID,
				"backfilledRooms": backfilledRooms,
			})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return CreateSecretaryResult{}, e
		}
		if sqlite.IsUniqueViolation(err) {
			return CreateSecretaryResult{}, secretaryExistsError()
		}
		return CreateSecretaryResult{}, internal(err)
	}

	if err := a.writeAgentFile(agent, rawToken); err != nil {
		return CreateSecretaryResult{}, internal(err)
	}
	// Post-commit side effects follow CreateLeader's pattern.
	a.publish("agent.status", map[string]any{"agent": agent, "reason": "created"})
	a.PublishSiteChanges(ctx, changes)
	a.gitTrigger("onboarding", name)

	info, ierr := a.GetSecretary(ctx)
	if ierr != nil {
		return CreateSecretaryResult{}, ierr
	}
	return CreateSecretaryResult{
		Agent:           info.Agent,
		Token:           rawToken,
		RoomID:          info.RoomID,
		CurrentRoomID:   info.CurrentRoomID,
		CurrentRoom:     info.CurrentRoom,
		Config:          info.Config,
		EffectiveConfig: info.EffectiveConfig,
		Prompt:          info.Prompt,
		Skills:          info.Skills,
		UnreadCount:     info.UnreadCount,
	}, nil
}
