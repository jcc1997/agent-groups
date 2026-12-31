package app

import (
	"strings"
	"testing"
)

func sayMainResult(t *testing.T, env *appEnv, agentID, roomID, text string) map[string]any {
	t.Helper()
	res, terr := env.callTool(agentID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{text}}},
	})
	if terr != nil {
		t.Fatalf("room_say %s: %v", agentID, terr)
	}
	return truthMap(t, res)
}

func TestRoomSayMultiTaskAnchorWarnsAndStillSends(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	out := sayMainResult(t, g.env, g.leaderID, g.office, "派工 "+g.taskA+" 和 "+g.taskB)
	warning, _ := out["warning"].(string)
	if warning == "" {
		t.Fatalf("multi-task room_say should warn, got %#v", out)
	}
	for _, want := range []string{g.taskA, g.taskB, "一个 thread 只应锚定一个 task", "reply_to"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("multi-task warning missing %q: %s", want, warning)
		}
	}
	// Advisory only: the message was still created.
	if got := len(officeSentMessages(t, out)); got != 1 {
		t.Fatalf("multi-task room_say created %d messages, want 1", got)
	}
}

func TestRoomSayMultiTaskAnchorNoWarningForSingleOrNoTask(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	single := sayMainResult(t, g.env, g.leaderID, g.office, "只派 "+g.taskA)
	if warning, _ := single["warning"].(string); warning != "" {
		t.Fatalf("single-task room_say should not warn, got %q", warning)
	}
	none := sayMainResult(t, g.env, g.leaderID, g.office, "汇总：大家进展顺利")
	if warning, _ := none["warning"].(string); warning != "" {
		t.Fatalf("task-free room_say should not warn, got %q", warning)
	}
}

func TestRoomSayMultiTaskAnchorWarnsAcrossBatch(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	res, terr := g.env.callTool(g.leaderID, "room_say", map[string]any{
		"roomId": g.office,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"派 " + g.taskA}},
			{"kind": "text", "content": []any{"派 " + g.taskB}},
		},
	})
	if terr != nil {
		t.Fatalf("batch room_say: %v", terr)
	}
	out := truthMap(t, res)
	warning, _ := out["warning"].(string)
	if warning == "" || !strings.Contains(warning, g.taskA) || !strings.Contains(warning, g.taskB) {
		t.Fatalf("multi-task batch should warn with both tasks, got %q (%#v)", warning, out)
	}
	if got := len(officeSentMessages(t, out)); got != 2 {
		t.Fatalf("multi-task batch created %d messages, want 2", got)
	}
}

func TestRoomSayMultiTaskAnchorReadsRequestCardTaskID(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	catchUpRoom(t, g.env, g.workerA, g.office)
	res, terr := g.env.callTool(g.workerA, "room_say", map[string]any{
		"roomId": g.office,
		"messages": []map[string]any{{
			"kind": "text",
			"content": []any{
				"顺带提一下 " + g.taskB,
				map[string]any{"type": "request", "kind": "handback", "taskId": g.taskA, "body": "A done"},
			},
		}},
	})
	if terr != nil {
		t.Fatalf("handback + other task room_say: %v", terr)
	}
	out := truthMap(t, res)
	warning, _ := out["warning"].(string)
	if warning == "" || !strings.Contains(warning, g.taskA) || !strings.Contains(warning, g.taskB) {
		t.Fatalf("card taskId + text task id should warn with both tasks, got %q (%#v)", warning, out)
	}
}

func TestRoomSayMultiTaskAnchorMergesWithThreadTaskWarning(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	catchUpRoom(t, g.env, g.workerB, g.office)
	res, terr := g.env.callTool(g.workerB, "room_say", map[string]any{
		"roomId":   g.office,
		"reply_to": messageID(t, g.rootA),
		"messages": []map[string]any{{"kind": "text", "content": []any{"跨 " + g.taskA + " 和 " + g.taskB}}},
	})
	if terr != nil {
		t.Fatalf("thread reply with two tasks: %v", terr)
	}
	out := truthMap(t, res)
	warning, _ := out["warning"].(string)
	if !strings.Contains(warning, "正确 thread 是") {
		t.Fatalf("merged warning missing T1 thread hint: %q", warning)
	}
	if !strings.Contains(warning, "一个 thread 只应锚定一个 task") {
		t.Fatalf("merged warning missing T3 split hint: %q", warning)
	}
}
