package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"agent-groups/internal/domain/shared"
)

// roomMemberView is the compact read-only member shape shared by the
// room_members MCP tool and whoami.currentRoomMembers. It exposes only what a
// peer needs to address a collaborator (role, display name, joined time, and
// for agent members their agentId + lifecycle status); tokens, configs,
// sessions and other agent internals are never included.
//
// Agent members that are archived keep their room_members row and are reported
// with status "archived"; legacy rows whose agent record no longer exists are
// reported with status "left". The synthetic boss member has no agentId or
// status (boss is a human principal, not an agent).
type roomMemberView struct {
	Role        string `json:"role"`
	DisplayName string `json:"displayName"`
	AgentID     string `json:"agentId,omitempty"`
	JoinedAt    string `json:"joinedAt"`
	Status      string `json:"status,omitempty"`
}

const roomMemberStatusLeft = "left"

func registerRoomMembersTool() {
	registerTool("room_members", "列出房间成员（boss/leader/secretary/niuma）：role、displayName、joinedAt，agent 成员另含 agentId 与 status（idle/running/stopped/error/archived 等；归档成员仍保留为 archived，缺失 agent 记录标 left）。仅房间成员可查；默认当前房间；只读、不写审计。", `{
		"type":"object",
		"properties":{
			"roomId":{"type":"string","description":"房间 id；省略时用当前房间"}
		},
		"additionalProperties":false}`, toolRoomMembers)
}

func toolRoomMembers(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RoomID string `json:"roomId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	room, rerr := a.resolveRoom(ctx, agent, strings.TrimSpace(args.RoomID))
	if rerr != nil {
		return nil, rerr
	}
	if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
		return nil, merr
	}
	members, verr := a.roomMemberViews(ctx, room.ID)
	if verr != nil {
		return nil, verr
	}
	return map[string]any{"roomId": room.ID, "members": members}, nil
}

// roomMemberViews resolves the current membership of one room with each agent
// member's live status. Read-only: it never writes rows, cursors or audits.
// The order is deterministic: joinedAt ascending, then role (boss → leader →
// secretary → niuma → other), role name, agentId, displayName, status.
func (a *App) roomMemberViews(ctx context.Context, roomID string) ([]roomMemberView, *shared.Error) {
	rows, err := a.store.RoomMembers(ctx, roomID)
	if err != nil {
		return nil, internal(err)
	}
	out := make([]roomMemberView, 0, len(rows))
	for _, m := range rows {
		v := roomMemberView{Role: m.Role, DisplayName: m.DisplayName, JoinedAt: m.JoinedAt}
		if strings.TrimSpace(m.AgentID) != "" {
			v.AgentID = m.AgentID
			agent, found, gerr := a.store.GetAgent(ctx, m.AgentID)
			if gerr != nil {
				return nil, internal(gerr)
			}
			if found {
				v.Status = agent.Status
				if v.Status == "" {
					v.Status = "unknown"
				}
				if strings.TrimSpace(v.DisplayName) == "" {
					v.DisplayName = agent.Name
				}
			} else {
				v.Status = roomMemberStatusLeft
			}
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return roomMemberViewLess(out[i], out[j])
	})
	return out, nil
}

func roomMemberRoleRank(role string) int {
	switch role {
	case shared.RoleBoss:
		return 0
	case shared.RoleLeader:
		return 1
	case shared.RoleSecretary:
		return 2
	case shared.RoleNiuma:
		return 3
	default:
		return 4
	}
}

func roomMemberViewLess(a, b roomMemberView) bool {
	if a.JoinedAt != b.JoinedAt {
		return a.JoinedAt < b.JoinedAt
	}
	if ar, br := roomMemberRoleRank(a.Role), roomMemberRoleRank(b.Role); ar != br {
		return ar < br
	}
	if a.Role != b.Role {
		return a.Role < b.Role
	}
	if a.AgentID != b.AgentID {
		return a.AgentID < b.AgentID
	}
	if a.DisplayName != b.DisplayName {
		return a.DisplayName < b.DisplayName
	}
	return a.Status < b.Status
}
