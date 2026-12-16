package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// MeetingCreateInput is the meeting_request / meeting_create argument set
// (and the POST /api/v1/meetings body).
type MeetingCreateInput struct {
	Title          string   `json:"title"`
	Agenda         string   `json:"agenda,omitempty"`
	ParticipantIDs []string `json:"participantIds,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	RequirementID  string   `json:"requirementId,omitempty"`
}

func registerMeetingTools() {
	registerTool("meeting_request", "发起会议请求（仅 leader，仅在其 leader 房）：写 meeting_request 卡片 + requested 会议，不建 room、不改 site、不产生待办。", `{
		"type":"object","properties":{
			"title":{"type":"string","description":"会议主题"},
			"agenda":{"type":"string","description":"议题清单（可选）"},
			"participantIds":{"type":"array","items":{"type":"string"},"description":"被邀请的 leader/niuma agentId 数组（可空；boss+secretary+发起者自动加入）"},
			"projectId":{"type":"string","description":"关联项目（可选）"},
			"requirementId":{"type":"string","description":"关联需求（可选）"}
		},"required":["title"],"additionalProperties":false}`, toolMeetingRequest)
	registerTool("meeting_confirm", "确认会议请求（仅 secretary；boss 用 HTTP）：建 meeting room + 全员入场 + 记 preMeetingSite；幂等。", `{
		"type":"object","properties":{"meetingId":{"type":"string"}},"required":["meetingId"],"additionalProperties":false}`, toolMeetingConfirm)
	registerTool("meeting_create", "直接创建会议（仅 secretary；boss 用 HTTP）：立即建 room + 全员入场 + preMeetingSite。", `{
		"type":"object","properties":{
			"title":{"type":"string"},
			"agenda":{"type":"string"},
			"participantIds":{"type":"array","items":{"type":"string"}},
			"projectId":{"type":"string"},
			"requirementId":{"type":"string"}
		},"required":["title"],"additionalProperties":false}`, toolMeetingCreate)
	registerTool("meeting_close", "关闭/取消会议（仅 secretary；boss 用 HTTP）：open→closed 回位，requested→cancelled；无纪要校验。", `{
		"type":"object","properties":{
			"meetingId":{"type":"string"},
			"roomId":{"type":"string"}
		},"additionalProperties":false}`, toolMeetingClose)
}

// ----- shared meeting helpers -----

// meetingActor resolves a meeting control actor: 'boss' (HTTP) or the secretary
// agent (MCP). Other roles get TOOL_FORBIDDEN.
func (a *App) meetingActor(ctx context.Context, actorID string) (actorInfo, error) {
	if actorID == shared.BossMemberID {
		return bossActor(), nil
	}
	agent, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return actorInfo{}, internal(err)
	}
	if !found {
		return actorInfo{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	if agent.Role != shared.RoleSecretary {
		return actorInfo{}, shared.ForbiddenTool("meeting confirm/create/close is allowed for boss or secretary only")
	}
	return agentActor(agent), nil
}

func meetingStatusValid(status string) bool {
	switch status {
	case shared.MeetingRequested, shared.MeetingOpen, shared.MeetingClosed, shared.MeetingCancelled:
		return true
	}
	return false
}

// meetingWithParticipants fills the Name projection of every participant and
// returns a copy with Participants populated.
func (a *App) meetingWithParticipants(ctx context.Context, m shared.Meeting) shared.Meeting {
	ps, err := a.store.ListMeetingParticipants(ctx, m.ID)
	if err != nil {
		a.log.Warn("list meeting participants failed", "meetingId", m.ID, "error", err)
		return m
	}
	m.Participants = a.fillParticipantNames(ctx, ps)
	return m
}

func (a *App) fillParticipantNames(ctx context.Context, ps []shared.MeetingParticipant) []shared.MeetingParticipant {
	out := make([]shared.MeetingParticipant, 0, len(ps))
	for _, p := range ps {
		if p.AgentID == shared.BossMemberID {
			p.Name = "Boss"
		} else if ag, found, err := a.store.GetAgent(ctx, p.AgentID); err == nil && found {
			p.Name = ag.Name
		}
		out = append(out, p)
	}
	return out
}

// participantNames fills names using a transaction-safe query handle.
func participantNames(ctx context.Context, q ports.Queries, ps []shared.MeetingParticipant) []shared.MeetingParticipant {
	out := make([]shared.MeetingParticipant, 0, len(ps))
	for _, p := range ps {
		if p.AgentID == shared.BossMemberID {
			p.Name = "Boss"
		} else if ag, found, err := q.GetAgent(ctx, p.AgentID); err == nil && found {
			p.Name = ag.Name
		}
		out = append(out, p)
	}
	return out
}

// validateMeetingInvites validates participantIds: only leaders and niuma are
// inviteable, unknown/archived agents are invalid, and duplicates are collapsed
// (first occurrence wins). The boss, the secretary and the requester are always
// auto-included, so naming them explicitly is accepted and simply deduplicated.
// Invalid references are rejected with MEETING_PARTICIPANT_INVALID.
func (a *App) validateMeetingInvites(ctx context.Context, ids []string) ([]string, *shared.Error) {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, raw := range ids {
		target := strings.TrimSpace(raw)
		if target == "" {
			return nil, shared.NewError(shared.CodeMeetingParticipantInvalid, "participantIds contains an empty id")
		}
		if seen[target] {
			continue // dedupe (boss/secretary/requester are auto-included too)
		}
		seen[target] = true
		if target == shared.BossMemberID {
			continue // always auto-included
		}
		ag, found, err := a.store.GetAgent(ctx, target)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			return nil, shared.NewError(shared.CodeMeetingParticipantInvalid, "unknown participant: "+target)
		}
		if ag.Status == shared.AgentArchived {
			return nil, shared.NewError(shared.CodeMeetingParticipantInvalid, "participant is archived: "+target)
		}
		if ag.Role == shared.RoleSecretary {
			continue // always auto-included
		}
		if ag.Role != shared.RoleLeader && ag.Role != shared.RoleNiuma {
			return nil, shared.NewError(shared.CodeMeetingParticipantInvalid, "participant must be a leader or niuma: "+target)
		}
		out = append(out, target)
	}
	return out, nil
}

// validateMeetingProjectRequirement checks optional projectId/requirementId.
func (a *App) validateMeetingProjectRequirement(ctx context.Context, projectID, requirementID string) (string, string, *shared.Error) {
	projectID = strings.TrimSpace(projectID)
	requirementID = strings.TrimSpace(requirementID)
	if projectID != "" {
		if _, found, err := a.store.GetProject(ctx, projectID); err != nil {
			return "", "", internal(err)
		} else if !found {
			return "", "", shared.NotFound("project not found")
		}
	}
	if requirementID != "" {
		req, found, err := a.store.GetRequirement(ctx, requirementID)
		if err != nil {
			return "", "", internal(err)
		}
		if !found {
			return "", "", shared.NotFound("requirement not found")
		}
		if projectID == "" {
			projectID = req.ProjectID
		} else if req.ProjectID != projectID {
			return "", "", shared.BadArg("requirement does not belong to project")
		}
	}
	return projectID, requirementID, nil
}

// ----- meeting_request (leader MCP) -----

func toolMeetingRequest(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var in MeetingCreateInput
	if derr := decodeArgs(raw, &in); derr != nil {
		return nil, derr
	}
	m, err := a.RequestMeeting(ctx, agentID, in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"meetingId": m.ID, "status": m.Status}, nil
}

// RequestMeeting is the leader meeting_request use case (M7 D3 §13.4): validate
// the leader + its leader room + participants, write the requested meeting row
// and the meeting_request card message. No room is created, no site changes,
// no todo (CR-004).
func (a *App) RequestMeeting(ctx context.Context, leaderID string, in MeetingCreateInput) (shared.Meeting, error) {
	agent, found, err := a.store.GetAgent(ctx, leaderID)
	if err != nil {
		return shared.Meeting{}, internal(err)
	}
	if !found {
		return shared.Meeting{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	if agent.Role != shared.RoleLeader {
		return shared.Meeting{}, shared.ForbiddenTool("meeting_request is only allowed for leaders")
	}
	room, ok, rerr := a.store.LeaderRoomForAgent(ctx, leaderID)
	if rerr != nil {
		return shared.Meeting{}, internal(rerr)
	}
	if !ok {
		return shared.Meeting{}, shared.NotFound("leader room not found")
	}
	// meeting_request is only allowed while the leader's effective site is its
	// own leader room (M7 D3 §13.4; no nested meeting requests from a meeting
	// room, no request from the office/elsewhere).
	currentSite, _, siteOK, serr := a.resolveSiteRoomID(ctx, a.store, leaderID)
	if serr != nil {
		return shared.Meeting{}, internal(serr)
	}
	if !siteOK || currentSite != room.ID {
		return shared.Meeting{}, shared.ForbiddenTool("meeting_request is only allowed in the leader's own leader room").
			WithHint("room_enter your leader room first, or ask boss/secretary to create the meeting")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return shared.Meeting{}, shared.BadArg("title is required")
	}
	invited, verr := a.validateMeetingInvites(ctx, in.ParticipantIDs)
	if verr != nil {
		return shared.Meeting{}, verr
	}
	projectID, requirementID, perr := a.validateMeetingProjectRequirement(ctx, in.ProjectID, in.RequirementID)
	if perr != nil {
		return shared.Meeting{}, perr
	}
	agenda := strings.TrimSpace(in.Agenda)
	now := nowString()
	meetingID := id.New("mtg")

	// Participants: boss + secretary (if any) + requester + invitees. The
	// auto-included principals are deduplicated against participantIds, so
	// naming boss/secretary/the requester explicitly is accepted.
	participants := []shared.MeetingParticipant{
		{MeetingID: meetingID, AgentID: shared.BossMemberID, Role: shared.RoleBoss, Name: "Boss", JoinedAt: now},
	}
	included := map[string]bool{shared.BossMemberID: true, leaderID: true}
	if sec, has, serr := a.secretaryAgent(ctx); serr != nil {
		return shared.Meeting{}, serr
	} else if has {
		participants = append(participants, shared.MeetingParticipant{MeetingID: meetingID, AgentID: sec.ID, Role: shared.RoleSecretary, Name: sec.Name, JoinedAt: now})
		included[sec.ID] = true
	}
	participants = append(participants, shared.MeetingParticipant{MeetingID: meetingID, AgentID: leaderID, Role: shared.RoleLeader, Name: agent.Name, JoinedAt: now})
	cardParticipants := []string{leaderID}
	for _, invitedID := range invited {
		if included[invitedID] {
			continue
		}
		included[invitedID] = true
		ag, _, _ := a.store.GetAgent(ctx, invitedID)
		participants = append(participants, shared.MeetingParticipant{MeetingID: meetingID, AgentID: ag.ID, Role: ag.Role, Name: ag.Name, JoinedAt: now})
		cardParticipants = append(cardParticipants, ag.ID)
	}
	meeting := shared.Meeting{
		ID: meetingID, Title: title, Agenda: agenda, CreatedBy: leaderID,
		ProjectID: projectID, RequirementID: requirementID,
		Status: shared.MeetingRequested, CreatedAt: now,
	}
	cardData := map[string]any{
		"meetingId": meetingID, "title": title, "agenda": agenda,
		"participantIds": cardParticipants,
	}
	if projectID != "" {
		cardData["projectId"] = projectID
	}
	if requirementID != "" {
		cardData["requirementId"] = requirementID
	}

	var card shared.Message
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.CreateMeeting(ctx, meeting); err != nil {
			return err
		}
		if err := q.AddMeetingParticipants(ctx, meetingID, participants); err != nil {
			return err
		}
		seq, err := q.LatestSeq(ctx, room.ID, "")
		if err != nil {
			return err
		}
		card = shared.Message{
			ID:         id.New("msg"),
			RoomID:     room.ID,
			Seq:        seq + 1,
			AuthorID:   leaderID,
			AuthorKind: shared.RoleLeader,
			Text:       "会议请求：" + title,
			Kind:       shared.MessageMeetingRequest,
			Data:       json.RawMessage(jsonString(cardData)),
			Mentions:   json.RawMessage("[]"),
			CreatedAt:  now,
		}
		if err := q.InsertMessage(ctx, card); err != nil {
			return err
		}
		if err := q.CursorSet(ctx, leaderID, "room:"+room.ID, card.Seq, now); err != nil {
			return err
		}
		return a.auditWith(ctx, q, leaderID, "meeting.request", meetingID, room.ID, card.ID, map[string]any{
			"meetingId": meetingID, "roomId": room.ID, "title": title, "participantIds": cardParticipants,
			"projectId": projectID, "requirementId": requirementID,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Meeting{}, e
		}
		return shared.Meeting{}, internal(err)
	}
	meeting.Participants = a.fillParticipantNames(ctx, participants)
	a.publish("message.created", map[string]any{"roomId": room.ID, "message": a.DecorateMessage(ctx, card)})
	a.publish("meeting.updated", map[string]any{"meeting": meeting})
	// meeting_request does NOT change any site (leader stays where it was); the
	// card is still queued for members currently sited in the leader room.
	a.fanoutRoomMessage(ctx, room.ID, leaderID, card)
	return meeting, nil
}

// ----- meeting_confirm / meeting_create -----

// ensureRequiredParticipants adds boss + secretary + creator when missing
// (defensive: confirm always yields v1 meetings with boss + secretary).
func (a *App) ensureRequiredParticipants(ctx context.Context, q ports.Queries, m shared.Meeting, existing []shared.MeetingParticipant, now string) ([]shared.MeetingParticipant, error) {
	seen := map[string]bool{}
	for _, p := range existing {
		seen[p.AgentID] = true
	}
	add := func(id, role, name string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		existing = append(existing, shared.MeetingParticipant{MeetingID: m.ID, AgentID: id, Role: role, Name: name, JoinedAt: now})
	}
	add(shared.BossMemberID, shared.RoleBoss, "Boss")
	if sec, has, err := q.GetAgentByRole(ctx, shared.RoleSecretary); err != nil {
		return nil, err
	} else if has {
		add(sec.ID, shared.RoleSecretary, sec.Name)
	}
	if m.CreatedBy != "" && m.CreatedBy != shared.BossMemberID {
		if ag, found, err := q.GetAgent(ctx, m.CreatedBy); err != nil {
			return nil, err
		} else if found {
			add(ag.ID, ag.Role, ag.Name)
		}
	}
	return existing, nil
}

func roomMembersForMeeting(ctx context.Context, q ports.Queries, roomID string, participants []shared.MeetingParticipant, now string) ([]shared.RoomMember, error) {
	members := make([]shared.RoomMember, 0, len(participants))
	for _, p := range participants {
		if p.AgentID == shared.BossMemberID {
			members = append(members, shared.RoomMember{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now})
			continue
		}
		name := p.Name
		if name == "" {
			if ag, found, err := q.GetAgent(ctx, p.AgentID); err == nil && found {
				name = ag.Name
			}
		}
		if name == "" {
			name = p.AgentID
		}
		role := p.Role
		if role == "" {
			role = shared.RoleLeader
		}
		members = append(members, shared.RoomMember{ID: id.New("mbr"), RoomID: roomID, AgentID: p.AgentID, Role: role, DisplayName: name, JoinedAt: now})
	}
	return members, nil
}

// meetingConfirmShape is the confirm/create response shared by HTTP and MCP.
func meetingConfirmShape(m shared.Meeting) map[string]any {
	ps := m.Participants
	if ps == nil {
		ps = []shared.MeetingParticipant{}
	}
	return map[string]any{
		"meetingId": m.ID, "roomId": m.RoomID, "status": m.Status,
		"participants": ps, "entered": true,
	}
}

func toolMeetingConfirm(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		MeetingID string `json:"meetingId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.MeetingID) == "" {
		return nil, shared.BadArg("meetingId is required")
	}
	return a.ConfirmMeeting(ctx, agentID, args.MeetingID)
}

