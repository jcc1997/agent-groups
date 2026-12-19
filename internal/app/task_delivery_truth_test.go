package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func truthAuditDetails(t *testing.T, env *appEnv, action, target string) []map[string]any {
	t.Helper()
	rows, err := env.db.Query(`SELECT actor_id, detail FROM audit_log WHERE action = ? AND target = ? ORDER BY id`, action, target)
	if err != nil {
		t.Fatalf("query audit %s: %v", action, err)
	}
	defer func() { _ = rows.Close() }()
	out := []map[string]any{}
	for rows.Next() {
		var actor, detail string
		if err := rows.Scan(&actor, &detail); err != nil {
			t.Fatalf("scan audit: %v", err)
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(detail), &m); err != nil {
			t.Fatalf("decode audit detail %q: %v", detail, err)
		}
		m["_actor"] = actor
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit rows: %v", err)
	}
	return out
}

func truthMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T (%#v)", v, v)
	}
	return m
}

func truthTasksByID(t *testing.T, raw any) map[string]map[string]any {
	t.Helper()
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("expected task list, got %T", raw)
	}
	out := map[string]map[string]any{}
	for _, item := range list {
		m := truthMap(t, item)
		out[m["id"].(string)] = m
	}
	return out
}

func truthHasReason(m map[string]any, want string) bool {
	raw, _ := m["staleReasons"].([]any)
	for _, item := range raw {
		if s, _ := item.(string); s == want {
			return true
		}
	}
	return false
}

func truthSetupProjectReq(t *testing.T, env *appEnv, leaderID, reqTitle string) (projectID, reqID string) {
	t.Helper()
	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "truth-" + reqTitle})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID = truthMap(t, proj)["id"].(string)
	req, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": reqTitle,
	})
	if toolErr != nil {
		t.Fatalf("requirement_create: %v", toolErr)
	}
	return projectID, truthMap(t, req)["id"].(string)
}

// TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress covers H2
// requirement 1: non-runnable/missing targets are rejected with an explicit
// error + hint + task.assign.rejected audit and zero state change; runnable
// targets (starting/idle/running/stalled) auto-move the task to in_progress;
// clearing the owner returns an in_progress task to backlog; no agent is
// auto-started, and a retry after an explicit start succeeds.
func TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Sunny Hana")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":20}}`)); err != nil {
		t.Fatalf("raise maxNiuma: %v", err)
	}
	spawn := func(name, status string) string {
		id, _, _ := env.spawnWorker(leaderID, map[string]any{"name": name})
		if status != "" {
			if status == shared.AgentStopped {
				if _, err := env.app.StopAgent(ctx, id); err != nil {
					t.Fatalf("stop %s: %v", name, err)
				}
			} else if err := env.store.UpdateAgentStatus(ctx, id, status, "", nowString()); err != nil {
				t.Fatalf("set %s %s: %v", name, status, err)
			}
		}
		return id
	}
	stoppedID := spawn("Fast Diana", shared.AgentStopped)
	errorID := spawn("Errored Niuma", shared.AgentError)
	archivedID := spawn("Archived Niuma", shared.AgentArchived)
	createdID := spawn("Created Niuma", shared.AgentCreated)
	spawnBefore := env.rt.spawnCountFor(stoppedID)

	_, reqID := truthSetupProjectReq(t, env, leaderID, "assign-guard")

	rejects := []struct {
		name        string
		owner       string
		wantCode    string
		wantStatus  string
		wantName    string
		wantCreated bool
	}{
		{"stopped", stoppedID, shared.CodeConflict, shared.AgentStopped, "Fast Diana", true},
		{"error", errorID, shared.CodeConflict, shared.AgentError, "Errored Niuma", true},
		{"archived", archivedID, shared.CodeConflict, shared.AgentArchived, "Archived Niuma", true},
		{"created", createdID, shared.CodeConflict, shared.AgentCreated, "Created Niuma", true},
		{"missing", "ghost-agent", shared.CodeNotFound, "missing", "", false},
	}
	for _, tc := range rejects {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			taskOut, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": "t-" + tc.name})
			if toolErr != nil {
				t.Fatalf("task_create: %v", toolErr)
			}
			taskID := truthMap(t, taskOut)["id"].(string)
			before, found, err := env.store.GetTask(ctx, taskID)
			if err != nil || !found {
				t.Fatalf("get task: found=%v err=%v", found, err)
			}
			_, toolErr = env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": tc.owner})
			if toolErr == nil {
				t.Fatalf("task_assign to %s (%s): want rejection", tc.wantName, tc.name)
			}
			if toolErr.Code != tc.wantCode {
				t.Fatalf("error code = %s, want %s (%v)", toolErr.Code, tc.wantCode, toolErr)
			}
			if toolErr.Hint == "" || !strings.Contains(toolErr.Hint, "start") || !strings.Contains(toolErr.Hint, "reassign") {
				t.Fatalf("hint = %q, want start/wake or reassign guidance", toolErr.Hint)
			}
			details, ok := toolErr.Details.(map[string]any)
			if !ok {
				t.Fatalf("details = %#v, want map", toolErr.Details)
			}
			if details["ownerAgentId"] != tc.owner || details["ownerStatus"] != tc.wantStatus || details["runnable"] != false ||
				details["assigned"] != false || details["autoRestart"] != false || details["autoReassign"] != false {
				t.Fatalf("rejection details = %#v", details)
			}
			if tc.wantName != "" && details["ownerName"] != tc.wantName {
				t.Fatalf("details ownerName = %v, want %q", details["ownerName"], tc.wantName)
			}
			after, found, err := env.store.GetTask(ctx, taskID)
			if err != nil || !found {
				t.Fatalf("get task after: found=%v err=%v", found, err)
			}
			if after.OwnerAgentID != before.OwnerAgentID || after.Status != before.Status || after.Status != shared.TaskBacklog || after.UpdatedAt != before.UpdatedAt {
				t.Fatalf("rejected assign changed task: before=%+v after=%+v", before, after)
			}
			if got := truthAuditDetails(t, env, "task.assign", taskID); len(got) != 0 {
				t.Fatalf("rejected assign wrote task.assign audit: %v", got)
			}
			audits := truthAuditDetails(t, env, "task.assign.rejected", taskID)
			if len(audits) != 1 {
				t.Fatalf("task.assign.rejected audits = %d, want 1: %v", len(audits), audits)
			}
			a := audits[0]
			if a["_actor"] != leaderID || a["requirementId"] != reqID || a["taskId"] != taskID || a["ownerAgentId"] != tc.owner ||
				a["ownerStatus"] != tc.wantStatus || a["errorCode"] != tc.wantCode || a["source"] != "task_assign" ||
				a["runnable"] != false || a["assigned"] != false || a["autoRestart"] != false || a["autoReassign"] != false {
				t.Fatalf("rejection audit = %#v", a)
			}
			if !strings.Contains(a["reason"].(string), "not runnable") && !strings.Contains(a["reason"].(string), "not found") {
				t.Fatalf("rejection audit reason = %v", a["reason"])
			}
		})
	}

	// task_create / task_update cannot bypass the runnable-owner guard.
	t.Run("task_create-explicit-owner", func(t *testing.T) {
		beforeTasks, _ := env.store.ListTasks(ctx, reqID)
		_, toolErr := env.callTool(leaderID, "task_create", map[string]any{
			"requirementId": reqID, "title": "assigned at create", "ownerAgentId": stoppedID,
		})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("task_create explicit stopped owner: want CONFLICT, got %v", toolErr)
		}
		afterTasks, _ := env.store.ListTasks(ctx, reqID)
		if len(afterTasks) != len(beforeTasks) {
			t.Fatalf("rejected task_create created a task: %d -> %d", len(beforeTasks), len(afterTasks))
		}
		audits := truthAuditDetails(t, env, "task.assign.rejected", reqID)
		if len(audits) != 1 || audits[0]["source"] != "task_create" || audits[0]["ownerAgentId"] != stoppedID {
			t.Fatalf("task_create rejection audit = %v", audits)
		}
	})
	t.Run("task_update-owner", func(t *testing.T) {
		taskOut, _ := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": "update owner bypass"})
		taskID := truthMap(t, taskOut)["id"].(string)
		_, toolErr := env.callTool(leaderID, "task_update", map[string]any{"taskId": taskID, "ownerAgentId": stoppedID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("task_update stopped owner: want CONFLICT, got %v", toolErr)
		}
		after, _, _ := env.store.GetTask(ctx, taskID)
		if after.OwnerAgentID != leaderID || after.Status != shared.TaskBacklog {
			t.Fatalf("rejected task_update changed task: %+v", after)
		}
		audits := truthAuditDetails(t, env, "task.assign.rejected", taskID)
		if len(audits) != 1 || audits[0]["source"] != "task_update" {
			t.Fatalf("task_update rejection audit = %v", audits)
		}
	})

	// Runnable targets: assignment succeeds and auto-moves the task to in_progress.
	for _, status := range []string{shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled} {
		t.Run("runnable-"+status, func(t *testing.T) {
			worker, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Worker " + status})
			if err := env.store.UpdateAgentStatus(ctx, worker, status, "sess-"+status, nowString()); err != nil {
				t.Fatalf("set worker %s: %v", status, err)
			}
			taskOut, _ := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": "work " + status})
			taskID := truthMap(t, taskOut)["id"].(string)
			assigned, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": worker})
			if toolErr != nil {
				t.Fatalf("task_assign %s: %v", status, toolErr)
			}
			got := truthMap(t, assigned)
			if got["ownerAgentId"] != worker || got["status"] != shared.TaskInProgress || got["ownerAgentStatus"] != status ||
				got["ownerRunnable"] != true || got["stale"] != false {
				t.Fatalf("assign result = %#v", got)
			}
			stored, _, _ := env.store.GetTask(ctx, taskID)
			if stored.OwnerAgentID != worker || stored.Status != shared.TaskInProgress {
				t.Fatalf("stored task = %+v, want owner %s in_progress", stored, worker)
			}
			audits := truthAuditDetails(t, env, "task.assign", taskID)
			if len(audits) != 1 {
				t.Fatalf("task.assign audits = %d, want 1", len(audits))
			}
			a := audits[0]
			if a["_actor"] != leaderID || a["ownerAgentId"] != worker || a["ownerStatus"] != status ||
				a["fromStatus"] != shared.TaskBacklog || a["toStatus"] != shared.TaskInProgress ||
				a["autoInProgress"] != true || a["assigned"] != true || a["runnable"] != true ||
				a["autoRestart"] != false || a["autoReassign"] != false {
				t.Fatalf("task.assign audit = %#v", a)
			}
		})
	}

	// inFlight stays "has an in_progress task": assignment set it.
	reqRead, toolErr := env.callToolFull(leaderID, "requirement_read", map[string]any{"requirementId": reqID})
	if toolErr != nil {
		t.Fatalf("requirement_read: %v", toolErr)
	}
	reqMap := truthMap(t, truthMap(t, reqRead)["requirement"])
	if reqMap["inFlight"] != true || reqMap["inFlightTaskCount"] == float64(0) {
		t.Fatalf("requirement inFlight after assignments = %#v", reqMap)
	}

	// No auto-start happened; explicit start then assign works.
	if got := env.rt.spawnCountFor(stoppedID); got != spawnBefore {
		t.Fatalf("agent was auto-restarted: spawn count %d -> %d", spawnBefore, got)
	}
	retryTask, _ := env.callTool(leaderID, "task_create", map[string]any{"requirementId": reqID, "title": "retry after start"})
	retryID := truthMap(t, retryTask)["id"].(string)
	if _, err := env.app.StartAgent(ctx, stoppedID); err != nil {
		t.Fatalf("explicit StartAgent(stopped): %v", err)
	}
	if got := env.rt.spawnCountFor(stoppedID); got != spawnBefore+1 {
		t.Fatalf("explicit start spawn count = %d, want %d", got, spawnBefore+1)
	}
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": retryID, "ownerAgentId": stoppedID}); toolErr != nil {
		t.Fatalf("assign after explicit start: %v", toolErr)
	}
	stored, _, _ := env.store.GetTask(ctx, retryID)
	if stored.OwnerAgentID != stoppedID || stored.Status != shared.TaskInProgress {
		t.Fatalf("after-start assign stored = %+v", stored)
	}

	// Clearing the owner: an in_progress task returns to backlog (honest: nobody is working).
	_, clearReq := truthSetupProjectReq(t, env, leaderID, "assign-clear")
	clearOut, _ := env.callTool(leaderID, "task_create", map[string]any{"requirementId": clearReq, "title": "clear owner"})
	clearID := truthMap(t, clearOut)["id"].(string)
	worker, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Clear Worker"})
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": clearID, "ownerAgentId": worker}); toolErr != nil {
		t.Fatalf("assign before clear: %v", toolErr)
	}
	cleared, toolErr := env.callTool(leaderID, "task_assign", map[string]any{"taskId": clearID, "ownerAgentId": ""})
	if toolErr != nil {
		t.Fatalf("clear assign: %v", toolErr)
	}
	cm := truthMap(t, cleared)
	if owner, _ := cm["ownerAgentId"].(string); owner != "" || cm["status"] != shared.TaskBacklog || cm["unowned"] != true || cm["stale"] != false {
		t.Fatalf("cleared task = %#v", cm)
	}
	clearAudits := truthAuditDetails(t, env, "task.assign", clearID)
	if len(clearAudits) != 2 {
		t.Fatalf("clear task.assign audits = %d, want 2", len(clearAudits))
	}
	last := clearAudits[1]
	if last["fromStatus"] != shared.TaskInProgress || last["toStatus"] != shared.TaskBacklog || last["autoBacklog"] != true || last["ownerAgentId"] != "" {
		t.Fatalf("clear task.assign audit = %#v", last)
	}
	clearReqRead, _ := env.callToolFull(leaderID, "requirement_read", map[string]any{"requirementId": clearReq})
	if truthMap(t, truthMap(t, clearReqRead)["requirement"])["inFlight"] != false {
		t.Fatalf("requirement remained inFlight after owner cleared")
	}
}

// TestOfficeMessageToStoppedNiumaFailureVisibleToLeader reproduces the Fast
// Diana scenario: the leader @-mentions a stopped/error/archived niuma in the
// shared office. The message stays stored, runnable niuma still receive it,
// and the failure is no longer silent: the leader gets a durable
// delivery.failed notice (who + why + hint), a delivery.failed audit row and
// log, with no auto-restart/reassign; the leader can start (or reassign).
func TestOfficeMessageToStoppedNiumaFailureVisibleToLeader(t *testing.T) {
	cases := []struct {
		name      string
		status    string
		canStart  bool
		wantTexts []string
	}{
		{"stopped", shared.AgentStopped, true, []string{"agent is stopped"}},
		{"error", shared.AgentError, true, []string{"agent is error"}},
		{"archived", shared.AgentArchived, false, []string{"agent is archived"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newAppEnv(t)
			ctx := context.Background()
			leaderID, _, _ := env.createLeader("Sunny Hana")
			if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
				t.Fatalf("start leader: %v", err)
			}
			fastID, _, officeRoom := env.spawnWorker(leaderID, map[string]any{"name": "Fast Diana"})
			otherID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Brave Alice"})
			if tc.status == shared.AgentStopped {
				if _, err := env.app.StopAgent(ctx, fastID); err != nil {
					t.Fatalf("stop Fast Diana: %v", err)
				}
			} else if err := env.store.UpdateAgentStatus(ctx, fastID, tc.status, "", nowString()); err != nil {
				t.Fatalf("set Fast Diana %s: %v", tc.status, err)
			}
			spawnBefore := env.rt.spawnCountFor(fastID)
			send := func(text string) (string, string) {
				out, toolErr := env.callTool(leaderID, "room_say", map[string]any{
					"roomId":   officeRoom,
					"messages": []map[string]any{{"text": text}},
				})
				if toolErr != nil {
					t.Fatalf("room_say: %v", toolErr)
				}
				msgs := officeSentMessages(t, truthMap(t, out))
				return msgs[0]["id"].(string), msgs[0]["text"].(string)
			}
			firstID, firstText := send("@Fast Diana please send the proposal")

			// The stopped/error/archived target's delivery row fails terminally with who/why.
			var failedRow shared.Delivery
			waitUntil(t, "failed delivery row for Fast Diana", func() bool {
				rows, err := env.store.ListDeliveriesByStatus(ctx, shared.DeliveryFailed, 200)
				if err != nil {
					return false
				}
				for _, row := range rows {
					if row.AgentID == fastID && strings.Contains(row.MessageIDs, firstID) {
						failedRow = row
						return true
					}
				}
				return false
			})
			if !strings.Contains(failedRow.LastError, "agent is "+tc.status) {
				t.Fatalf("failed delivery lastError = %q, want agent is %s", failedRow.LastError, tc.status)
			}
			// Message storage is unchanged and still readable; other runnable niuma received it.
			storedMsg, msgFound, msgErr := env.store.GetMessage(ctx, firstID)
			if msgErr != nil || !msgFound || storedMsg.Text != firstText {
				t.Fatalf("stored message after failed delivery: found=%v err=%v msg=%+v", msgFound, msgErr, storedMsg)
			}
			waitUntil(t, "runnable niuma received the office message", func() bool {
				for _, s := range env.rt.sendsFor(otherID) {
					if strings.Contains(s.text, firstText) {
						return true
					}
				}
				return false
			})

			// Durable leader-facing notice names who did not receive and why.
			var notice shared.Notice
			noticeFound := false
			waitUntil(t, "leader delivery.failed notice", func() bool {
				list, err := env.store.ListNotices(ctx, leaderID, "", 20)
				if err != nil {
					return false
				}
				for _, n := range list {
					if n.Kind == "delivery.failed" {
						notice, noticeFound = n, true
						return true
					}
				}
				return false
			})
			if !noticeFound {
				t.Fatalf("no delivery.failed notice for leader")
			}
			var np map[string]any
			if err := json.Unmarshal(notice.Payload, &np); err != nil {
				t.Fatalf("notice payload %s: %v", notice.Payload, err)
			}
			if np["agentId"] != fastID || np["agentName"] != "Fast Diana" || np["agentStatus"] != tc.status ||
				np["roomId"] != officeRoom || np["autoRestart"] != false || np["autoReassign"] != false {
				t.Fatalf("notice payload = %#v", np)
			}
			errText, _ := np["error"].(string)
			if !strings.Contains(errText, "agent is "+tc.status) {
				t.Fatalf("notice error = %q, want agent is %s", errText, tc.status)
			}
			if msg, _ := np["message"].(string); !strings.Contains(msg, "Fast Diana") || !strings.Contains(msg, "未收到") {
				t.Fatalf("notice message = %q", msg)
			}
			if hint, _ := np["hint"].(string); !strings.Contains(hint, "agent_start") || !strings.Contains(hint, "改派") || !strings.Contains(hint, "不会自动") {
				t.Fatalf("notice hint = %q", hint)
			}
			rawIDs, _ := np["messageIds"].([]any)
			if len(rawIDs) != 1 || rawIDs[0] != firstID {
				t.Fatalf("notice messageIds = %#v, want [%s]", rawIDs, firstID)
			}
			// The notice is delivered into the leader's runtime envelope as a readable pending notice.
			waitUntil(t, "leader receives delivery.failed envelope", func() bool {
				for _, s := range env.rt.sendsFor(leaderID) {
					if strings.Contains(s.text, "kind=delivery.failed") && strings.Contains(s.text, "Fast Diana") && strings.Contains(s.text, "agent is "+tc.status) {
						return true
					}
				}
				return false
			})

			// Durable audit row with actor=sender, target=recipient, who/why and notice linkage.
			var (
				actor  string
				detail string
			)
			if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'delivery.failed' AND target = ? ORDER BY id DESC LIMIT 1`, fastID).Scan(&actor, &detail); err != nil {
				t.Fatalf("delivery.failed audit: %v", err)
			}
			ad := map[string]any{}
			if err := json.Unmarshal([]byte(detail), &ad); err != nil {
				t.Fatalf("delivery.failed audit detail: %v", err)
			}
			if actor != leaderID || ad["agentId"] != fastID || ad["agentName"] != "Fast Diana" || ad["agentStatus"] != tc.status ||
				ad["roomId"] != officeRoom || ad["error"] != failedRow.LastError || ad["autoRestart"] != false || ad["autoReassign"] != false {
				t.Fatalf("delivery.failed audit detail = %#v (actor %s)", ad, actor)
			}
			for _, key := range []string{"senderIds", "notifiedSenderIds", "noticeIds", "messageIds"} {
				raw, _ := ad[key].([]any)
				if len(raw) != 1 {
					t.Fatalf("delivery.failed audit %s = %#v, want 1 entry", key, raw)
				}
			}
			if raw, _ := ad["noticeIds"].([]any); raw[0] != notice.ID {
				t.Fatalf("audit noticeIds = %#v, want %s", raw, notice.ID)
			}
			if raw, _ := ad["senderIds"].([]any); raw[0] != leaderID {
				t.Fatalf("audit senderIds = %#v, want %s", raw, leaderID)
			}

			// No silent auto-restart/reassign.
			if got := env.rt.spawnCountFor(fastID); got != spawnBefore {
				t.Fatalf("Fast Diana was auto-restarted: spawn count %d -> %d", spawnBefore, got)
			}
			agentAfter, _, _ := env.store.GetAgent(ctx, fastID)
			if agentAfter.Status != tc.status {
				t.Fatalf("Fast Diana status changed by failure: %s -> %s", tc.status, agentAfter.Status)
			}
			rows, _ := env.store.ListDeliveriesByStatus(ctx, shared.DeliveryFailed, 200)
			if len(rows) == 0 {
				t.Fatalf("failed delivery row was not retained")
			}

			// Leader can start the agent (when startable) and resend; a fresh delivery applies.
			if tc.canStart {
				before := env.rt.spawnCountFor(fastID)
				if _, err := env.app.StartAgent(ctx, fastID); err != nil {
					t.Fatalf("leader/secretary explicit start of %s: %v", tc.status, err)
				}
				if got := env.rt.spawnCountFor(fastID); got != before+1 {
					t.Fatalf("explicit start spawn count = %d, want %d", got, before+1)
				}
				_, retryText := send("@Fast Diana please send the proposal (retry)")
				waitUntil(t, "retry delivered to started Fast Diana", func() bool {
					for _, s := range env.rt.sendsFor(fastID) {
						if strings.Contains(s.text, retryText) {
							return true
						}
					}
					return false
				})
			} else {
				// Archived agents stay terminal: no auto-start and explicit start is rejected.
				if got := env.rt.spawnCountFor(fastID); got != spawnBefore {
					t.Fatalf("archived Fast Diana spawned: %d -> %d", spawnBefore, got)
				}
				if _, err := env.app.StartAgent(ctx, fastID); err == nil {
					t.Fatalf("StartAgent(archived) succeeded, want rejection")
				}
			}
		})
	}
}

