package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// ----- patrol test helpers -----

// patrolPatchConfig writes a [patrol] merge-patch through the settings path
// the patrol tick re-reads. intervalSeconds is pinned high by callers so the
// background loop never ticks during a test.
func patrolPatchConfig(t *testing.T, e *m7Env, patch map[string]any) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"patrol": patch})
	if err != nil {
		t.Fatalf("marshal patrol patch: %v", err)
	}
	if _, _, err := e.app.UpdateSettings(raw); err != nil {
		t.Fatalf("update patrol settings: %v", err)
	}
}

func patrolSetStatus(t *testing.T, e *m7Env, agentID, status string, at time.Time) {
	t.Helper()
	if err := e.store.UpdateAgentStatus(e.ctx, agentID, status, "", at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set agent %s status %s: %v", agentID, status, err)
	}
}

// patrolNoticesOf returns every patrol.reminder notice written for agentID
// (any status: the delivery loop may already have marked it delivered).
func patrolNoticesOf(t *testing.T, e *m7Env, agentID string) []shared.Notice {
	t.Helper()
	all, err := e.store.ListNotices(e.ctx, agentID, "", 200)
	if err != nil {
		t.Fatalf("list notices for %s: %v", agentID, err)
	}
	out := []shared.Notice{}
	for _, n := range all {
		if n.Kind == noticeKindPatrolReminder {
			out = append(out, n)
		}
	}
	return out
}

func patrolAudits(t *testing.T, e *m7Env) []shared.AuditEntry {
	t.Helper()
	entries, err := e.store.ListAuditEntriesByActions(e.ctx, []string{patrolAuditAction}, "", "", 500)
	if err != nil {
		t.Fatalf("list patrol audits: %v", err)
	}
	return entries
}

func patrolStates(t *testing.T, e *m7Env) []shared.PatrolState {
	t.Helper()
	states, err := e.store.ListPatrolStates(e.ctx)
	if err != nil {
		t.Fatalf("list patrol states: %v", err)
	}
	return states
}

func patrolPayload(t *testing.T, n shared.Notice) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(n.Payload, &payload); err != nil {
		t.Fatalf("decode patrol notice payload: %v (%s)", err, n.Payload)
	}
	return payload
}

func patrolPayloadItems(t *testing.T, payload map[string]any) []map[string]any {
	t.Helper()
	raw, _ := payload["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("payload item is not an object: %T", item)
		}
		out = append(out, m)
	}
	return out
}

func patrolTick(t *testing.T, e *m7Env, now time.Time) {
	t.Helper()
	if err := e.app.runPatrolTick(e.ctx, now); err != nil {
		t.Fatalf("runPatrolTick(%s): %v", now.Format(time.RFC3339), err)
	}
}

// ----- tests -----

// TestPatrolThresholdBoundary: a finding below the threshold is silent; at
// exactly == the threshold it reminds once (notice + audit + state).
func TestPatrolThresholdBoundary(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600, "readyAfterSeconds": 60})
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))

	issue := f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.Number = 7
		is.CreatedAt = now.Add(-time.Hour).Format(time.RFC3339)
		is.UpdatedAt = now.Add(-60 * time.Second).Format(time.RFC3339)
	})

	// 59s elapsed: below threshold -> nothing written.
	patrolTick(t, f.e, now.Add(-time.Second))
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
		t.Fatalf("below threshold notices = %d, want 0", got)
	}
	if got := len(patrolStates(t, f.e)); got != 0 {
		t.Fatalf("below threshold states = %d, want 0", got)
	}
	if got := len(patrolAudits(t, f.e)); got != 0 {
		t.Fatalf("below threshold audits = %d, want 0", got)
	}

	// Exactly 60s elapsed: overdue (== counts).
	patrolTick(t, f.e, now)
	notices := patrolNoticesOf(t, f.e, f.leader)
	if len(notices) != 1 {
		t.Fatalf("at-threshold notices = %d, want 1", len(notices))
	}
	payload := patrolPayload(t, notices[0])
	if payload["count"] != float64(1) {
		t.Fatalf("payload count = %v, want 1", payload["count"])
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "issue #7") {
		t.Fatalf("payload message = %q, want issue #7", msg)
	}
	if hint, _ := payload["hint"].(string); !strings.Contains(hint, "不会自动") {
		t.Fatalf("payload hint = %q, want the no-auto-action hint", hint)
	}
	items := patrolPayloadItems(t, payload)
	if len(items) != 1 || items[0]["rule"] != work.PatrolRuleReadyUnclaimed || items[0]["issueId"] != issue.ID {
		t.Fatalf("payload items = %v", items)
	}
	if items[0]["key"] != work.PatrolKey(work.PatrolRuleReadyUnclaimed, issue.ID) {
		t.Fatalf("payload item key = %v", items[0]["key"])
	}

	states := patrolStates(t, f.e)
	if len(states) != 1 {
		t.Fatalf("states = %d, want 1", len(states))
	}
	st := states[0]
	if st.Rule != work.PatrolRuleReadyUnclaimed || st.SubjectID != issue.ID || st.TargetAgentID != f.leader ||
		st.NotifyCount != 1 || st.FirstSeenAt != "2026-01-02T12:00:00Z" || st.LastNotifiedAt != "2026-01-02T12:00:00Z" {
		t.Fatalf("unexpected state: %+v", st)
	}
	audits := patrolAudits(t, f.e)
	if len(audits) != 1 || audits[0].ActorID != "system" || audits[0].Target != st.Key {
		t.Fatalf("unexpected audits: %+v", audits)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(audits[0].Detail), &detail); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if detail["rule"] != work.PatrolRuleReadyUnclaimed || detail["targetAgentId"] != f.leader || detail["notifyCount"] != float64(1) {
		t.Fatalf("unexpected audit detail: %v", detail)
	}
}

