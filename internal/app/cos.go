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

// CoS singleton identity (M7 W3/W4/W5).
//
// The cos is a globally unique agent (role=cos) with a stable id
// "cos" and a display name (default "Old Humpy"). The name is editable /
// refreshable without changing the id, role, site or audit identity.
const (
	// CoSAgentID is the fixed id/slug of the singleton cos.
	CoSAgentID = "cos"
	// DefaultCoSName is the default display name for a new cos.
	DefaultCoSName = "Old Humpy"
)

// DefaultCoSSkills is the default skill selection for a new cos. It mirrors
// the domain role default list (five CoS skills) for compatibility with
// callers that referenced this app-level export.
var DefaultCoSSkills = agents.CopyDefaultSkillIDs(agents.DefaultCoSSkillIDs)

// CreateCoSInput is the POST /api/v1/cos body (M7 W3/W4).
type CreateCoSInput struct {
	Runtime string `json:"runtime"`
	Model   string `json:"model,omitempty"`
	// Provider is the model provider (e.g. for DSH).
	Provider string `json:"provider,omitempty"`
	// Name is the display name; omitted/empty → DefaultCoSName.
	Name string `json:"name,omitempty"`
	// Prompt and SystemPrompt are accepted aliases for the personal prompt.
	Prompt       string   `json:"prompt,omitempty"`
	SystemPrompt string   `json:"systemPrompt,omitempty"`
	Skills       []string `json:"skills,omitempty"`
	NodeID       string   `json:"nodeId,omitempty"`
}

// CoSInfo is GET /api/v1/cos (no token/secrets).
type CoSInfo struct {
	Agent           shared.Agent    `json:"agent"`
	Config          json.RawMessage `json:"config,omitempty"`
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	Prompt          string          `json:"prompt"`
	Skills          []string        `json:"skills"`
	CurrentRoomID   string          `json:"currentRoomId"`
	CurrentRoom     *shared.RoomRef `json:"currentRoom,omitempty"`
	// RoomID is CoS Chat (the unique boss room); CurrentRoomID is the
	// cos's fixed site, always CoS Chat.
	RoomID      string `json:"roomId"`
	UnreadCount int    `json:"unreadCount"`
}

