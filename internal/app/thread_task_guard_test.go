package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

type threadTaskGuardEnv struct {
	env      *appEnv
	leaderID string
	office   string
	workerA  string
	workerB  string
	taskA    string
	taskB    string
	rootA    map[string]any
	rootB    map[string]any
}

func setupThreadTaskGuardEnv(t *testing.T) *threadTaskGuardEnv {
	t.Helper()
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Guard Leader")
	workerA, _, officeA := env.spawnWorker(leaderID, map[string]any{"name": "Worker A"})
	workerB, _, officeB := env.spawnWorker(leaderID, map[string]any{"name": "Worker B"})
	if officeA != officeB {
		t.Fatalf("workers not in shared office: %s vs %s", officeA, officeB)
	}
	office := officeA
	for _, id := range []string{leaderID, workerA, workerB} {
		if err := env.store.UpdateAgentStatus(ctx, id, shared.AgentIdle, "sess-task-guard", nowString()); err != nil {
			t.Fatalf("set %s idle: %v", id, err)
		}
	}
	projectRaw, perr := env.createProjectAsBoss(t, map[string]any{"name": "Agent Groups"})
	if perr != nil {
		t.Fatalf("project_create: %v", perr)
	}
	projectID := truthMap(t, projectRaw)["id"].(string)
	issueRaw, ierr := env.issueCreateLegacy(leaderID, map[string]any{
		"projectId": projectID, "title": "thread task guard",
	})
	if ierr != nil {
		t.Fatalf("issue_create: %v", ierr)
	}
	issueID := truthMap(t, issueRaw)["id"].(string)
	taskA := createTaskForOwner(t, env, leaderID, issueID, "任务 A", workerA)
	taskB := createTaskForOwner(t, env, leaderID, issueID, "任务 B", workerB)
	rootA := sayMainText(t, env, leaderID, office, "指派 "+taskA+" 给 Worker A")
	rootB := sayMainText(t, env, leaderID, office, "指派 "+taskB+" 给 Worker B")
	return &threadTaskGuardEnv{
		env: env, leaderID: leaderID, office: office,
		workerA: workerA, workerB: workerB, taskA: taskA, taskB: taskB,
		rootA: rootA, rootB: rootB,
	}
}

func createTaskForOwner(t *testing.T, env *appEnv, leaderID, issueID, title, ownerID string) string {
	t.Helper()
	res, terr := env.callTool(leaderID, "task_create", map[string]any{
		"issueId": issueID, "title": title, "ownerAgentId": ownerID,
	})
	if terr != nil {
		t.Fatalf("task_create %s: %v", title, terr)
	}
	return truthMap(t, res)["id"].(string)
}

func sayMainText(t *testing.T, env *appEnv, agentID, roomID, text string) map[string]any {
	t.Helper()
	res, terr := env.callTool(agentID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{text}}},
	})
	if terr != nil {
		t.Fatalf("room_say main %s: %v", agentID, terr)
	}
	return officeSentMessages(t, truthMap(t, res))[0]
}

func sayThreadText(t *testing.T, env *appEnv, agentID, roomID, rootID, text string) map[string]any {
	t.Helper()
	res, terr := env.callTool(agentID, "room_say", map[string]any{
		"roomId":   roomID,
		"reply_to": rootID,
		"messages": []map[string]any{{"kind": "text", "content": []any{text}}},
	})
	if terr != nil {
		t.Fatalf("room_say thread %s: %v", agentID, terr)
	}
	out := truthMap(t, res)
	officeSentMessages(t, out)
	return out
}

func catchUpRoom(t *testing.T, env *appEnv, agentID, roomID string) {
	t.Helper()
	if _, terr := env.callTool(agentID, "room_read", map[string]any{"roomId": roomID, "limit": 100}); terr != nil {
		t.Fatalf("room_read %s: %v", agentID, terr)
	}
}