// TestPatrolRoutingEscalation covers the management-chain routing matrix.
func TestPatrolRoutingEscalation(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

	t.Run("task owned by niuma reminds its usable leader", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600})
		patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
		patrolSetStatus(t, f.e, f.niuma, shared.AgentIdle, now.Add(-time.Hour))
		issue := f.seedIssue(f.p1, f.leader, "Issue idle", nil)
		task := f.seedTask(issue.ID, f.niuma, "Idle task", func(tk *shared.Task) {
			tk.UpdatedAt = now.Add(-20 * time.Minute).Format(time.RFC3339)
		})

		patrolTick(t, f.e, now)

		notices := patrolNoticesOf(t, f.e, f.leader)
		if len(notices) != 1 {
			t.Fatalf("leader notices = %d, want 1", len(notices))
		}
		items := patrolPayloadItems(t, patrolPayload(t, notices[0]))
		if len(items) != 1 || items[0]["rule"] != work.PatrolRuleTaskIdle ||
			items[0]["taskId"] != task.ID || items[0]["issueId"] != issue.ID {
			t.Fatalf("items = %v", items)
		}
		if got := len(patrolNoticesOf(t, f.e, f.niuma)); got != 0 {
			t.Fatalf("niuma notices = %d, want 0", got)
		}
		if got := len(patrolNoticesOf(t, f.e, f.cosID)); got != 0 {
			t.Fatalf("cos notices = %d, want 0", got)
		}

		// No automatic action: agent status, task and issue rows are untouched.
		ag, _, _ := f.e.store.GetAgent(f.ctx, f.niuma)
		if ag.Status != shared.AgentIdle {
			t.Fatalf("niuma status changed to %q", ag.Status)
		}
		gotTask, _, _ := f.e.store.GetTask(f.ctx, task.ID)
		if gotTask.Status != shared.TaskInProgress || gotTask.UpdatedAt != task.UpdatedAt {
			t.Fatalf("task mutated: %+v", gotTask)
		}
		gotIssue, _, _ := f.e.store.GetIssue(f.ctx, issue.ID)
		if gotIssue.Status != issue.Status || gotIssue.UpdatedAt != issue.UpdatedAt || gotIssue.OwnerAgentID != issue.OwnerAgentID {
			t.Fatalf("issue mutated: %+v", gotIssue)
		}
	})

	t.Run("niuma task escalates to cos when its leader is unusable", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600, "agentAfterSeconds": 86400})
		patrolSetStatus(t, f.e, f.leader, shared.AgentStalled, now.Add(-time.Hour))
		patrolSetStatus(t, f.e, f.niuma, shared.AgentIdle, now.Add(-time.Hour))
		issue := f.seedIssue(f.p1, f.leader, "Issue idle", nil)
		f.seedTask(issue.ID, f.niuma, "Idle task", func(tk *shared.Task) {
			tk.UpdatedAt = now.Add(-20 * time.Minute).Format(time.RFC3339)
		})

		patrolTick(t, f.e, now)

		if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
			t.Fatalf("stalled leader notices = %d, want 0", got)
		}
		notices := patrolNoticesOf(t, f.e, f.cosID)
		if len(notices) != 1 {
			t.Fatalf("cos notices = %d, want 1", len(notices))
		}
		items := patrolPayloadItems(t, patrolPayload(t, notices[0]))
		if len(items) != 1 || items[0]["rule"] != work.PatrolRuleTaskIdle {
			t.Fatalf("cos items = %v", items)
		}
	})

	t.Run("leader in error escalates to cos", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600})
		patrolSetStatus(t, f.e, f.leader, shared.AgentError, now.Add(-time.Hour))
		patrolSetStatus(t, f.e, f.niuma, shared.AgentIdle, now.Add(-time.Hour))

		patrolTick(t, f.e, now)

		notices := patrolNoticesOf(t, f.e, f.cosID)
		if len(notices) != 1 {
			t.Fatalf("cos notices = %d, want 1", len(notices))
		}
		items := patrolPayloadItems(t, patrolPayload(t, notices[0]))
		if len(items) != 1 || items[0]["rule"] != work.PatrolRuleAgentUnrecovered || items[0]["agentId"] != f.leader {
			t.Fatalf("cos items = %v", items)
		}
		if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
			t.Fatalf("leader notices = %d, want 0", got)
		}
	})

	t.Run("cos is never reminded about itself", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600})
		patrolSetStatus(t, f.e, f.cosID, shared.AgentError, now.Add(-time.Hour))
		patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))

		patrolTick(t, f.e, now)

		if got := len(patrolNoticesOf(t, f.e, f.cosID)); got != 0 {
			t.Fatalf("cos notices = %d, want 0", got)
		}
		if got := len(patrolStates(t, f.e)); got != 0 {
			t.Fatalf("states = %d, want 0", got)
		}
	})

	t.Run("handback reminds the issue owner leader", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600, "pendingAfterSeconds": 1})
		patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
		patrolSetStatus(t, f.e, f.niuma, shared.AgentIdle, now.Add(-time.Hour))
		issue := f.seedIssue(f.p1, f.leader, "Issue with handback", func(is *shared.Issue) {
			is.Number = 12
		})
		tickNow := time.Now().UTC().Add(time.Minute)
		task := f.seedTask(issue.ID, f.niuma, "Handback task", func(tk *shared.Task) {
			tk.UpdatedAt = tickNow.Add(-time.Minute).Format(time.RFC3339)
		})
		msg := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
			"body": "done, see PR", "taskId": task.ID,
		})

		patrolTick(t, f.e, tickNow)

		notices := patrolNoticesOf(t, f.e, f.leader)
		if len(notices) != 1 {
			t.Fatalf("leader notices = %d, want 1", len(notices))
		}
		items := patrolPayloadItems(t, patrolPayload(t, notices[0]))
		if len(items) != 1 || items[0]["rule"] != work.PatrolRulePendingOverdue ||
			items[0]["requestMessageId"] != messageID(t, msg) {
			t.Fatalf("leader items = %v", items)
		}
		if msgText, _ := items[0]["message"].(string); !strings.Contains(msgText, "handback") {
			t.Fatalf("handback item message = %q, want kind handback", msgText)
		}
		if got := len(patrolNoticesOf(t, f.e, f.cosID)); got != 0 {
			t.Fatalf("cos notices = %d, want 0", got)
		}
	})

	t.Run("final_rollup and proposal remind the cos", func(t *testing.T) {
		f := newWorkDecisionEnv(t)
		patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600, "pendingAfterSeconds": 1})
		patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
		patrolSetStatus(t, f.e, f.niuma, shared.AgentIdle, now.Add(-time.Hour))
		issue := f.seedIssue(f.p1, f.leader, "Issue for rollup", func(is *shared.Issue) {
			is.Number = 21
		})
		rollup := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
			"body": "please accept", "issueIds": []string{issue.ID},
		})
		proposal := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"body": "propose", "projectId": f.p1, "title": "New issue title",
			"background": "bg", "desiredResult": "dr",
		})
		tickNow := time.Now().UTC().Add(time.Minute)

		patrolTick(t, f.e, tickNow)

		notices := patrolNoticesOf(t, f.e, f.cosID)
		if len(notices) != 1 {
			t.Fatalf("cos notices = %d, want 1 (merged)", len(notices))
		}
		payload := patrolPayload(t, notices[0])
		if payload["count"] != float64(2) {
			t.Fatalf("cos payload count = %v, want 2", payload["count"])
		}
		items := patrolPayloadItems(t, payload)
		gotKinds := map[string]bool{}
		for _, item := range items {
			if item["rule"] != work.PatrolRulePendingOverdue {
				t.Fatalf("unexpected rule %v", item["rule"])
			}
			msgText, _ := item["message"].(string)
			if strings.Contains(msgText, "final_rollup") {
				gotKinds["final_rollup"] = true
			}
			if strings.Contains(msgText, "proposal") {
				gotKinds["proposal"] = true
			}
			if item["requestMessageId"] == messageID(t, rollup) || item["requestMessageId"] == messageID(t, proposal) {
				continue
			}
			t.Fatalf("unknown requestMessageId in item: %v", item)
		}
		if !gotKinds["final_rollup"] || !gotKinds["proposal"] {
			t.Fatalf("cos items missing kinds: %v (items=%v)", gotKinds, items)
		}
		if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
			t.Fatalf("leader notices = %d, want 0", got)
		}
	})
}

