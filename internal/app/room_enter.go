package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

func registerRoomEnterTool() {
	registerTool("room_enter", "显式切换自己的 site（当前房间）：必须是成员且房间 open；打开页面/查看不要调用。secretary 调用不移动，返回 boss 当前 site。", `{
		"type":"object","properties":{"roomId":{"type":"string"}},"required":["roomId"],"additionalProperties":false}`, toolRoomEnter)
}

// RoomEnter implements the explicit room_enter site switch (M7 D3 §13.1):
// membership + open room required; only the caller's own site changes. The
// secretary has no independent site — the call is a no-op returning the boss's
// current site/room. Reading a room never calls this.
func (a *App) RoomEnter(ctx context.Context, agentID, roomID string) (map[string]any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	roomID = strings.TrimSpace(roomID)
	if roomID == "" {
		return nil, shared.BadArg("roomId is required")
	}
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("room not found")
	}
	if agent.Role == shared.RoleSecretary {
		// Secretary site always equals boss site: return it, move nobody.
		site, serr := a.CurrentSite(ctx, shared.BossMemberID)
		if serr != nil {
			return nil, serr
		}
		return map[string]any{
			"roomId":               site.CurrentRoomID,
			"currentRoomId":        site.CurrentRoomID,
			"previousRoomId":       site.CurrentRoomID,
			"room":                 site.Room,
			"secretaryFollowsBoss": true,
			"noOp":                 true,
		}, nil
	}
	if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
		return nil, merr
	}
	if room.Status == shared.RoomClosed {
		return nil, shared.NewError(shared.CodeRoomClosed, "room is closed").WithHint("closed rooms are read-only")
	}
	var (
		previousID string
		changes    []SiteChange
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		prev, _, _, rerr := a.resolveSiteRoomID(ctx, q, agentID)
		if rerr != nil {
			return rerr
		}
		previousID = prev
		cs, serr := a.ApplySiteChangeTx(ctx, q, agentID, room.ID, SiteReasonRoomEnter, agentID, "")
		if serr != nil {
			return serr
		}
		changes = cs
		return a.auditWith(ctx, q, agentID, "room.enter", room.ID, room.ID, "", map[string]any{
			"from": prev, "to": room.ID, "roomId": room.ID, "kind": room.Kind,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.PublishSiteChanges(ctx, changes)
	return map[string]any{
		"roomId":         room.ID,
		"previousRoomId": previousID,
		"currentRoomId":  room.ID,
		"room":           room,
	}, nil
}

func toolRoomEnter(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RoomID string `json:"roomId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	return a.RoomEnter(ctx, agentID, args.RoomID)
}