// ConfirmMeeting confirms a requested meeting: creates the meeting room, adds
// members, records every participant's pre_meeting_site_id, moves everyone into
// the room (boss first, secretary follows) and marks the meeting open, in one
// transaction. Replaying confirm on an already-open meeting returns the same
// room without side effects; other states → MEETING_STATE_CONFLICT.
func (a *App) ConfirmMeeting(ctx context.Context, actorID, meetingID string) (map[string]any, error) {
	actor, err := a.meetingActor(ctx, actorID)
	if err != nil {
		return nil, err
	}
	now := nowString()
	var (
		meeting      shared.Meeting
		room         shared.Room
		participants []shared.MeetingParticipant
		changes      []SiteChange
		idempotent   bool
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		m, found, gerr := q.GetMeeting(ctx, meetingID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("meeting not found")
		}
		meeting = m
		existing, perr := q.ListMeetingParticipants(ctx, m.ID)
		if perr != nil {
			return perr
		}
		if m.Status == shared.MeetingOpen {
			// Idempotent replay: no new room / site moves.
			idempotent = true
			participants = existing
			if r, ok, rerr := q.GetRoom(ctx, m.RoomID); rerr == nil && ok {
				room = r
			}
			return nil
		}
		if m.Status != shared.MeetingRequested {
			return shared.NewError(shared.CodeMeetingStateConflict, "meeting is "+m.Status+" and cannot be confirmed").
				WithHint("only a requested meeting can be confirmed")
		}
		all, eerr := a.ensureRequiredParticipants(ctx, q, m, existing, now)
		if eerr != nil {
			return eerr
		}
		// Capture pre-meeting sites BEFORE any participant moves.
		for i := range all {
			if all[i].PreMeetingSiteID == "" {
				if roomID, _, ok, rerr := a.resolveSiteRoomID(ctx, q, all[i].AgentID); rerr == nil && ok {
					all[i].PreMeetingSiteID = roomID
				}
			}
		}
		participants = all
		roomID := id.New("room")
		room = shared.Room{ID: roomID, Kind: shared.RoomMeeting, Title: m.Title, RequirementID: m.RequirementID, Status: shared.RoomOpen, CreatedAt: now}
		members, merr := roomMembersForMeeting(ctx, q, roomID, participants, now)
		if merr != nil {
			return merr
		}
		if err := q.CreateRoom(ctx, room, members); err != nil {
			return err
		}
		if err := q.AddMeetingParticipants(ctx, m.ID, participants); err != nil {
			return err
		}
		for _, p := range participants {
			if err := q.SetMeetingParticipantPreSite(ctx, m.ID, p.AgentID, p.PreMeetingSiteID); err != nil {
				return err
			}
		}
		m.RoomID = roomID
		m.Status = shared.MeetingOpen
		m.ConfirmedAt = now
		m.ConfirmedBy = actor.ID
		if err := q.UpdateMeeting(ctx, m); err != nil {
			return err
		}
		cs, serr := a.EnterMeetingSitesTx(ctx, q, roomID, participants, actor.ID)
		if serr != nil {
			return serr
		}
		changes = cs
		meeting = m
		return a.auditWith(ctx, q, actor.ID, "meeting.confirm", m.ID, roomID, "", map[string]any{
			"meetingId": m.ID, "roomId": roomID, "title": m.Title,
			"participants": participantIDs(participants),
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	meeting = a.meetingWithParticipants(ctx, meeting)
	if idempotent {
		return meetingConfirmShape(meeting), nil
	}
	a.publish("meeting.updated", map[string]any{"meeting": meeting})
	a.publish("room.updated", map[string]any{"room": room})
	if cardMsg, ok, cerr := a.MeetingRequestCardMessage(ctx, meeting); cerr == nil && ok {
		a.PublishCardUpdate(ctx, cardMsg.RoomID, cardMsg.ID)
	}
	a.PublishSiteChanges(ctx, changes)
	return meetingConfirmShape(meeting), nil
}

func participantIDs(ps []shared.MeetingParticipant) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.AgentID)
	}
	return out
}

func toolMeetingCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var in MeetingCreateInput
	if derr := decodeArgs(raw, &in); derr != nil {
		return nil, derr
	}
	return a.CreateMeetingDirect(ctx, agentID, in)
}

// CreateMeetingDirect creates an open meeting directly (boss HTTP POST
// /meetings or secretary MCP meeting_create): room + members + pre-meeting
// sites + everyone enters, in one transaction.
func (a *App) CreateMeetingDirect(ctx context.Context, actorID string, in MeetingCreateInput) (map[string]any, error) {
	actor, err := a.meetingActor(ctx, actorID)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, shared.BadArg("title is required")
	}
	invited, verr := a.validateMeetingInvites(ctx, in.ParticipantIDs)
	if verr != nil {
		return nil, verr
	}
	projectID, requirementID, perr := a.validateMeetingProjectRequirement(ctx, in.ProjectID, in.RequirementID)
	if perr != nil {
		return nil, perr
	}
	agenda := strings.TrimSpace(in.Agenda)
	now := nowString()
	meetingID := id.New("mtg")
	meeting := shared.Meeting{
		ID: meetingID, Title: title, Agenda: agenda, CreatedBy: actor.ID,
		ProjectID: projectID, RequirementID: requirementID,
		Status: shared.MeetingOpen, CreatedAt: now, ConfirmedAt: now, ConfirmedBy: actor.ID,
	}
	participants := []shared.MeetingParticipant{
		{MeetingID: meetingID, AgentID: shared.BossMemberID, Role: shared.RoleBoss, Name: "Boss", JoinedAt: now},
	}
	included := map[string]bool{shared.BossMemberID: true}
	if sec, has, serr := a.secretaryAgent(ctx); serr != nil {
		return nil, serr
	} else if has {
		participants = append(participants, shared.MeetingParticipant{MeetingID: meetingID, AgentID: sec.ID, Role: shared.RoleSecretary, Name: sec.Name, JoinedAt: now})
		included[sec.ID] = true
	}
	if actor.Role == shared.RoleSecretary {
		if ag, found, _ := a.store.GetAgent(ctx, actor.ID); found && !included[ag.ID] {
			included[ag.ID] = true
			participants = append(participants, shared.MeetingParticipant{MeetingID: meetingID, AgentID: ag.ID, Role: ag.Role, Name: ag.Name, JoinedAt: now})
		}
	}
	for _, invitedID := range invited {
		if included[invitedID] {
			continue
		}
		included[invitedID] = true
		ag, _, _ := a.store.GetAgent(ctx, invitedID)
		participants = append(participants, shared.MeetingParticipant{MeetingID: meetingID, AgentID: ag.ID, Role: ag.Role, Name: ag.Name, JoinedAt: now})
	}

	var (
		room    shared.Room
		changes []SiteChange
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		// Capture pre-meeting sites before any move.
		for i := range participants {
			if roomID, _, ok, rerr := a.resolveSiteRoomID(ctx, q, participants[i].AgentID); rerr == nil && ok {
				participants[i].PreMeetingSiteID = roomID
			}
		}
		roomID := id.New("room")
		room = shared.Room{ID: roomID, Kind: shared.RoomMeeting, Title: title, RequirementID: requirementID, Status: shared.RoomOpen, CreatedAt: now}
		members, merr := roomMembersForMeeting(ctx, q, roomID, participants, now)
		if merr != nil {
			return merr
		}
		if err := q.CreateRoom(ctx, room, members); err != nil {
			return err
		}
		meeting.RoomID = roomID
		if err := q.CreateMeeting(ctx, meeting); err != nil {
			return err
		}
		if err := q.AddMeetingParticipants(ctx, meetingID, participants); err != nil {
			return err
		}
		cs, serr := a.EnterMeetingSitesTx(ctx, q, roomID, participants, actor.ID)
		if serr != nil {
			return serr
		}
		changes = cs
		return a.auditWith(ctx, q, actor.ID, "meeting.create", meetingID, roomID, "", map[string]any{
			"meetingId": meetingID, "roomId": roomID, "title": title, "participants": participantIDs(participants),
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	meeting.Participants = a.fillParticipantNames(ctx, participants)
	a.publish("meeting.updated", map[string]any{"meeting": meeting})
	a.publish("room.updated", map[string]any{"room": room})
	a.PublishSiteChanges(ctx, changes)
	return meetingConfirmShape(meeting), nil
}

// ----- meeting_close -----

func toolMeetingClose(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		MeetingID string `json:"meetingId"`
		RoomID    string `json:"roomId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	meetingID := strings.TrimSpace(args.MeetingID)
	if meetingID == "" {
		roomID := strings.TrimSpace(args.RoomID)
		if roomID == "" {
			return nil, shared.BadArg("meetingId or roomId is required")
		}
		m, found, err := a.store.GetMeetingByRoom(ctx, roomID)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			return nil, shared.NotFound("meeting not found for room")
		}
		meetingID = m.ID
	}
	return a.CloseMeeting(ctx, agentID, meetingID)
}

// CloseMeeting closes an open meeting (requested → cancelled): room read-only;
// participants still sited in the meeting room go back to their recorded
// pre_meeting_site_id (closed/missing pre → home room), recalled members keep
// their current site; secretary follows boss. No minutes gate. Idempotent on
// already closed/cancelled meetings.
func (a *App) CloseMeeting(ctx context.Context, actorID, meetingID string) (map[string]any, error) {
	actor, err := a.meetingActor(ctx, actorID)
	if err != nil {
		return nil, err
	}
	now := nowString()
	var (
		meeting      shared.Meeting
		changes      []SiteChange
		restored     []string
		stayed       []string
		cancelled    bool
		alreadyEnded bool
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		m, found, gerr := q.GetMeeting(ctx, meetingID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("meeting not found")
		}
		meeting = m
		ps, perr := q.ListMeetingParticipants(ctx, m.ID)
		if perr != nil {
			return perr
		}
		if m.Status == shared.MeetingClosed || m.Status == shared.MeetingCancelled {
			alreadyEnded = true
			cancelled = m.Status == shared.MeetingCancelled
			return nil
		}
		if m.Status == shared.MeetingRequested {
			// Cancel the pending request: no room, no site change.
			m.Status = shared.MeetingCancelled
			m.ClosedAt = now
			m.ClosedBy = actor.ID
			if err := q.UpdateMeeting(ctx, m); err != nil {
				return err
			}
			meeting = m
			cancelled = true
			return a.auditWith(ctx, q, actor.ID, "meeting.decline", m.ID, "", "", map[string]any{
				"meetingId": m.ID, "title": m.Title, "previousStatus": shared.MeetingRequested,
			})
		}
		if m.Status != shared.MeetingOpen {
			return shared.NewError(shared.CodeMeetingStateConflict, "meeting is "+m.Status+" and cannot be closed")
		}
		for _, p := range ps {
			cur := a.rawSiteRoom(ctx, q, p.AgentID)
			if cur == "" {
				if r, _, ok, rerr := a.resolveSiteRoomID(ctx, q, p.AgentID); rerr == nil && ok {
					cur = r
				}
			}
			if cur == m.RoomID {
				restored = append(restored, p.AgentID)
			} else {
				stayed = append(stayed, p.AgentID)
			}
		}
		if err := q.CloseRoom(ctx, m.RoomID, now); err != nil {
			return err
		}
		cs, rerr := a.RestoreMeetingSitesTx(ctx, q, m, ps, actor.ID)
		if rerr != nil {
			return rerr
		}
		changes = cs
		m.Status = shared.MeetingClosed
		m.ClosedAt = now
		m.ClosedBy = actor.ID
		if err := q.UpdateMeeting(ctx, m); err != nil {
			return err
		}
		meeting = m
		return a.auditWith(ctx, q, actor.ID, "meeting.close", m.ID, m.RoomID, "", map[string]any{
			"meetingId": m.ID, "roomId": m.RoomID, "title": m.Title, "restored": restored, "stayed": stayed,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	meeting = a.meetingWithParticipants(ctx, meeting)
	if alreadyEnded {
		out := map[string]any{"meetingId": meeting.ID, "status": meeting.Status, "restored": []string{}, "stayed": []string{}}
		if meeting.RoomID != "" {
			out["roomId"] = meeting.RoomID
		}
		return out, nil
	}
	a.publish("meeting.updated", map[string]any{"meeting": meeting})
	if !cancelled && meeting.RoomID != "" {
		if room, ok, rerr := a.store.GetRoom(ctx, meeting.RoomID); rerr == nil && ok {
			a.publish("room.closed", map[string]any{"room": room})
		}
	}
	if cardMsg, ok, cerr := a.MeetingRequestCardMessage(ctx, meeting); cerr == nil && ok {
		a.PublishCardUpdate(ctx, cardMsg.RoomID, cardMsg.ID)
	}
	a.PublishSiteChanges(ctx, changes)
	out := map[string]any{
		"meetingId": meeting.ID, "status": meeting.Status,
		"restored": nonNilStrings(restored), "stayed": nonNilStrings(stayed),
	}
	if meeting.RoomID != "" {
		out["roomId"] = meeting.RoomID
	}
	return out, nil
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// closeMeetingByRoom is the POST /rooms/{id}/close meeting path. Meeting rooms
// from pre-v7 data may have no meeting row (old meetings are dropped): those
// are simply closed read-only.
func (a *App) closeMeetingByRoom(ctx context.Context, roomID string, actor actorInfo) (map[string]any, error) {
	m, found, err := a.store.GetMeetingByRoom(ctx, roomID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		now := nowString()
		if err := a.store.CloseRoom(ctx, roomID, now); err != nil {
			return nil, internal(err)
		}
		if room, ok, rerr := a.store.GetRoom(ctx, roomID); rerr == nil && ok {
			a.publish("room.closed", map[string]any{"room": room})
		}
		return map[string]any{"roomId": roomID, "status": shared.MeetingClosed}, nil
	}
	if actor.ID == shared.BossMemberID {
		return a.CloseMeeting(ctx, shared.BossMemberID, m.ID)
	}
	return a.CloseMeeting(ctx, actor.ID, m.ID)
}

// ----- reads (used by B3 HTTP handlers) -----

// ListMeetings returns global meetings (requested|open|closed by default;
// cancelled only when explicitly requested), newest first, with participants.
func (a *App) ListMeetings(ctx context.Context, statusFilter, projectID string) ([]shared.Meeting, error) {
	statusFilter = strings.TrimSpace(statusFilter)
	var statuses []string
	if statusFilter == "" {
		statuses = []string{shared.MeetingRequested, shared.MeetingOpen, shared.MeetingClosed}
	} else {
		for _, raw := range strings.Split(statusFilter, ",") {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			if !meetingStatusValid(s) {
				return nil, shared.BadArg("status must be requested|open|closed|cancelled")
			}
			statuses = append(statuses, s)
		}
		if len(statuses) == 0 {
			statuses = []string{shared.MeetingRequested, shared.MeetingOpen, shared.MeetingClosed}
		}
	}
	list, err := a.store.ListMeetings(ctx, statuses, strings.TrimSpace(projectID))
	if err != nil {
		return nil, internal(err)
	}
	for i := range list {
		list[i] = a.meetingWithParticipants(ctx, list[i])
	}
	return list, nil
}

// GetMeetingDetail returns one meeting with participants.
func (a *App) GetMeetingDetail(ctx context.Context, meetingID string) (shared.Meeting, error) {
	m, found, err := a.store.GetMeeting(ctx, meetingID)
	if err != nil {
		return shared.Meeting{}, internal(err)
	}
	if !found {
		return shared.Meeting{}, shared.NotFound("meeting not found")
	}
	return a.meetingWithParticipants(ctx, m), nil
}

// MeetingByRoom returns the meeting row for a meeting room (kept for the room
// detail projection and callers).
func (a *App) MeetingByRoom(ctx context.Context, roomID string) (shared.Meeting, bool, error) {
	m, found, err := a.store.GetMeetingByRoom(ctx, roomID)
	if err != nil {
		return shared.Meeting{}, false, internal(err)
	}
	if !found {
		return shared.Meeting{}, false, nil
	}
	return a.meetingWithParticipants(ctx, m), true, nil
}