// TestTaskTruthFlagsExposeStaleUnownedAndDeliveredBacklog covers H2 requirement
// 3 read model: stale in_progress, unowned, and delivered-still-backlog flags
// are queryable via task reads; inFlight stays "has in_progress".
func TestTaskTruthFlagsExposeStaleUnownedAndDeliveredBacklog(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Leader Truth")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	healthyWorker, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Healthy Worker"})
	stoppedWorker, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Stopped Worker"})
	if _, err := env.app.StopAgent(ctx, stoppedWorker); err != nil {
		t.Fatalf("stop worker: %v", err)
	}
	_, reqID := truthSetupProjectReq(t, env, leaderID, "flags-open")
	seed := func(title, req, owner, status string) string {
		out, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": req, "title": title})
		if toolErr != nil {
			t.Fatalf("task_create %s: %v", title, toolErr)
		}
		id := truthMap(t, out)["id"].(string)
		task, _, _ := env.store.GetTask(ctx, id)
		task.OwnerAgentID = owner
		task.Status = status
		task.UpdatedAt = nowString()
		if err := env.store.UpdateTask(ctx, task); err != nil {
			t.Fatalf("seed task %s: %v", title, err)
		}
		return id
	}
	tUnowned := seed("unowned in progress", reqID, "", shared.TaskInProgress)
	tStopped := seed("stopped owner in progress", reqID, stoppedWorker, shared.TaskInProgress)
	tMissing := seed("missing owner in progress", reqID, "ghost-owner", shared.TaskInProgress)
	tHealthy := seed("healthy in progress", reqID, healthyWorker, shared.TaskInProgress)
	tUnownedBacklog := seed("unowned backlog", reqID, "", shared.TaskBacklog)
	tDone := seed("done", reqID, healthyWorker, shared.TaskDone)

	read, toolErr := env.callToolFull(leaderID, "requirement_read", map[string]any{"requirementId": reqID})
	if toolErr != nil {
		t.Fatalf("requirement_read: %v", toolErr)
	}
	readMap := truthMap(t, read)
	reqMap := truthMap(t, readMap["requirement"])
	if reqMap["inFlight"] != true || reqMap["inFlightTaskCount"] != float64(4) {
		t.Fatalf("inFlight projection changed: %#v", reqMap)
	}
	tasks := truthTasksByID(t, readMap["tasks"])
	// stale in_progress / unowned flags
	if m := tasks[tUnowned]; m["stale"] != true || m["unowned"] != true || m["ownerRunnable"] != false ||
		m["ownerAgentStatus"] != "none" || m["awaitingAcceptance"] != false || !truthHasReason(m, "unowned_in_progress") {
		t.Fatalf("unowned in_progress flags = %#v", m)
	}
	if m := tasks[tStopped]; m["stale"] != true || m["unowned"] != false || m["ownerRunnable"] != false ||
		m["ownerAgentStatus"] != shared.AgentStopped || !truthHasReason(m, "owner_not_runnable") {
		t.Fatalf("stopped-owner in_progress flags = %#v", m)
	}
	if m := tasks[tMissing]; m["stale"] != true || m["ownerAgentStatus"] != "missing" || !truthHasReason(m, "owner_not_runnable") {
		t.Fatalf("missing-owner in_progress flags = %#v", m)
	}
	if m := tasks[tHealthy]; m["stale"] != false || m["ownerRunnable"] != true || m["ownerAgentStatus"] != shared.AgentIdle || m["staleReasons"] != nil {
		t.Fatalf("healthy in_progress flags = %#v", m)
	}
	if m := tasks[tUnownedBacklog]; m["unowned"] != true || m["stale"] != false || m["awaitingAcceptance"] != false || m["staleReasons"] != nil {
		t.Fatalf("unowned backlog flags = %#v", m)
	}
	if m := tasks[tDone]; m["stale"] != false || m["unowned"] != false || m["awaitingAcceptance"] != false {
		t.Fatalf("done task flags = %#v", m)
	}
	// Reads never rewrite stored state.
	for id, want := range map[string]string{tUnowned: shared.TaskInProgress, tStopped: shared.TaskInProgress, tMissing: shared.TaskInProgress, tHealthy: shared.TaskInProgress, tUnownedBacklog: shared.TaskBacklog, tDone: shared.TaskDone} {
		stored, _, _ := env.store.GetTask(ctx, id)
		if stored.Status != want {
			t.Fatalf("read mutated task %s: %s -> %s", id, want, stored.Status)
		}
	}
	// task_read / task_list / BossTask / BossTasks all expose the same flags.
	taskRead, toolErr := env.callToolFull(leaderID, "task_read", map[string]any{"taskId": tStopped})
	if toolErr != nil {
		t.Fatalf("task_read: %v", toolErr)
	}
	if m := truthMap(t, taskRead); m["stale"] != true || m["ownerAgentStatus"] != shared.AgentStopped || !truthHasReason(m, "owner_not_runnable") {
		t.Fatalf("task_read flags = %#v", m)
	}
	listOut, toolErr := env.callToolFull(leaderID, "task_list", map[string]any{"requirementId": reqID})
	if toolErr != nil {
		t.Fatalf("task_list: %v", toolErr)
	}
	if m := truthTasksByID(t, truthMap(t, listOut)["tasks"])[tUnowned]; m["unowned"] != true || m["stale"] != true {
		t.Fatalf("task_list unowned flags = %#v", m)
	}
	if m, err := env.app.BossTask(ctx, tUnowned); err != nil || m.Stale != true || !m.Unowned || m.OwnerAgentStatus != "none" {
		t.Fatalf("BossTask flags = %+v err=%v", m, err)
	}
	if list, err := env.app.BossTasksFiltered(ctx, "", healthyWorker); err != nil {
		t.Fatalf("BossTasksFiltered assignee: %v", err)
	} else {
		foundHealthy := false
		for _, task := range list {
			if task.ID == tHealthy {
				foundHealthy = true
				if !task.OwnerRunnable || task.Stale || task.OwnerAgentStatus != shared.AgentIdle {
					t.Fatalf("BossTasksFiltered healthy flags = %+v", task)
				}
			}
		}
		if !foundHealthy {
			t.Fatalf("BossTasksFiltered missing healthy task: %+v", list)
		}
	}

	// accepting requirement: delivered work still backlog is flagged, inFlight false.
	_, reqAccepting := truthSetupProjectReq(t, env, leaderID, "flags-accepting")
	if err := env.store.SetRequirementStatus(ctx, reqAccepting, shared.RequirementAccepting, "", nowString()); err != nil {
		t.Fatalf("set accepting: %v", err)
	}
	tAwaiting := seed("delivered still backlog", reqAccepting, healthyWorker, shared.TaskBacklog)
	tAcceptingBacklog := seed("plain backlog", reqAccepting, "", shared.TaskBacklog)
	detail, err := env.app.BossRequirementDetail(ctx, reqAccepting)
	if err != nil {
		t.Fatalf("BossRequirementDetail accepting: %v", err)
	}
	if detail.Requirement.InFlight || detail.Requirement.InFlightTaskCount != 0 {
		t.Fatalf("accepting req inFlight = %v count=%d, want false/0", detail.Requirement.InFlight, detail.Requirement.InFlightTaskCount)
	}
	byID := map[string]shared.Task{}
	for _, task := range detail.Tasks {
		byID[task.ID] = task
	}
	if m := byID[tAwaiting]; !m.AwaitingAcceptance || !m.Stale || len(m.StaleReasons) != 1 || m.StaleReasons[0] != "backlog_awaiting_acceptance" {
		t.Fatalf("awaiting-acceptance flags = %+v", m)
	}
	// Any backlog under accepting is delivered-pending-acceptance (flagged); the
	// unowned variant additionally exposes unowned=true.
	if m := byID[tAcceptingBacklog]; m.Unowned != true || !m.AwaitingAcceptance || !m.Stale ||
		len(m.StaleReasons) != 1 || m.StaleReasons[0] != "backlog_awaiting_acceptance" {
		t.Fatalf("plain accepting backlog flags = %+v", m)
	}

	// accepted requirement with open task (legacy): stale requirement_closed_with_open_task.
	_, reqAccepted := truthSetupProjectReq(t, env, leaderID, "flags-accepted")
	if err := env.store.SetRequirementStatus(ctx, reqAccepted, shared.RequirementAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("set accepted: %v", err)
	}
	tLegacyOpen := seed("legacy open under accepted", reqAccepted, healthyWorker, shared.TaskInProgress)
	tLegacyDone := seed("done under accepted", reqAccepted, healthyWorker, shared.TaskDone)
	acceptedTasks, err := env.app.BossTasks(ctx, reqAccepted)
	if err != nil {
		t.Fatalf("BossTasks accepted: %v", err)
	}
	accByID := map[string]shared.Task{}
	for _, task := range acceptedTasks {
		accByID[task.ID] = task
	}
	if m := accByID[tLegacyOpen]; !m.Stale || len(m.StaleReasons) != 1 || m.StaleReasons[0] != "requirement_closed_with_open_task" {
		t.Fatalf("legacy accepted open flags = %+v", m)
	}
	if m := accByID[tLegacyDone]; m.Stale || len(m.StaleReasons) != 0 {
		t.Fatalf("legacy accepted done flags = %+v", m)
	}
	// No read silently rewrote the legacy accepted task.
	if stored, _, _ := env.store.GetTask(ctx, tLegacyOpen); stored.Status != shared.TaskInProgress {
		t.Fatalf("read silently converged legacy task: %s", stored.Status)
	}

	// Boss flagged-task query exposes the flagged set (stale/unowned non-terminal/awaiting).
	flagged, err := env.app.BossFlaggedTasks(ctx)
	if err != nil {
		t.Fatalf("BossFlaggedTasks: %v", err)
	}
	flaggedIDs := map[string]bool{}
	for _, task := range flagged {
		flaggedIDs[task.ID] = true
		if !task.Stale && !task.AwaitingAcceptance && !(task.Unowned && task.Status != shared.TaskDone && task.Status != shared.TaskCancelled) {
			t.Fatalf("BossFlaggedTasks returned unflagged task %+v", task)
		}
	}
	for _, want := range []string{tUnowned, tStopped, tMissing, tUnownedBacklog, tAwaiting, tAcceptingBacklog, tLegacyOpen} {
		if !flaggedIDs[want] {
			t.Fatalf("BossFlaggedTasks missing %s: %+v", want, flagged)
		}
	}
	for _, notWant := range []string{tHealthy, tDone, tLegacyDone} {
		if flaggedIDs[notWant] {
			t.Fatalf("BossFlaggedTasks included healthy/terminal task %s", notWant)
		}
	}
}