// TestPatrolMergesFindingsPerTarget: two findings for the same target produce
// one notice with count=2; a different target gets its own notice.
func TestPatrolMergesFindingsPerTarget(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{"intervalSeconds": 3600})
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
	patrolSetStatus(t, f.e, f.niuma, shared.AgentIdle, now.Add(-time.Hour))
	issue := f.seedIssue(f.p1, f.leader, "Issue with two idle tasks", nil)
	f.seedTask(issue.ID, f.niuma, "Task A", func(tk *shared.Task) {
		tk.UpdatedAt = now.Add(-20 * time.Minute).Format(time.RFC3339)
	})
	f.seedTask(issue.ID, f.niuma, "Task B", func(tk *shared.Task) {
		tk.UpdatedAt = now.Add(-25 * time.Minute).Format(time.RFC3339)
	})
	// A second leader in error gives the CoS its own separate notice.
	leaderB, _ := f.e.createLeader("Leader B")
	patrolSetStatus(t, f.e, leaderB, shared.AgentError, now.Add(-time.Hour))

	patrolTick(t, f.e, now)

	leaderNotices := patrolNoticesOf(t, f.e, f.leader)
	if len(leaderNotices) != 1 {
		t.Fatalf("leader notices = %d, want 1 merged", len(leaderNotices))
	}
	payload := patrolPayload(t, leaderNotices[0])
	if payload["count"] != float64(2) {
		t.Fatalf("leader payload count = %v, want 2", payload["count"])
	}
	if items := patrolPayloadItems(t, payload); len(items) != 2 {
		t.Fatalf("leader items = %d, want 2", len(items))
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "2 条") || !strings.Contains(msg, "共 2 条") {
		t.Fatalf("merged headline = %q", msg)
	}
	// One audit per finding, two state rows for the merged notice.
	if got := len(patrolAudits(t, f.e)); got != 3 {
		t.Fatalf("audits = %d, want 3 (2 leader + 1 cos)", got)
	}
	cosNotices := patrolNoticesOf(t, f.e, f.cosID)
	if len(cosNotices) != 1 {
		t.Fatalf("cos notices = %d, want 1", len(cosNotices))
	}
	if got := patrolPayload(t, cosNotices[0])["count"]; got != float64(1) {
		t.Fatalf("cos payload count = %v, want 1", got)
	}
}

