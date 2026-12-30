package app

import (
	"context"
	"fmt"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// sayMultiTaskAnchorWarning returns an advisory when one room_say message (or
// the batch as a whole) references two or more distinct task ids. A message
// carrying several task ids mixes the thread's anchor, so each task should get
// its own message/thread. It is advisory only: the send still succeeds.
//
// Task ids come from T1's threadTaskIDRefs (request card taskId, task_ tokens
// in text, data.taskId) and are validated against stored tasks so stray
// task_-looking prose does not warn.
func (a *App) sayMultiTaskAnchorWarning(ctx context.Context, q ports.Queries, msgs []shared.Message) string {
	seen := map[string]bool{}
	order := make([]string, 0, 2)
	for _, msg := range msgs {
		for _, id := range threadTaskIDRefs(msg) {
			if seen[id] {
				continue
			}
			seen[id] = true
			order = append(order, id)
		}
	}
	if len(order) < 2 {
		return ""
	}
	tasks := make([]shared.Task, 0, len(order))
	for _, id := range order {
		task, found, err := q.GetTask(ctx, id)
		if err != nil || !found {
			continue
		}
		tasks = append(tasks, task)
	}
	if len(tasks) < 2 {
		return ""
	}
	return fmt.Sprintf(
		"这次 room_say 引用了多个 task（%s）。一个 thread 只应锚定一个 task：请把每个 task 拆成单独一条消息（不要在同一条里带多个 taskId），并各自在对应 task 的 thread 里回复（reply_to 该 task 的锚点消息），否则 thread 锚点会混杂。本条已照常发出，如为跨 task 汇报可忽略。",
		taskHintLabelList(tasks),
	)
}
