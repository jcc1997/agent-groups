package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// taskDispatchMessageText builds the dispatch / reassign message body for a
// task anchored to its owner's office thread. replyTo is the new message id
// (the thread root) and is the ready-to-use reply entry for the task's
// Handback (room_say reply_to=<replyTo>).
func taskDispatchMessageText(issue shared.Issue, task shared.Task, target shared.Agent, previousOwnerID, replyTo string, reassign bool) string {
	header := "派工"
	if reassign {
		header = "改派"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【%s】%s（taskId: %s）\n", header, task.Title, task.ID)
	fmt.Fprintf(&b, "- issue：#%d %s（%s）\n", issue.Number, issue.Title, issue.ID)
	fmt.Fprintf(&b, "- 负责人：%s（%s）\n", agentDisplayName(target.Name, target.ID), target.ID)
	if reassign && strings.TrimSpace(previousOwnerID) != "" {
		fmt.Fprintf(&b, "- 原负责人：%s\n", previousOwnerID)
	}
	fmt.Fprintf(&b, "- 先 task_read {\"taskId\":\"%s\"} 读 Brief；", task.ID)
	fmt.Fprintf(&b, "回复与交 Handback 用 room_say reply_to=%s（本 thread）", replyTo)
	return b.String()
}

// officeRoomForNiumaTx resolves the shared office (team) room a Niuma belongs
// to: the first office room it is a member of, falling back to its leader's
// office. One office per leader is shared by that leader's niuma.
func officeRoomForNiumaTx(ctx context.Context, q ports.Queries, niumaID string) (shared.Room, bool, error) {
	rooms, err := q.ListRoomsByAgent(ctx, niumaID)
	if err != nil {
		return shared.Room{}, false, err
	}
	for _, room := range rooms {
		if room.Kind == shared.RoomOffice {
			return room, true, nil
		}
	}
	ag, found, gerr := q.GetAgent(ctx, niumaID)
	if gerr != nil || !found || ag.LeaderID == "" {
		return shared.Room{}, false, gerr
	}
	return q.OfficeRoomForLeader(ctx, ag.LeaderID)
}

// attachTaskDispatchAnchorTx inserts the dispatch (or reassign) message into
// the target Niuma's office room as a new thread root and fills the task's
// anchor fields (ThreadRootID / DispatchMessageID / DispatchRoomID) in memory;
// the caller persists the task with UpdateTask inside the same transaction.
//
// It is a no-op (nil message) when the target is not a Niuma or has no open
// office room. The message is an automatic side effect of task_create /
// task_assign, so it bypasses the interactive room_say membership and
// caught-up gates while reusing the same message row + delivery pipeline
// (callers publish + enqueue the returned message after commit).
func (a *App) attachTaskDispatchAnchorTx(ctx context.Context, q ports.Queries, actor, target shared.Agent, issue shared.Issue, task *shared.Task, previousOwnerID string, reassign bool) (*shared.Message, error) {
	if task == nil || target.ID == "" || target.Role != shared.RoleNiuma {
		return nil, nil
	}
	room, found, err := officeRoomForNiumaTx(ctx, q, target.ID)
	if err != nil {
		return nil, err
	}
	if !found || room.Status == shared.RoomClosed {
		return nil, nil
	}
	seq, err := q.LatestSeq(ctx, room.ID, "")
	if err != nil {
		return nil, err
	}
	now := nowString()
	msgID := id.New("msg")
	mentionsJSON, _ := json.Marshal([]string{target.ID})
	msg := shared.Message{
		ID:         msgID,
		RoomID:     room.ID,
		Seq:        seq + 1,
		AuthorID:   actor.ID,
		AuthorKind: actor.Role,
		Content:    shared.TextContent(taskDispatchMessageText(issue, *task, target, previousOwnerID, msgID, reassign)),
		Kind:       shared.MessageText,
		Mentions:   mentionsJSON,
		CreatedAt:  now,
	}
	if err := q.InsertMessage(ctx, msg); err != nil {
		return nil, err
	}
	task.ThreadRootID = msg.ID
	task.DispatchMessageID = msg.ID
	task.DispatchRoomID = room.ID
	return &msg, nil
}

// publishTaskDispatchMessage publishes the freshly inserted dispatch message
// and queues its delivery (call after the attaching transaction commits).
func (a *App) publishTaskDispatchMessage(ctx context.Context, authorAgentID string, raw *shared.Message) {
	if raw == nil {
		return
	}
	msg := a.DecorateMessage(ctx, *raw)
	a.publish("message.created", map[string]any{"roomId": msg.RoomID, "message": msg})
	a.enqueueSendBatch(ctx, msg.RoomID, authorAgentID, []shared.Message{msg}, nil)
}