// TestPatrolCooldown: one reminder per cooldown window; after the window a
// repeat increments notifyCount.
func TestPatrolCooldown(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 3600, "cooldownSeconds": 600, "readyAfterSeconds": 60,
	})
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
	f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.CreatedAt = now.Add(-2 * time.Hour).Format(time.RFC3339)
		is.UpdatedAt = now.Add(-time.Hour).Format(time.RFC3339)
	})

	patrolTick(t, f.e, now)
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 1 {
		t.Fatalf("first tick notices = %d, want 1", got)
	}

	// Inside the cooldown: no re-send, state unchanged.
	patrolTick(t, f.e, now.Add(time.Minute))
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 1 {
		t.Fatalf("cooldown tick notices = %d, want 1", got)
	}
	if st := patrolStates(t, f.e); len(st) != 1 || st[0].NotifyCount != 1 {
		t.Fatalf("cooldown states = %+v, want notifyCount 1", st)
	}

	// After the cooldown: re-send and notifyCount=2.
	patrolTick(t, f.e, now.Add(600*time.Second+time.Second))
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 2 {
		t.Fatalf("post-cooldown notices = %d, want 2", got)
	}
	if st := patrolStates(t, f.e); len(st) != 1 || st[0].NotifyCount != 2 ||
		st[0].FirstSeenAt != "2026-01-02T12:00:00Z" {
		t.Fatalf("post-cooldown states = %+v, want notifyCount 2 with preserved firstSeenAt", st)
	}
	if got := len(patrolAudits(t, f.e)); got != 2 {
		t.Fatalf("audits = %d, want 2", got)
	}
}

// TestPatrolResolvedThenRecurs: a resolved finding drops its state and a
// recurrence reminds again immediately.
func TestPatrolResolvedThenRecurs(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 3600, "cooldownSeconds": 3600, "readyAfterSeconds": 60,
	})
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
	issue := f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.CreatedAt = now.Add(-time.Hour).Format(time.RFC3339)
		is.UpdatedAt = now.Add(-time.Hour).Format(time.RFC3339)
	})

	patrolTick(t, f.e, now)
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 1 {
		t.Fatalf("first tick notices = %d, want 1", got)
	}
	if got := len(patrolStates(t, f.e)); got != 1 {
		t.Fatalf("states = %d, want 1", got)
	}

	// Resolve: the issue leaves ready -> next tick prunes the state.
	issue.Status = shared.IssueInProgress
	if err := f.e.store.UpdateIssue(f.ctx, issue); err != nil {
		t.Fatalf("update issue: %v", err)
	}
	patrolTick(t, f.e, now.Add(time.Minute))
	if got := len(patrolStates(t, f.e)); got != 0 {
		t.Fatalf("after resolve states = %d, want 0", got)
	}

	// Recur: back to ready (still way past the threshold, still inside the old
	// cooldown) -> reminds again because the state was dropped.
	issue.Status = shared.IssueReady
	if err := f.e.store.UpdateIssue(f.ctx, issue); err != nil {
		t.Fatalf("re-open issue: %v", err)
	}
	patrolTick(t, f.e, now.Add(2*time.Minute))
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 2 {
		t.Fatalf("recurrence notices = %d, want 2", got)
	}
	if st := patrolStates(t, f.e); len(st) != 1 || st[0].NotifyCount != 1 {
		t.Fatalf("recurrence state = %+v, want fresh notifyCount 1", st)
	}
}