// CreateCoSResult is the one-time POST /api/v1/cos response. Token
// is returned exactly once (never readable again through the API).
type CreateCoSResult struct {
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

// cosExistsError is the 409 COS_EXISTS domain error.
func cosExistsError() *shared.Error {
	return shared.NewError(shared.CodeCoSExists, "cos already exists").
		WithHint("only one cos is allowed; edit it via PATCH /api/v1/agents/{id}/config or Settings → CoS")
}

// GetCoS implements GET /api/v1/cos. A missing cos returns
// 404 COS_NOT_CREATED (never creates one implicitly).
func (a *App) GetCoS(ctx context.Context) (CoSInfo, error) {
	ag, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil {
		return CoSInfo{}, internal(err)
	}
	if !found {
		return CoSInfo{}, shared.NewError(shared.CodeCoSNotCreated, "cos has not been created").
			WithHint("POST /api/v1/cos to create the singleton cos")
	}
	return a.cosInfo(ctx, ag)
}

// cosInfo builds the read projection for the singleton cos.
func (a *App) cosInfo(ctx context.Context, ag shared.Agent) (CoSInfo, error) {
	decorated := a.decorateAgent(ctx, ag)
	rawCfg, err := a.store.GetAgentConfig(ctx, ag.ID)
	if err != nil {
		return CoSInfo{}, internal(err)
	}
	eff, _, _, derr := a.effectiveConfigFor(ctx, ag)
	if derr != nil {
		return CoSInfo{}, derr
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
	return CoSInfo{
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

// CreateCoS implements POST /api/v1/cos: one-time, transactional
// creation of the global cos, its boss room, membership backfill and
// site setup. It never starts the agent (onboarding step 06 calls start after).
//
// One transaction:
//   - insert the cos agent + config + agent token (partial unique index on
//     agents(role) is the concurrency backstop → 409 COS_EXISTS);
//   - create the singleton boss room (boss + cos; unique index backstop);
//   - add the cos to every existing leader room, acceptance room and open
//     meeting room;
//   - set cos site = boss room (CoS Chat; Boss has no site);
//   - write the audit row `cos.create` (actor boss).
func (a *App) CreateCoS(ctx context.Context, in CreateCoSInput) (CreateCoSResult, error) {
	runtimeName := strings.TrimSpace(in.Runtime)
	if runtimeName == "" {
		return CreateCoSResult{}, shared.BadArg("runtime is required (dsh|codex|claude|pi|opencode)")
	}
	if !shared.IsRuntime(runtimeName) {
		return CreateCoSResult{}, shared.BadArg("unsupported runtime " + runtimeName + " (want dsh|codex|claude|pi|opencode; fake for dev/E2E)")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = DefaultCoSName
	}
	if len(name) > agents.NameMaxLen {
		return CreateCoSResult{}, shared.BadArg("name is too long")
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = strings.TrimSpace(in.SystemPrompt)
	}
	if prompt == "" {
		// M9: a new cos starts from the embedded default persona; the boss
		// can edit it later (fixed layers are always injected separately).
		prompt = agents.DefaultCoSPersona()
	}
	// Skills v2: omitted/blank selection takes the enabled subset of the role
	// defaults from the repository (disabled/deleted defaults are skipped, all
	// disabled yields 0 skills); an explicit non-empty selection is validated
	// strictly and never silently ignores unknown/disabled ids.
	skillIDs := nonBlankSkillIDs(in.Skills)
	var normalizedSkills []string
	var serr *shared.Error
	if len(skillIDs) == 0 {
		normalizedSkills, serr = a.enabledDefaultSkillIDs(ctx, agents.DefaultCoSSkillIDs)
	} else {
		normalizedSkills, serr = a.validateSkillSelection(ctx, skillIDs)
	}
	if serr != nil {
		return CreateCoSResult{}, serr
	}

	nodeID := strings.TrimSpace(in.NodeID)
	var placementNode shared.Node
	if a.nodeExecution {
		node, nerr := a.resolveNodeForCreate(ctx, nodeID)
		if nerr != nil {
			return CreateCoSResult{}, nerr
		}
		nodeID = node.ID
		placementNode = node
	}

	// Fast-path existence check for a clean 409 before doing any work.
	if _, hasSec, serr := a.store.GetAgentByRole(ctx, shared.RoleCoS); serr != nil {
		return CreateCoSResult{}, internal(serr)
	} else if hasSec {
		return CreateCoSResult{}, cosExistsError()
	}
	if existing, found, gerr := a.store.GetAgent(ctx, CoSAgentID); gerr != nil {
		return CreateCoSResult{}, internal(gerr)
	} else if found {
		if existing.Role == shared.RoleCoS {
			return CreateCoSResult{}, cosExistsError()
		}
		return CreateCoSResult{}, shared.Conflict("agent id 'cos' is reserved for the cos")
	}

	now := nowString()
	cfg := agents.Config{
		Role:     shared.RoleCoS,
		Runtime:  runtimeName,
		Model:    strings.TrimSpace(in.Model),
		Provider: strings.TrimSpace(in.Provider),
		Prompt:   prompt,
		Skills:   normalizedSkills,
		Language: "zh",
	}
	if a.nodeExecution {
		if vErr := validateNodeRuntimeModel(placementNode, cfg.Runtime, cfg.Model); vErr != nil {
			return CreateCoSResult{}, vErr
		}
	}
	if verr := agents.Validate(cfg); verr != nil {
		return CreateCoSResult{}, verr
	}
	cfgRaw := agents.Encode(cfg)
	rawToken, hash := token.Generate(token.KindAgent)

	agent := shared.Agent{
		ID:        CoSAgentID,
		Role:      shared.RoleCoS,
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
		{ID: id.New("mbr"), RoomID: bossRoomID, AgentID: CoSAgentID, Role: shared.RoleCoS, DisplayName: name, JoinedAt: now},
	}

	var backfilledRooms []string
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		// Re-check inside the immediate transaction: concurrent creators serialize
		// on SQLite's write lock; the partial unique index is the final backstop.
		if _, has, gerr := q.GetAgentByRole(ctx, shared.RoleCoS); gerr != nil {
			return gerr
		} else if has {
			return cosExistsError()
		}
		if _, hasRoom, rerr := q.BossRoom(ctx); rerr != nil {
			return rerr
		} else if hasRoom {
			return cosExistsError()
		}
		if err := q.CreateAgent(ctx, agent, string(cfgRaw)); err != nil {
			return err
		}
		if err := q.ReplaceAgentToken(ctx, CoSAgentID, hash, now); err != nil {
			return err
		}
		if err := q.CreateRoom(ctx, bossRoom, bossMembers); err != nil {
			return err
		}

		// Backfill: every existing leader room, acceptance room, and still-open
		// meeting room gets the cos as a member (M7 D4 §9.7).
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
			if _, member, merr := q.GetRoomMemberByAgent(ctx, room.ID, CoSAgentID); merr != nil {
				return merr
			} else if member {
				continue
			}
			if err := q.AddRoomMember(ctx, shared.RoomMember{
				ID: id.New("mbr"), RoomID: room.ID, AgentID: CoSAgentID,
				Role: shared.RoleCoS, DisplayName: name, JoinedAt: now,
			}); err != nil {
				return err
			}
			backfilledRooms = append(backfilledRooms, room.ID)
		}

		// CoS site is fixed to CoS Chat (the unique boss room). Boss has no
		// site row; no site change event is emitted for the fixed setup.
		if err := q.SetSite(ctx, CoSAgentID, bossRoomID, now); err != nil {
			return err
		}

		return a.auditWith(ctx, q, shared.BossMemberID, "cos.create", CoSAgentID, "", "",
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
			return CreateCoSResult{}, e
		}
		if sqlite.IsUniqueViolation(err) {
			return CreateCoSResult{}, cosExistsError()
		}
		return CreateCoSResult{}, internal(err)
	}

	if err := a.writeAgentFile(agent, rawToken); err != nil {
		return CreateCoSResult{}, internal(err)
	}
	// Post-commit side effects follow CreateLeader's pattern.
	a.publish("agent.status", map[string]any{"agent": agent, "reason": "created"})
	// CoS starts fixed in CoS Chat: publish its site.changed so SSE-driven
	// clients refetch /sites (Boss has no site event).
	a.PublishSiteChanges(ctx, []SiteChange{{
		AgentID:       CoSAgentID,
		Role:          shared.RoleCoS,
		CurrentRoomID: bossRoomID,
		Reason:        SiteReasonRoomEnter,
		Actor:         shared.BossMemberID,
	}})
	a.gitTrigger("onboarding", name)

	info, ierr := a.GetCoS(ctx)
	if ierr != nil {
		return CreateCoSResult{}, ierr
	}
	return CreateCoSResult{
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