// TestAcceptanceAndCancelConvergeLinkedTasks covers requirement 3 cascade:
// acceptance approval converges open linked tasks to done; rejection leaves
// them (rework); requirement cancellation (Boss cancel and requirement_update)
// converges them to cancelled. Every transition writes task.status audit rows
// (detail.auto=true) plus a requirement.tasks.converged summary.
func TestAcceptanceAndCancelConvergeLinkedTasks(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Leader Converge")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	_, reqID := truthSetupProjectReq(t, env, leaderID, "converge-accept")
	newTask := func(req, title string) string {
		out, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": req, "title": title})
		if toolErr != nil {
			t.Fatalf("task_create %s: %v", title, toolErr)
		}
		return truthMap(t, out)["id"].(string)
	}
	setTaskStatus := func(taskID, status string) {
		if _, toolErr := env.callTool(leaderID, "task_update", map[string]any{"taskId": taskID, "status": status}); toolErr != nil {
			t.Fatalf("task_update %s %s: %v", taskID, status, toolErr)
		}
	}
	backlog := newTask(reqID, "backlog")
	inProgress := newTask(reqID, "in-progress")
	blocked := newTask(reqID, "blocked")
	doneTask := newTask(reqID, "already done")
	cancelledTask := newTask(reqID, "already cancelled")
	setTaskStatus(inProgress, shared.TaskInProgress)
	setTaskStatus(blocked, shared.TaskBlocked)
	setTaskStatus(doneTask, shared.TaskDone)
	setTaskStatus(cancelledTask, shared.TaskCancelled)

	accOut, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{"requirementId": reqID, "summary": "delivered"})
	if toolErr != nil {
		t.Fatalf("acceptance_submit: %v", toolErr)
	}
	acc := truthMap(t, accOut)
	if _, err := env.app.BossSendMessage(ctx, acc["roomId"].(string), shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: json.RawMessage(`{"refMessageId":"` + acc["messageId"].(string) + `","decision":"approved"}`),
	}); err != nil {
		t.Fatalf("approve acceptance: %v", err)
	}
	storedReq, _, _ := env.store.GetRequirement(ctx, reqID)
	if storedReq.Status != shared.RequirementAccepted {
		t.Fatalf("requirement after approval = %s, want accepted", storedReq.Status)
	}
	for _, id := range []string{backlog, inProgress, blocked} {
		task, _, _ := env.store.GetTask(ctx, id)
		if task.Status != shared.TaskDone {
			t.Fatalf("task %s after acceptance = %s, want done", id, task.Status)
		}
		audits := truthAuditDetails(t, env, "task.status", id)
		if len(audits) != 1 {
			t.Fatalf("task %s task.status audits = %d, want 1: %v", id, len(audits), audits)
		}
		a := audits[0]
		if a["_actor"] != shared.BossMemberID || a["status"] != shared.TaskDone || a["auto"] != true || a["source"] != "acceptance" ||
			a["requirementId"] != reqID || a["requirementStatus"] != shared.RequirementAccepted || a["fromStatus"] == shared.TaskDone {
			t.Fatalf("converge audit for %s = %#v", id, a)
		}
	}
	if task, _, _ := env.store.GetTask(ctx, cancelledTask); task.Status != shared.TaskCancelled {
		t.Fatalf("terminal cancelled task changed: %s", task.Status)
	}
	if got := truthAuditDetails(t, env, "task.status", cancelledTask); len(got) != 0 {
		t.Fatalf("terminal cancelled task got task.status audit: %v", got)
	}
	if got := truthAuditDetails(t, env, "task.status", doneTask); len(got) != 0 {
		t.Fatalf("terminal done task got task.status audit: %v", got)
	}
	summary := truthAuditDetails(t, env, "requirement.tasks.converged", reqID)
	if len(summary) != 1 || summary[0]["_actor"] != shared.BossMemberID || summary[0]["source"] != "acceptance" ||
		summary[0]["auto"] != true || summary[0]["requirementStatus"] != shared.RequirementAccepted || summary[0]["changedCount"] != float64(3) {
		t.Fatalf("converged summary audit = %#v", summary)
	}
	reqDetail, err := env.app.BossRequirementDetail(ctx, reqID)
	if err != nil {
		t.Fatalf("BossRequirementDetail: %v", err)
	}
	if reqDetail.Requirement.InFlight || reqDetail.Requirement.InFlightTaskCount != 0 {
		t.Fatalf("accepted requirement still inFlight: %+v", reqDetail.Requirement)
	}

	// Rejection reopens for rework and must NOT converge tasks.
	_, reqReject := truthSetupProjectReq(t, env, leaderID, "converge-reject")
	rejectTask := newTask(reqReject, "still working")
	setTaskStatus(rejectTask, shared.TaskInProgress)
	rejAcc, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{"requirementId": reqReject, "summary": "try"})
	if toolErr != nil {
		t.Fatalf("acceptance_submit reject: %v", toolErr)
	}
	rejMap := truthMap(t, rejAcc)
	if _, err := env.app.BossSendMessage(ctx, rejMap["roomId"].(string), shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: json.RawMessage(`{"refMessageId":"` + rejMap["messageId"].(string) + `","decision":"rejected","note":"rework needed"}`),
	}); err != nil {
		t.Fatalf("reject acceptance: %v", err)
	}
	if got, _, _ := env.store.GetRequirement(ctx, reqReject); got.Status != shared.RequirementOpen {
		t.Fatalf("rejected requirement status = %s, want open", got.Status)
	}
	if got, _, _ := env.store.GetTask(ctx, rejectTask); got.Status != shared.TaskInProgress {
		t.Fatalf("rejected acceptance changed task: %s, want in_progress", got.Status)
	}
	if got := truthAuditDetails(t, env, "task.status", rejectTask); len(got) != 0 {
		t.Fatalf("rejection wrote task.status audits: %v", got)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.converged", reqReject); len(got) != 0 {
		t.Fatalf("rejection wrote converged summary: %v", got)
	}

	// Boss cancel converges open tasks to cancelled, inFlight false, audited.
	_, reqCancel := truthSetupProjectReq(t, env, leaderID, "converge-cancel")
	cancelBacklog := newTask(reqCancel, "cancel backlog")
	cancelInProgress := newTask(reqCancel, "cancel in-progress")
	setTaskStatus(cancelInProgress, shared.TaskInProgress)
	cancelled, err := env.app.BossCancelRequirement(ctx, reqCancel, "no longer needed")
	if err != nil {
		t.Fatalf("BossCancelRequirement: %v", err)
	}
	if cancelled.Status != shared.RequirementCancelled || cancelled.InFlight {
		t.Fatalf("cancel result = %+v", cancelled)
	}
	for _, id := range []string{cancelBacklog, cancelInProgress} {
		if got, _, _ := env.store.GetTask(ctx, id); got.Status != shared.TaskCancelled {
			t.Fatalf("cancelled req task %s = %s, want cancelled", id, got.Status)
		}
		audits := truthAuditDetails(t, env, "task.status", id)
		if len(audits) != 1 || audits[0]["_actor"] != shared.BossMemberID || audits[0]["status"] != shared.TaskCancelled ||
			audits[0]["auto"] != true || audits[0]["source"] != "cancel" || audits[0]["requirementStatus"] != shared.RequirementCancelled {
			t.Fatalf("cancel converge audit %s = %#v", id, audits)
		}
	}
	if got := truthAuditDetails(t, env, "task.status", cancelBacklog); len(got) != 1 || got[0]["fromStatus"] != shared.TaskBacklog {
		t.Fatalf("backlog cancel audit = %#v", got)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.converged", reqCancel); len(got) != 1 || got[0]["source"] != "cancel" || got[0]["changedCount"] != float64(2) {
		t.Fatalf("cancel converged summary = %#v", got)
	}
	cancelAudits := truthAuditDetails(t, env, "requirement.cancel", reqCancel)
	if len(cancelAudits) != 1 || cancelAudits[0]["_actor"] != shared.BossMemberID || cancelAudits[0]["reason"] != "no longer needed" {
		t.Fatalf("requirement.cancel audit = %#v", cancelAudits)
	}

	// requirement_update status=cancelled also converges linked tasks.
	_, reqUpdate := truthSetupProjectReq(t, env, leaderID, "converge-update")
	updateTask := newTask(reqUpdate, "updated cancel")
	setTaskStatus(updateTask, shared.TaskInProgress)
	if _, toolErr := env.callTool(leaderID, "requirement_update", map[string]any{
		"requirementId": reqUpdate, "status": shared.RequirementCancelled,
	}); toolErr != nil {
		t.Fatalf("requirement_update cancelled: %v", toolErr)
	}
	if got, _, _ := env.store.GetTask(ctx, updateTask); got.Status != shared.TaskCancelled {
		t.Fatalf("requirement_update cancelled task = %s, want cancelled", got.Status)
	}
	upAudits := truthAuditDetails(t, env, "task.status", updateTask)
	if len(upAudits) != 1 || upAudits[0]["_actor"] != leaderID || upAudits[0]["auto"] != true || upAudits[0]["source"] != "requirement_update" {
		t.Fatalf("requirement_update converge audit = %#v", upAudits)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.converged", reqUpdate); len(got) != 1 || got[0]["source"] != "requirement_update" {
		t.Fatalf("requirement_update converged summary = %#v", got)
	}
}