func TestRoomSayWarnsWhenNiumaThreadAnchorDiffersFromInProgressTask(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	catchUpRoom(t, g.env, g.workerB, g.office)

	out := sayThreadText(t, g.env, g.workerB, g.office, messageID(t, g.rootA), "在 A 的 thread 里汇报 B")
	warning, _ := out["warning"].(string)
	if warning == "" {
		t.Fatalf("want actionable warning for a mismatched thread, got %#v", out)
	}
	for _, want := range []string{g.taskB, g.taskA, "正确 thread 是", messageID(t, g.rootB)} {
		if !strings.Contains(warning, want) {
			t.Fatalf("warning missing %q: %s", want, warning)
		}
	}
	// Advisory only: the message was still created.
	if got := len(officeSentMessages(t, out)); got != 1 {
		t.Fatalf("mismatched reply created %d messages, want 1", got)
	}
}

func TestRoomSayThreadAnchorWarningIgnoresMatchingAndCrossTaskCoordination(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	catchUpRoom(t, g.env, g.workerA, g.office)
	out := sayThreadText(t, g.env, g.workerA, g.office, messageID(t, g.rootA), "A 的回复")
	if warning, _ := out["warning"].(string); warning != "" {
		t.Fatalf("matching task should not warn, got %q", warning)
	}

	// A root that names both tasks keeps genuine cross-task coordination silent:
	// Worker B's in-progress task is one of the anchors.
	multi := sayMainText(t, g.env, g.leaderID, g.office, "协调 "+g.taskA+" 和 "+g.taskB)
	catchUpRoom(t, g.env, g.workerB, g.office)
	out = sayThreadText(t, g.env, g.workerB, g.office, messageID(t, multi), "两个 task 都在这")
	if warning, _ := out["warning"].(string); warning != "" {
		t.Fatalf("multi-anchor thread including own task should not warn, got %q", warning)
	}
}

func TestRoomSayThreadAnchorWarningSkipsLeaderAndUnanchoredThreads(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	// Leader coordination in a task thread never warns (leader has no in_progress task).
	out := sayThreadText(t, g.env, g.leaderID, g.office, messageID(t, g.rootA), "Leader 协调一下")
	if warning, _ := out["warning"].(string); warning != "" {
		t.Fatalf("leader coordination should not warn, got %q", warning)
	}

	// A thread root with no task reference has no anchor to compare against.
	plain := sayMainText(t, g.env, g.leaderID, g.office, "随便聊聊，不看任务")
	catchUpRoom(t, g.env, g.workerB, g.office)
	out = sayThreadText(t, g.env, g.workerB, g.office, messageID(t, plain), "随便回一句")
	if warning, _ := out["warning"].(string); warning != "" {
		t.Fatalf("unanchored thread should not warn, got %q", warning)
	}
}

func TestRoomSayThreadAnchorReadsHandbackRequestTaskID(t *testing.T) {
	g := setupThreadTaskGuardEnv(t)
	catchUpRoom(t, g.env, g.workerA, g.office)
	handbackRes, terr := g.env.callTool(g.workerA, "room_say", map[string]any{
		"roomId": g.office,
		"messages": []map[string]any{{
			"kind": "text",
			"content": []any{
				"做完了",
				map[string]any{"type": "request", "kind": "handback", "taskId": g.taskA, "body": "请确认"},
			},
		}},
	})
	if terr != nil {
		t.Fatalf("handback room_say: %v", terr)
	}
	handbackMsg := officeSentMessages(t, truthMap(t, handbackRes))[0]

	catchUpRoom(t, g.env, g.workerB, g.office)
	out := sayThreadText(t, g.env, g.workerB, g.office, messageID(t, handbackMsg), "我也来确认这个 handback")
	warning, _ := out["warning"].(string)
	if warning == "" {
		t.Fatalf("handback-thread mismatch should warn, got %#v", out)
	}
	for _, want := range []string{g.taskA, g.taskB, "锚定的 task 是"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("warning missing %q: %s", want, warning)
		}
	}
}