// TestPatrolQuietWindow: inside the window nothing is evaluated, sent or
// stored; outside it the normal tick runs.
func TestPatrolQuietWindow(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 3600, "quietWindow": "23:00-23:30", "readyAfterSeconds": 60,
	})
	base := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, base.Add(-time.Hour))
	f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.CreatedAt = base.Add(-2 * time.Hour).Format(time.RFC3339)
		is.UpdatedAt = base.Add(-time.Hour).Format(time.RFC3339)
	})

	quietNow := time.Date(2026, 1, 2, 23, 10, 0, 0, time.Local)
	patrolTick(t, f.e, quietNow)
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
		t.Fatalf("quiet tick notices = %d, want 0", got)
	}
	if got := len(patrolStates(t, f.e)); got != 0 {
		t.Fatalf("quiet tick states = %d, want 0", got)
	}
	if got := len(patrolAudits(t, f.e)); got != 0 {
		t.Fatalf("quiet tick audits = %d, want 0", got)
	}

	afterQuiet := time.Date(2026, 1, 2, 23, 30, 0, 0, time.Local)
	patrolTick(t, f.e, afterQuiet)
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 1 {
		t.Fatalf("outside-window notices = %d, want 1", got)
	}
}

// TestPatrolDisabledWritesNothing: enabled=false is a full no-op.
func TestPatrolDisabledWritesNothing(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"enabled": false, "intervalSeconds": 3600, "readyAfterSeconds": 60,
	})
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
	f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.CreatedAt = now.Add(-2 * time.Hour).Format(time.RFC3339)
		is.UpdatedAt = now.Add(-time.Hour).Format(time.RFC3339)
	})

	patrolTick(t, f.e, now)

	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
		t.Fatalf("disabled notices = %d, want 0", got)
	}
	if got := len(patrolStates(t, f.e)); got != 0 {
		t.Fatalf("disabled states = %d, want 0", got)
	}
	if got := len(patrolAudits(t, f.e)); got != 0 {
		t.Fatalf("disabled audits = %d, want 0", got)
	}
	if got := f.e.app.patrolLastTick(); got != "" {
		t.Fatalf("disabled lastTickAt = %q, want empty", got)
	}
}

// TestPatrolLoopPassesLocalTime: patrolLoop hands runPatrolTick a time that
// keeps its local Location, so quiet_window (local HH:MM-HH:MM) is judged in
// local time rather than UTC.
func TestPatrolLoopPassesLocalTime(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 1, "quietWindow": "23:00-23:30", "readyAfterSeconds": 60,
	})
	// 23:10 in UTC+8 is 15:10 UTC: inside the local quiet window, outside it
	// if the loop wrongly passed a UTC clock.
	zone := time.FixedZone("UTC+8", 8*3600)
	localNow := time.Date(2026, 1, 2, 23, 10, 0, 0, zone)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, localNow.Add(-time.Hour))
	f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.CreatedAt = localNow.Add(-2 * time.Hour).Format(time.RFC3339)
		is.UpdatedAt = localNow.Add(-time.Hour).Format(time.RFC3339)
	})
	prev := patrolNow
	patrolNow = func() time.Time { return localNow }
	t.Cleanup(func() { patrolNow = prev })

	loopCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.e.app.patrolLoop(loopCtx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	deadline := time.Now().Add(10 * time.Second)
	for f.e.app.patrolLastTick() == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got, want := f.e.app.patrolLastTick(), localNow.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("loop lastTickAt = %q, want %q", got, want)
	}
	if got := len(patrolNoticesOf(t, f.e, f.leader)); got != 0 {
		t.Fatalf("quiet-window loop notices = %d, want 0 (local quiet window must mute the loop)", got)
	}
	if got := len(patrolStates(t, f.e)); got != 0 {
		t.Fatalf("quiet-window loop states = %d, want 0", got)
	}
}