// TestBossReconcileLegacyStaleTasksAudited covers the explicit audited cleanup
// path: legacy stale tasks are never rewritten on read; dryRun plans; empty
// reason rejected; non-dry writes statuses + task.status/reconcile audits; and
// stale in_progress tasks reset to backlog while healthy in-progress tasks stay.
func TestBossReconcileLegacyStaleTasksAudited(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Leader Reconcile")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	healthyWorker, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Healthy Worker"})
	stoppedWorker, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Stopped Worker"})
	if _, err := env.app.StopAgent(ctx, stoppedWorker); err != nil {
		t.Fatalf("stop worker: %v", err)
	}
	_, reqLegacy := truthSetupProjectReq(t, env, leaderID, "legacy-accepted")
	seed := func(title, req, owner, status string) string {
		out, toolErr := env.callTool(leaderID, "task_create", map[string]any{"requirementId": req, "title": title})
		if toolErr != nil {
			t.Fatalf("task_create %s: %v", title, toolErr)
		}
		id := truthMap(t, out)["id"].(string)
		task, _, _ := env.store.GetTask(ctx, id)
		task.OwnerAgentID = owner
		task.Status = status
		task.UpdatedAt = nowString()
		if err := env.store.UpdateTask(ctx, task); err != nil {
			t.Fatalf("seed task %s: %v", title, err)
		}
		return id
	}
	legacyBacklog := seed("legacy backlog", reqLegacy, healthyWorker, shared.TaskBacklog)
	legacyProgress := seed("legacy in-progress", reqLegacy, healthyWorker, shared.TaskInProgress)
	if err := env.store.SetRequirementStatus(ctx, reqLegacy, shared.RequirementAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("legacy accepted status: %v", err)
	}
	before, err := env.app.BossRequirementDetail(ctx, reqLegacy)
	if err != nil {
		t.Fatalf("BossRequirementDetail before: %v", err)
	}
	if !before.Requirement.InFlight || before.Requirement.InFlightTaskCount != 1 {
		t.Fatalf("legacy accepted inFlight = %v count=%d, want true/1", before.Requirement.InFlight, before.Requirement.InFlightTaskCount)
	}
	for _, task := range before.Tasks {
		if !task.Stale || len(task.StaleReasons) != 1 || task.StaleReasons[0] != "requirement_closed_with_open_task" {
			t.Fatalf("legacy task %s flags = %+v", task.ID, task)
		}
	}

	// dryRun plans the changes without writing statuses or audits.
	dry, err := env.app.BossReconcileRequirementTasks(ctx, reqLegacy, shared.TaskReconcileInput{Reason: "legacy cleanup plan", DryRun: true})
	if err != nil {
		t.Fatalf("reconcile dryRun: %v", err)
	}
	if !dry.DryRun || len(dry.Changed) != 2 {
		t.Fatalf("dryRun result = %+v", dry)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.reconcile", reqLegacy); len(got) != 0 {
		t.Fatalf("dryRun wrote reconcile audit: %v", got)
	}
	if got, _, _ := env.store.GetTask(ctx, legacyBacklog); got.Status != shared.TaskBacklog {
		t.Fatalf("dryRun changed task: %s", got.Status)
	}
	if got := truthAuditDetails(t, env, "task.status", legacyBacklog); len(got) != 0 {
		t.Fatalf("dryRun wrote task.status audit: %v", got)
	}

	// Empty reason is rejected for a non-dry-run explicit reconcile.
	if _, err := env.app.BossReconcileRequirementTasks(ctx, reqLegacy, shared.TaskReconcileInput{}); err == nil {
		t.Fatalf("reconcile without reason: want error")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("reconcile without reason error = %v, want BAD_ARG", err)
	}
	if got, _, _ := env.store.GetTask(ctx, legacyBacklog); got.Status != shared.TaskBacklog {
		t.Fatalf("rejected reconcile changed task: %s", got.Status)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.reconcile", reqLegacy); len(got) != 0 {
		t.Fatalf("rejected reconcile wrote audit: %v", got)
	}

	// Explicit reconcile: backlog/in_progress -> done, audited per task + summary.
	res, err := env.app.BossReconcileRequirementTasks(ctx, reqLegacy, shared.TaskReconcileInput{Reason: "cleanup accepted legacy tasks"})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.DryRun || len(res.Changed) != 2 || res.Requirement.InFlight || res.Requirement.InFlightTaskCount != 0 {
		t.Fatalf("reconcile result = %+v", res)
	}
	for _, id := range []string{legacyBacklog, legacyProgress} {
		if got, _, _ := env.store.GetTask(ctx, id); got.Status != shared.TaskDone {
			t.Fatalf("reconciled task %s = %s, want done", id, got.Status)
		}
		audits := truthAuditDetails(t, env, "task.status", id)
		if len(audits) != 1 || audits[0]["_actor"] != shared.BossMemberID || audits[0]["status"] != shared.TaskDone ||
			audits[0]["auto"] != true || audits[0]["source"] != "reconcile" || audits[0]["requirementId"] != reqLegacy {
			t.Fatalf("reconcile task.status audit %s = %#v", id, audits)
		}
	}
	summaries := truthAuditDetails(t, env, "requirement.tasks.reconcile", reqLegacy)
	if len(summaries) != 1 {
		t.Fatalf("reconcile audits = %d, want 1: %#v", len(summaries), summaries)
	}
	sum := summaries[0]
	if sum["_actor"] != shared.BossMemberID || sum["reason"] != "cleanup accepted legacy tasks" || sum["changedCount"] != float64(2) ||
		sum["requirementStatus"] != shared.RequirementAccepted || sum["autoRestart"] != false || sum["autoReassign"] != false {
		t.Fatalf("reconcile audit = %#v", sum)
	}
	if changes, _ := sum["changes"].([]any); len(changes) != 2 {
		t.Fatalf("reconcile audit changes = %#v", sum["changes"])
	}
	after, err := env.app.BossRequirementDetail(ctx, reqLegacy)
	if err != nil {
		t.Fatalf("BossRequirementDetail after: %v", err)
	}
	for _, task := range after.Tasks {
		if task.Stale || len(task.StaleReasons) != 0 {
			t.Fatalf("reconciled task %s still stale: %+v", task.ID, task)
		}
	}
	// Second explicit call is still audited even with zero changes.
	again, err := env.app.BossReconcileRequirementTasks(ctx, reqLegacy, shared.TaskReconcileInput{Reason: "verify idempotent cleanup"})
	if err != nil || len(again.Changed) != 0 {
		t.Fatalf("second reconcile = %+v err=%v", again, err)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.reconcile", reqLegacy); len(got) != 2 {
		t.Fatalf("second reconcile audits = %d, want 2", len(got))
	}

	// Cancelled legacy requirement converges open tasks to cancelled.
	_, reqCancelled := truthSetupProjectReq(t, env, leaderID, "legacy-cancelled")
	cancelledTask := seed("legacy cancel", reqCancelled, healthyWorker, shared.TaskInProgress)
	if err := env.store.SetRequirementStatus(ctx, reqCancelled, shared.RequirementCancelled, nowString(), nowString()); err != nil {
		t.Fatalf("legacy cancelled status: %v", err)
	}
	cres, err := env.app.BossReconcileRequirementTasks(ctx, reqCancelled, shared.TaskReconcileInput{Reason: "cleanup cancelled legacy"})
	if err != nil || len(cres.Changed) != 1 || cres.Changed[0].To != shared.TaskCancelled {
		t.Fatalf("cancelled reconcile = %+v err=%v", cres, err)
	}
	if got, _, _ := env.store.GetTask(ctx, cancelledTask); got.Status != shared.TaskCancelled {
		t.Fatalf("cancelled legacy task = %s, want cancelled", got.Status)
	}

	// Open requirement: stale in_progress (unowned / stopped owner) resets to backlog;
	// healthy in_progress stays; owners are preserved; no agent is spawned/reassigned.
	_, reqOpen := truthSetupProjectReq(t, env, leaderID, "reconcile-open")
	unownedProgress := seed("unowned progress", reqOpen, "", shared.TaskInProgress)
	stoppedProgress := seed("stopped owner progress", reqOpen, stoppedWorker, shared.TaskInProgress)
	healthyProgress := seed("healthy progress", reqOpen, healthyWorker, shared.TaskInProgress)
	spawnsBefore := env.rt.spawnCountFor(stoppedWorker)
	ores, err := env.app.BossReconcileRequirementTasks(ctx, reqOpen, shared.TaskReconcileInput{Reason: "reset stale in-progress owners"})
	if err != nil {
		t.Fatalf("reconcile open: %v", err)
	}
	if len(ores.Changed) != 2 {
		t.Fatalf("open reconcile changed = %+v, want 2", ores.Changed)
	}
	for _, id := range []string{unownedProgress, stoppedProgress} {
		got, _, _ := env.store.GetTask(ctx, id)
		if got.Status != shared.TaskBacklog {
			t.Fatalf("stale in_progress %s = %s, want backlog", id, got.Status)
		}
		audits := truthAuditDetails(t, env, "task.status", id)
		if len(audits) != 1 || audits[0]["status"] != shared.TaskBacklog || audits[0]["auto"] != true || audits[0]["source"] != "reconcile" {
			t.Fatalf("reconcile open audit %s = %#v", id, audits)
		}
	}
	if got, _, _ := env.store.GetTask(ctx, stoppedProgress); got.OwnerAgentID != stoppedWorker {
		t.Fatalf("reconcile changed preserved owner: %s", got.OwnerAgentID)
	}
	if got, _, _ := env.store.GetTask(ctx, healthyProgress); got.Status != shared.TaskInProgress || got.OwnerAgentID != healthyWorker {
		t.Fatalf("healthy in_progress was touched: %+v", got)
	}
	openDetail, err := env.app.BossRequirementDetail(ctx, reqOpen)
	if err != nil {
		t.Fatalf("BossRequirementDetail open after: %v", err)
	}
	if !openDetail.Requirement.InFlight || openDetail.Requirement.InFlightTaskCount != 1 || openDetail.Requirement.InFlightTaskIDs[0] != healthyProgress {
		t.Fatalf("open inFlight after reconcile = %+v, want only healthy task %s", openDetail.Requirement, healthyProgress)
	}
	if got := env.rt.spawnCountFor(stoppedWorker); got != spawnsBefore {
		t.Fatalf("reconcile auto-started an agent: %d -> %d", spawnsBefore, got)
	}

	// Unknown requirement is NOT_FOUND with no audit.
	if _, err := env.app.BossReconcileRequirementTasks(ctx, "req_missing_truth", shared.TaskReconcileInput{Reason: "x"}); err == nil {
		t.Fatalf("reconcile unknown requirement: want error")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("reconcile unknown requirement error = %v", err)
	}
	if got := truthAuditDetails(t, env, "requirement.tasks.reconcile", "req_missing_truth"); len(got) != 0 {
		t.Fatalf("unknown reconcile wrote audit: %v", got)
	}
}
