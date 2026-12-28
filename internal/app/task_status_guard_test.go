package app

import (
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestNiumaCannotSetTerminalTaskStatus pins AG-12: the task's own Niuma must
// not set done (Handback approval is the only path to done) or cancelled
// (cancellation is a Leader/CoS call and withdraws pending handbacks), through
// either task_status or task_update. The rejection is a BAD_ARG with an
// actionable hint and leaves no task/audit/note/event side effects. Niuma
// non-terminal transitions and Leader/CoS terminal writes keep working.
func TestNiumaCannotSetTerminalTaskStatus(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env
	created := f.createTask(f.leaderA, f.issueA, "guard task", map[string]any{"ownerAgentId": f.workerA})
	taskID := created["id"].(string)
	if created["status"] != shared.TaskInProgress || created["ownerAgentId"] != f.workerA {
		t.Fatalf("guard task setup = %v", created)
	}
	taskNoteCount := func(id string) int {
		t.Helper()
		var n int
		if err := env.db.QueryRow(`SELECT COUNT(*) FROM task_notes WHERE task_id = ?`, id).Scan(&n); err != nil {
			t.Fatalf("count task notes(%s): %v", id, err)
		}
		return n
	}

	beforeTask := f.storedTask(taskID)
	beforeAudits := countAllAudits(t, env)
	beforeNotes := taskNoteCount(taskID)
	beforeEvent := env.app.Bus().LastID()
	cases := []struct {
		name     string
		tool     string
		args     map[string]any
		wantHint []string
	}{
		{"task_status done", "task_status", map[string]any{
			"taskId": taskID, "status": shared.TaskDone, "reason": "done by owner",
		}, []string{`"kind":"handback"`, "room_say", "taskId", "Leader"}},
		{"task_update done", "task_update", map[string]any{
			"taskId": taskID, "status": shared.TaskDone,
		}, []string{`"kind":"handback"`, "room_say", "taskId", "Leader"}},
		{"task_status cancelled", "task_status", map[string]any{
			"taskId": taskID, "status": shared.TaskCancelled,
		}, []string{"Leader", "CoS", "room_say"}},
		{"task_update cancelled", "task_update", map[string]any{
			"taskId": taskID, "status": shared.TaskCancelled,
		}, []string{"Leader", "CoS", "room_say"}},
	}
	for _, tc := range cases {
		_, toolErr := env.callToolFull(f.workerA, tc.tool, tc.args)
		if toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", tc.name, toolErr)
		}
		if strings.TrimSpace(toolErr.Hint) == "" {
			t.Fatalf("%s: missing hint", tc.name)
		}
		for _, want := range tc.wantHint {
			if !strings.Contains(toolErr.Hint, want) {
				t.Fatalf("%s: hint missing %q: %q", tc.name, want, toolErr.Hint)
			}
		}
		if strings.Contains(strings.ToLower(toolErr.Message+" "+toolErr.Hint), "boss") {
			t.Fatalf("%s: team-visible rejection names Boss: %q / %q", tc.name, toolErr.Message, toolErr.Hint)
		}
	}
	if after := f.storedTask(taskID); !reflect.DeepEqual(after, beforeTask) {
		t.Fatalf("rejected terminal status changed task: %+v -> %+v", beforeTask, after)
	}
	if got := countAllAudits(t, env); got != beforeAudits {
		t.Fatalf("rejected terminal status wrote audits: %d -> %d", beforeAudits, got)
	}
	if got := taskNoteCount(taskID); got != beforeNotes {
		t.Fatalf("rejected terminal status wrote task notes: %d -> %d", beforeNotes, got)
	}
	if evs := f.taskEvents(beforeEvent, f.issueA); len(evs) != 0 {
		t.Fatalf("rejected terminal status published events: %v", evs)
	}

	// Niuma non-terminal transitions still work (blocked requires a reason).
	if _, toolErr := env.callToolFull(f.workerA, "task_status", map[string]any{
		"taskId": taskID, "status": shared.TaskBlocked,
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("blocked without reason: want BAD_ARG, got %v", toolErr)
	}
	if out, toolErr := env.callToolFull(f.workerA, "task_status", map[string]any{
		"taskId": taskID, "status": shared.TaskBlocked, "reason": "等接口文档",
	}); toolErr != nil {
		t.Fatalf("niuma blocked: %v", toolErr)
	} else if out.(map[string]any)["task"].(map[string]any)["status"] != shared.TaskBlocked {
		t.Fatalf("niuma blocked result = %v", out)
	}
	if out, toolErr := env.callToolFull(f.workerA, "task_update", map[string]any{
		"taskId": taskID, "status": shared.TaskInProgress, "branch": "feat/guard", "mrUrl": "https://example.invalid/mr/guard",
	}); toolErr != nil {
		t.Fatalf("niuma in_progress update: %v", toolErr)
	} else if m := out.(map[string]any); m["status"] != shared.TaskInProgress || m["branch"] != "feat/guard" {
		t.Fatalf("niuma progress update = %v", m)
	}

	// Leader and CoS keep terminal control.
	leaderDone := f.createTask(f.leaderA, f.issueA, "leader done task", map[string]any{"ownerAgentId": f.workerA})
	leaderDoneID := leaderDone["id"].(string)
	if _, toolErr := env.callToolFull(f.leaderA, "task_status", map[string]any{
		"taskId": leaderDoneID, "status": shared.TaskDone,
	}); toolErr != nil {
		t.Fatalf("leader task_status done: %v", toolErr)
	} else if got := f.storedTask(leaderDoneID); got.Status != shared.TaskDone {
		t.Fatalf("leader task_status done stored = %q", got.Status)
	}
	cosDone := f.createTask(f.leaderA, f.issueA, "cos done task", map[string]any{"ownerAgentId": f.workerA})
	cosDoneID := cosDone["id"].(string)
	if _, toolErr := env.callToolFull(f.cos, "task_update", map[string]any{
		"taskId": cosDoneID, "status": shared.TaskDone,
	}); toolErr != nil {
		t.Fatalf("cos task_update done: %v", toolErr)
	} else if got := f.storedTask(cosDoneID); got.Status != shared.TaskDone {
		t.Fatalf("cos task_update done stored = %q", got.Status)
	}
	leaderCancelled := f.createTask(f.leaderA, f.issueA, "leader cancelled task", map[string]any{"ownerAgentId": f.workerA})
	leaderCancelledID := leaderCancelled["id"].(string)
	if _, toolErr := env.callToolFull(f.leaderA, "task_status", map[string]any{
		"taskId": leaderCancelledID, "status": shared.TaskCancelled,
	}); toolErr != nil {
		t.Fatalf("leader task_status cancelled: %v", toolErr)
	} else if got := f.storedTask(leaderCancelledID); got.Status != shared.TaskCancelled {
		t.Fatalf("leader task_status cancelled stored = %q", got.Status)
	}

	// A non-owner Niuma still gets FORBIDDEN (not BAD_ARG) and the error does
	// not leak the task owner's identity.
	foreign := f.createTask(f.leaderA, f.issueA, "foreign guard task", nil)
	foreignID := foreign["id"].(string)
	_, foreignErr := env.callToolFull(f.workerB, "task_status", map[string]any{
		"taskId": foreignID, "status": shared.TaskDone,
	})
	if foreignErr == nil || foreignErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign niuma task_status done: want FORBIDDEN, got %v", foreignErr)
	}
	if strings.Contains(foreignErr.Message+" "+foreignErr.Hint, f.workerA) || strings.Contains(foreignErr.Message+" "+foreignErr.Hint, f.leaderA) {
		t.Fatalf("foreign permission error leaked owner identity: %q / %q", foreignErr.Message, foreignErr.Hint)
	}
}