// TestPatrolEmptyHubIsSilent: nothing to patrol means no notice, audit or
// state at all.
func TestPatrolEmptyHubIsSilent(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	raw, _ := json.Marshal(map[string]any{"patrol": map[string]any{"intervalSeconds": 3600}})
	if _, _, err := env.app.UpdateSettings(raw); err != nil {
		t.Fatalf("update patrol settings: %v", err)
	}
	if err := env.app.runPatrolTick(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("runPatrolTick: %v", err)
	}
	states, err := env.store.ListPatrolStates(ctx)
	if err != nil {
		t.Fatalf("list patrol states: %v", err)
	}
	if len(states) != 0 {
		t.Fatalf("empty hub states = %d, want 0", len(states))
	}
	audits, err := env.store.ListAuditEntriesByActions(ctx, []string{patrolAuditAction}, "", "", 100)
	if err != nil {
		t.Fatalf("list patrol audits: %v", err)
	}
	if len(audits) != 0 {
		t.Fatalf("empty hub audits = %d, want 0", len(audits))
	}
	if got := env.app.patrolLastTick(); got == "" {
		t.Fatalf("lastTickAt empty after an enabled tick")
	}
}

// TestPatrolReleaseRuns: passed runs are ignored, a timed-out running run
// reminds the CoS, and a failed run is reminded at most once.
func TestPatrolReleaseRuns(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 3600, "releaseAfterSeconds": 60, "cooldownSeconds": 300,
	})
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, time.Now().UTC().Add(-time.Hour))
	start := time.Now().UTC()

	startRun := func(name string) string {
		t.Helper()
		out, serr := f.e.callTool(f.cosID, "patrol_run_start", map[string]any{"name": name})
		if serr != nil {
			t.Fatalf("patrol_run_start %s: %s %s", name, serr.Code, serr.Message)
		}
		run := out["run"].(map[string]any)
		if run["status"] != shared.PatrolRunRunning || run["kind"] != "release" {
			t.Fatalf("started run = %v", run)
		}
		return run["id"].(string)
	}
	endRun := func(id, status string, note string) {
		t.Helper()
		args := map[string]any{"runId": id, "status": status}
		if note != "" {
			args["note"] = note
		}
		out, serr := f.e.callTool(f.cosID, "patrol_run_end", args)
		if serr != nil {
			t.Fatalf("patrol_run_end %s: %s %s", id, serr.Code, serr.Message)
		}
		run := out["run"].(map[string]any)
		if run["status"] != status || run["finishedAt"] == "" || run["finishedAt"] == nil {
			t.Fatalf("ended run = %v", run)
		}
		if note != "" && run["note"] != note {
			t.Fatalf("ended run note = %v, want %s", run["note"], note)
		}
	}

	// Passed run: no reminder.
	passedID := startRun("release passed")
	endRun(passedID, shared.PatrolRunPassed, "all green")
	patrolTick(t, f.e, start.Add(2*time.Hour))
	if got := len(patrolNoticesOf(t, f.e, f.cosID)); got != 0 {
		t.Fatalf("passed run notices = %d, want 0", got)
	}

	// Failed run: reminded once, never again.
	failedID := startRun("release failed")
	endRun(failedID, shared.PatrolRunFailed, "gate red")
	patrolTick(t, f.e, start.Add(2*time.Hour+time.Minute))
	cosNotices := patrolNoticesOf(t, f.e, f.cosID)
	if len(cosNotices) != 1 {
		t.Fatalf("failed run notices = %d, want 1", len(cosNotices))
	}
	items := patrolPayloadItems(t, patrolPayload(t, cosNotices[0]))
	if len(items) != 1 || items[0]["rule"] != work.PatrolRuleReleaseStalled || items[0]["runId"] != failedID {
		t.Fatalf("failed run items = %v", items)
	}
	if msgText, _ := items[0]["message"].(string); !strings.Contains(msgText, "failed") {
		t.Fatalf("failed run message = %q, want failed", msgText)
	}
	patrolTick(t, f.e, start.Add(2*time.Hour+2*time.Minute))
	if got := len(patrolNoticesOf(t, f.e, f.cosID)); got != 1 {
		t.Fatalf("failed run second tick notices = %d, want 1", got)
	}
	if st := patrolStates(t, f.e); len(st) != 1 || st[0].NotifyCount != 1 {
		t.Fatalf("failed run states = %+v, want one row with notifyCount 1", st)
	}

	// Running run past releaseAfter: reminded to the CoS.
	runningID := startRun("release running")
	run, found, err := f.e.store.GetPatrolRun(f.e.ctx, runningID)
	if err != nil || !found {
		t.Fatalf("get running run: found=%v err=%v", found, err)
	}
	startedAt, perr := time.Parse(time.RFC3339, run.StartedAt)
	if perr != nil {
		t.Fatalf("parse run startedAt %q: %v", run.StartedAt, perr)
	}
	// Before the release window it is silent.
	patrolTick(t, f.e, startedAt.Add(30*time.Second))
	if got := len(patrolNoticesOf(t, f.e, f.cosID)); got != 1 {
		t.Fatalf("running run pre-window notices = %d, want 1", got)
	}
	patrolTick(t, f.e, startedAt.Add(61*time.Second))
	cosNotices = patrolNoticesOf(t, f.e, f.cosID)
	if len(cosNotices) != 2 {
		t.Fatalf("running run notices = %d, want 2 total", len(cosNotices))
	}
	last := patrolPayloadItems(t, patrolPayload(t, cosNotices[len(cosNotices)-1]))
	if len(last) != 1 || last[0]["runId"] != runningID {
		t.Fatalf("running run items = %v", last)
	}
	if msgText, _ := last[0]["message"].(string); !strings.Contains(msgText, "running") {
		t.Fatalf("running run message = %q, want running", msgText)
	}
}

