package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// threadTaskIDPattern matches explicit task ids (task_<timestamp>_<random>)
// written in a thread root's text (dispatch briefs, handoffs, titles).
var threadTaskIDPattern = regexp.MustCompile(`\btask_[0-9A-Za-z]+(?:_[0-9A-Za-z]+)*`)

// maxThreadTaskScan bounds the recent room messages searched when pointing an
// advisory warning at the sender's own task thread. Best-effort only: a miss
// still returns a generic "talk in the task's own thread" hint.
const maxThreadTaskScan = 1000

// threadTaskIDRefs extracts task ids referenced by one message: handback
// request cards (request.taskId), explicit task-id tokens in text, and a
// data.taskId field when a card carried one.
func threadTaskIDRefs(msg shared.Message) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 2)
	add := func(raw string) {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, part := range msg.Content {
		if part.Request != nil {
			add(part.Request.TaskID)
		}
		if part.Type == "" {
			for _, token := range threadTaskIDPattern.FindAllString(part.Text, -1) {
				add(token)
			}
		}
	}
	if data := cardDataMap(msg.Data); len(data) > 0 {
		if id, ok := data["taskId"].(string); ok {
			add(id)
		}
	}
	return out
}

// threadAnchorTasks resolves the real tasks referenced by a thread root. A
// decision card's referenced request message contributes its handback taskId.
func (a *App) threadAnchorTasks(ctx context.Context, q ports.Queries, root shared.Message) ([]shared.Task, error) {
	ids := threadTaskIDRefs(root)
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	for _, part := range root.Content {
		if part.Decision == nil {
			continue
		}
		requestID := strings.TrimSpace(part.Decision.Request)
		if requestID == "" {
			continue
		}
		req, found, err := q.GetMessage(ctx, requestID)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		for _, id := range threadTaskIDRefs(req) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	out := make([]shared.Task, 0, len(ids))
	for _, id := range ids {
		task, found, err := q.GetTask(ctx, id)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, task)
		}
	}
	return out, nil
}

// findTaskThreadRoot returns the most recent room-level root whose anchor task
// ids include taskID. Best-effort: only recent messages are scanned.
func (a *App) findTaskThreadRoot(ctx context.Context, q ports.Queries, roomID, taskID string) (shared.Message, bool, error) {
	if roomID == "" || taskID == "" {
		return shared.Message{}, false, nil
	}
	latest, err := q.LatestSeq(ctx, roomID, "")
	if err != nil {
		return shared.Message{}, false, err
	}
	start := latest - maxThreadTaskScan
	if start < 0 {
		start = 0
	}
	msgs, err := q.RoomMessagesAfter(ctx, roomID, start, maxThreadTaskScan)
	if err != nil {
		return shared.Message{}, false, err
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		// Only main-level messages can be thread roots.
		if m.ThreadRootID != "" {
			continue
		}
		for _, id := range threadTaskIDRefs(m) {
			if id == taskID {
				return m, true, nil
			}
		}
	}
	return shared.Message{}, false, nil
}

func (a *App) correctThreadForTasks(ctx context.Context, q ports.Queries, roomID string, own []shared.Task) (shared.Message, bool, error) {
	for _, task := range own {
		root, ok, err := a.findTaskThreadRoot(ctx, q, roomID, task.ID)
		if err != nil {
			return shared.Message{}, false, err
		}
		if ok {
			return root, true, nil
		}
	}
	return shared.Message{}, false, nil
}

func taskHintLabel(task shared.Task) string {
	label := task.ID
	if title := strings.TrimSpace(task.Title); title != "" {
		label += "「" + truncateHintRunes(title, 16) + "」"
	}
	return label
}

func taskHintLabelList(tasks []shared.Task) string {
	parts := make([]string, 0, len(tasks))
	for _, task := range tasks {
		parts = append(parts, taskHintLabel(task))
	}
	return strings.Join(parts, "、")
}

func threadRootHintLabel(root shared.Message) string {
	excerpt := strings.TrimSpace(strings.Join(strings.Fields(root.Content.PlainText()), " "))
	if excerpt == "" {
		excerpt = "[message]"
	}
	return fmt.Sprintf("#%d「%s」(thread root %s)", root.Seq, truncateHintRunes(excerpt, 14), root.ID)
}

func truncateHintRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// sayThreadTaskWarning returns an advisory warning when a Niuma posts inside a
// task-anchored thread while every in_progress task they own is a different
// task. Leader/CoS coordination and threads without a task anchor stay silent.
// room_say still succeeds: the warning is a soft pointer, never a rejection.
func (a *App) sayThreadTaskWarning(ctx context.Context, q ports.Queries, agent shared.Agent, roomID string, targets []sayGateTarget) (string, error) {
	if agent.Role != shared.RoleNiuma {
		return "", nil
	}
	owned, err := q.ListTasksByOwner(ctx, agent.ID)
	if err != nil {
		return "", err
	}
	inProgress := make([]shared.Task, 0, 1)
	inProgressIDs := map[string]bool{}
	for _, task := range owned {
		if task.Status == shared.TaskInProgress {
			inProgress = append(inProgress, task)
			inProgressIDs[task.ID] = true
		}
	}
	if len(inProgress) == 0 {
		return "", nil
	}
	lines := make([]string, 0, len(targets))
	for _, target := range targets {
		if target.threadRootID == "" {
			continue
		}
		root, found, gerr := q.GetMessage(ctx, target.threadRootID)
		if gerr != nil {
			return "", gerr
		}
		if !found {
			continue
		}
		anchors, aerr := a.threadAnchorTasks(ctx, q, root)
		if aerr != nil {
			return "", aerr
		}
		if len(anchors) == 0 {
			continue
		}
		matched := false
		for _, anchor := range anchors {
			if inProgressIDs[anchor.ID] {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		lines = append(lines, a.threadTaskMismatchHint(ctx, q, roomID, root, anchors, inProgress))
	}
	return strings.Join(lines, "\n"), nil
}

func (a *App) threadTaskMismatchHint(ctx context.Context, q ports.Queries, roomID string, root shared.Message, anchors, own []shared.Task) string {
	var b strings.Builder
	b.WriteString("你正在处理 ")
	b.WriteString(taskHintLabelList(own))
	b.WriteString("，但当前 thread ")
	b.WriteString(threadRootHintLabel(root))
	b.WriteString(" 锚定的 task 是 ")
	b.WriteString(taskHintLabelList(anchors))
	b.WriteString("。")
	if correct, ok, err := a.correctThreadForTasks(ctx, q, roomID, own); err == nil && ok {
		b.WriteString("正确 thread 是 ")
		b.WriteString(threadRootHintLabel(correct))
		b.WriteString("。")
	} else {
		b.WriteString("请到锚定 ")
		b.WriteString(taskHintLabelList(own))
		b.WriteString(" 的 thread 里回复。")
	}
	b.WriteString("如为跨 task 协调可忽略。")
	return b.String()
}
