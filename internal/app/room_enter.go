package app

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/shared"
)

func registerRoomEnterTool() {
	registerTool("room_enter", "切换当前活跃房间（room_read/room_say 的默认房间；D3 §2.1）。", `{
		"type":"object","properties":{"roomId":{"type":"string"}},"required":["roomId"],"additionalProperties":false}`, toolRoomEnter)
}

// RoomEnter switches the agent's active room (D4 subscriptions row as the
// pointer; full catchingUp/pushing state machine stays in B4/H5).
func (a *App) RoomEnter(ctx context.Context, agentID, roomID string) (map[string]any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	room, rerr := a.resolveRoom(ctx, agent, roomID)
	if rerr != nil {
		return nil, rerr
	}
	if merr := a.requireMember(ctx, room.ID, agentID); merr != nil {
		return nil, merr
	}
	if room.Status == shared.RoomClosed {
		return nil, shared.NewError(shared.CodeRoomClosed, "room is closed").WithHint("closed rooms are read-only")
	}
	member, found, err := a.store.GetRoomMemberByAgent(ctx, room.ID, agentID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.Forbidden("agent is not a member of this room")
	}
	prev, hadPrev, err := a.store.GetSubscription(ctx, agentID)
	if err != nil {
		return nil, internal(err)
	}
	now := nowString()
	sub := shared.Subscription{
		AgentID:   agentID,
		MemberID:  member.ID,
		RoomID:    room.ID,
		State:     "pushing",
		Epoch:     1,
		EnteredAt: now,
		UpdatedAt: now,
	}
	if hadPrev {
		sub.Epoch = prev.Epoch + 1
		sub.PreviousRoomID = prev.RoomID
		sub.PreviousMemberID = prev.MemberID
	}
	if err := a.store.UpsertSubscription(ctx, sub); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "room.enter", room.ID,
		map[string]any{"previousRoomId": sub.PreviousRoomID, "epoch": sub.Epoch})
	return map[string]any{
		"roomId":         room.ID,
		"previousRoomId": sub.PreviousRoomID,
		"state":          sub.State,
		"epoch":          sub.Epoch,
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