// TestPatrolToolsPermissionsAndStatus: patrol_* tools are CoS-only and
// patrol_status carries the read model.
func TestPatrolToolsPermissionsAndStatus(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 3600, "cooldownSeconds": 600, "readyAfterSeconds": 60,
	})
	// A near-now tick keeps patrol_status inside the cooldown it projects.
	now := time.Now().UTC().Truncate(time.Second)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
	f.seedIssue(f.p1, f.leader, "Ready issue", func(is *shared.Issue) {
		is.Status = shared.IssueReady
		is.CreatedAt = now.Add(-2 * time.Hour).Format(time.RFC3339)
		is.UpdatedAt = now.Add(-time.Hour).Format(time.RFC3339)
	})
	if _, serr := f.e.callTool(f.cosID, "patrol_run_start", map[string]any{"name": "release 1.2.3"}); serr != nil {
		t.Fatalf("patrol_run_start: %s %s", serr.Code, serr.Message)
	}
	patrolTick(t, f.e, now)

	// CoS gets the full read model.
	out, serr := f.e.callTool(f.cosID, "patrol_status", map[string]any{})
	if serr != nil {
		t.Fatalf("patrol_status as cos: %s %s", serr.Code, serr.Message)
	}
	if out["enabled"] != true || out["intervalSeconds"] != float64(3600) || out["cooldownSeconds"] != float64(600) {
		t.Fatalf("status config fields = %v", out)
	}
	wantLast := now.Format(time.RFC3339)
	wantNext := now.Add(time.Hour).Format(time.RFC3339)
	wantCooldownUntil := now.Add(600 * time.Second).Format(time.RFC3339)
	if out["lastTickAt"] != wantLast {
		t.Fatalf("lastTickAt = %v, want %s", out["lastTickAt"], wantLast)
	}
	if out["nextTickAt"] != wantNext {
		t.Fatalf("nextTickAt = %v, want %s", out["nextTickAt"], wantNext)
	}
	if out["inQuietWindow"] != false {
		t.Fatalf("inQuietWindow = %v", out["inQuietWindow"])
	}
	thresholds, _ := out["thresholds"].(map[string]any)
	if thresholds["readyAfterSeconds"] != float64(60) || thresholds["taskIdleAfterSeconds"] != float64(900) ||
		thresholds["noticeBacklogCount"] != float64(5) || thresholds["releaseAfterSeconds"] != float64(1800) {
		t.Fatalf("thresholds = %v", thresholds)
	}
	findings, _ := out["findings"].([]any)
	if len(findings) != 1 {
		t.Fatalf("findings = %v, want 1", findings)
	}
	finding := findings[0].(map[string]any)
	if finding["rule"] != work.PatrolRuleReadyUnclaimed || finding["targetAgentId"] != f.leader ||
		finding["notifyCount"] != float64(1) || finding["cooldownUntil"] != wantCooldownUntil {
		t.Fatalf("finding = %v", finding)
	}
	runs, _ := out["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs = %v, want 1", runs)
	}
	if run := runs[0].(map[string]any); run["name"] != "release 1.2.3" || run["status"] != shared.PatrolRunRunning {
		t.Fatalf("run = %v", run)
	}
	watchdogs, ok := out["watchdogs"].(map[string]any)
	if !ok {
		t.Fatalf("watchdogs missing: %v", out["watchdogs"])
	}
	if watchdogs["total"] != float64(0) || watchdogs["active"] != float64(0) || watchdogs["paused"] != float64(0) {
		t.Fatalf("watchdogs summary = %v", watchdogs)
	}
	if recent, _ := watchdogs["recent"].([]any); len(recent) != 0 {
		t.Fatalf("watchdogs recent = %v, want empty", recent)
	}

	// Leader and Niuma are denied on every patrol_* tool.
	for _, actor := range []string{f.leader, f.niuma} {
		for _, call := range []struct {
			tool string
			args map[string]any
		}{
			{"patrol_status", map[string]any{}},
			{"patrol_run_start", map[string]any{"name": "x"}},
			{"patrol_run_end", map[string]any{"runId": "prun_x", "status": "passed"}},
		} {
			_, serr := f.e.callTool(actor, call.tool, call.args)
			if serr == nil || serr.Code != shared.CodeToolForbidden {
				t.Fatalf("%s %s: serr = %v, want %s", actor, call.tool, serr, shared.CodeToolForbidden)
			}
		}
	}

	// Argument validation + unknown run.
	if _, serr := f.e.callTool(f.cosID, "patrol_status", map[string]any{"bogus": 1}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("strict patrol_status args: %v", serr)
	}
	if _, serr := f.e.callTool(f.cosID, "patrol_run_start", map[string]any{"name": ""}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("patrol_run_start empty name: %v", serr)
	}
	if _, serr := f.e.callTool(f.cosID, "patrol_run_end", map[string]any{"runId": "prun_missing", "status": "passed"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("patrol_run_end missing run: %v", serr)
	}
	if _, serr := f.e.callTool(f.cosID, "patrol_run_end", map[string]any{"runId": "prun_missing", "status": "bogus"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("patrol_run_end bad status: %v", serr)
	}
}

// TestPatrolNoticeBacklogSelfTarget: an agent's own pending notices (patrol
// reminders excluded) target that agent directly, and patrol.reminder notices
// never count toward the backlog.
func TestPatrolNoticeBacklogSelfTarget(t *testing.T) {
	f := newWorkDecisionEnv(t)
	patrolPatchConfig(t, f.e, map[string]any{
		"intervalSeconds": 3600, "noticeBacklogCount": 3, "noticeBacklogAfterSeconds": 60,
	})
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	patrolSetStatus(t, f.e, f.leader, shared.AgentIdle, now.Add(-time.Hour))
	// A bare seeded agent with no room/delivery activity: nothing will push to
	// it, so its pending notices stay pending (a delivery push would mark the
	// whole inbox delivered and make the backlog flaky).
	backlogAgent := "ag_patrol_backlog"
	if err := f.e.store.CreateAgent(f.ctx, shared.Agent{
		ID: backlogAgent, Role: shared.RoleNiuma, Name: "Backlog Niuma", LeaderID: f.leader,
		Status: shared.AgentIdle, Runtime: shared.RuntimeDSH,
		CreatedAt: now.Add(-time.Hour).Format(time.RFC3339),
		UpdatedAt: now.Add(-time.Hour).Format(time.RFC3339),
	}, "{}"); err != nil {
		t.Fatalf("seed backlog agent: %v", err)
	}
	seq := 0
	insert := func(agentID, kind string, at time.Time) {
		t.Helper()
		seq++
		raw, _ := json.Marshal(map[string]any{"message": "old notice", "hint": "h"})
		if err := f.e.store.InsertNotice(f.ctx, shared.Notice{
			ID:        "not_test_" + kind + "_" + at.Format("150405") + "_" + string(rune('a'+seq)),
			AgentID:   agentID,
			Kind:      kind,
			Payload:   raw,
			Priority:  1,
			Status:    shared.NoticePending,
			CreatedAt: at.Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("insert notice: %v", err)
		}
	}
	// The leader holds patrol.reminder notices only (they never count); the
	// backlog agent holds two other notices, below the threshold of 3.
	insert(f.leader, noticeKindPatrolReminder, now.Add(-2*time.Hour))
	insert(f.leader, noticeKindPatrolReminder, now.Add(-2*time.Hour))
	insert(backlogAgent, shared.NoticeKindWatchdogFired, now.Add(-2*time.Hour))
	insert(backlogAgent, shared.NoticeKindWatchdogFired, now.Add(-time.Hour))

	patrolTick(t, f.e, now)
	if got := len(patrolNoticesOf(t, f.e, backlogAgent)); got != 0 {
		t.Fatalf("backlog below threshold notices = %d, want 0", got)
	}

	// One more non-patrol notice reaches the threshold and the oldest is
	// overdue -> the agent is reminded directly.
	insert(backlogAgent, shared.NoticeKindWatchdogFired, now.Add(-time.Hour))
	patrolTick(t, f.e, now)
	notices := patrolNoticesOf(t, f.e, backlogAgent)
	if len(notices) != 1 {
		t.Fatalf("backlog notices = %d, want 1", len(notices))
	}
	items := patrolPayloadItems(t, patrolPayload(t, notices[0]))
	if len(items) != 1 || items[0]["rule"] != work.PatrolRuleNoticeBacklog || items[0]["agentId"] != backlogAgent {
		t.Fatalf("backlog items = %v", items)
	}
	st := patrolStates(t, f.e)
	if len(st) != 1 || st[0].TargetAgentID != backlogAgent {
		t.Fatalf("backlog state = %+v, want target agent itself", st)
	}
}
