package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// TestIssueUpdateRechecksOwnershipInsideTransaction simulates a concurrent
// issue transfer landing before the update transaction's fresh read. A leader
// whose ownership was stale must be rejected inside the transaction and must
// not write the old owner back.
func TestIssueUpdateRechecksOwnershipInsideTransaction(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	created := f.create(t, map[string]any{
		"projectId": f.p1, "title": "concurrent owner issue", "goal": "goal",
		"frame": "old frame", "ownerAgentId": f.leaderA,
	})
	issueID := created["id"].(string)
	before := f.stored(t, issueID)

	oldHook := issueTxBeforeRecheckHook
	t.Cleanup(func() { issueTxBeforeRecheckHook = oldHook })
	hookCalls := 0
	issueTxBeforeRecheckHook = func(ctx context.Context, q ports.Queries) {
		hookCalls++
		if err := q.SetIssueOwner(ctx, issueID, f.leaderB, nowString()); err != nil {
			t.Fatalf("hook transfer issue owner: %v", err)
		}
	}
	beforeAudits := len(issueT2Audits(t, env, issueID))
	beforeEvent := env.app.Bus().LastID()
	_, toolErr := env.callTool(f.leaderA, "issue_update", map[string]any{
		"issueId": issueID, "frame": "stale leader frame edit",
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("stale owner issue_update: want FORBIDDEN, got %v", toolErr)
	}
	after := f.stored(t, issueID)
	if after.Frame != before.Frame || after.OwnerAgentID != f.leaderA || after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("stale owner write changed issue: before=%+v after=%+v", before, after)
	}
	if got := len(issueT2Audits(t, env, issueID)); got != beforeAudits {
		t.Fatalf("stale owner wrote audits: %d -> %d", beforeAudits, got)
	}
	if evs := issueT2Events(t, env, beforeEvent, "issue.updated", issueID); len(evs) != 0 {
		t.Fatalf("stale owner published events: %v", evs)
	}
	if hookCalls != 1 {
		t.Fatalf("issue recheck hook calls = %d, want 1", hookCalls)
	}

	// After the rollback the real owner can update, and a committed transfer
	// makes the old owner's later update fail without reverting ownership.
	issueTxBeforeRecheckHook = oldHook
	if _, toolErr := env.callTool(f.leaderA, "issue_update", map[string]any{
		"issueId": issueID, "frame": "owner frame after rollback",
	}); toolErr != nil {
		t.Fatalf("owner update after rollback: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.cosID, "issue_owner", map[string]any{
		"issueId": issueID, "action": "transfer", "ownerAgentId": f.leaderB,
	}); toolErr != nil {
		t.Fatalf("transfer issue owner: %v", toolErr)
	}
	if _, toolErr := env.callTool(f.leaderA, "issue_update", map[string]any{
		"issueId": issueID, "frame": "leader A after transfer",
	}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("stale owner after committed transfer: want FORBIDDEN, got %v", toolErr)
	}
	owned := f.stored(t, issueID)
	if owned.OwnerAgentID != f.leaderB || owned.Frame != "owner frame after rollback" {
		t.Fatalf("issue after stale update = %+v", owned)
	}
}

// TestIssueUpdateCASConflictReturnsConflict simulates a concurrent write
// landing between the fresh read and the conditional update. The write must be
// rejected with CONFLICT, leave no audit/event, and roll back the whole
// transaction.
func TestIssueUpdateCASConflictReturnsConflict(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	created := f.create(t, map[string]any{
		"projectId": f.p1, "title": "cas conflict issue", "goal": "old goal", "ownerAgentId": f.leaderA,
	})
	issueID := created["id"].(string)
	before := f.stored(t, issueID)

	oldHook := issueTxBeforeWriteHook
	t.Cleanup(func() { issueTxBeforeWriteHook = oldHook })
	hookCalls := 0
	issueTxBeforeWriteHook = func(ctx context.Context, q ports.Queries) {
		hookCalls++
		// Simulate a concurrent Boss cancel that lands after our fresh read
		// (and with the same second-granularity timestamp clock).
		if err := q.SetIssueStatus(ctx, issueID, shared.IssueCancelled, nowString(), nowString()); err != nil {
			t.Fatalf("hook status write: %v", err)
		}
	}
	beforeAudits := len(issueT2Audits(t, env, issueID))
	beforeEvent := env.app.Bus().LastID()
	goal := "racing goal"
	ok, err := env.app.UpdateIssueBy(f.ctx, f.cosID, issueID, IssuePatchInput{Goal: &goal})
	if err == nil {
		t.Fatalf("CAS conflict update succeeded: %+v", ok)
	}
	serr, isShared := shared.AsError(err)
	if !isShared || serr.Code != shared.CodeConflict {
		t.Fatalf("CAS conflict error = %v, want CONFLICT", err)
	}
	if serr.Hint == "" || serr.Message == "" {
		t.Fatalf("CAS conflict error lacks readable message/hint: %+v", serr)
	}
	after := f.stored(t, issueID)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("conflicted update changed issue: before=%+v after=%+v", before, after)
	}
	if got := len(issueT2Audits(t, env, issueID)); got != beforeAudits {
		t.Fatalf("conflicted update wrote audits: %d -> %d", beforeAudits, got)
	}
	if evs := issueT2Events(t, env, beforeEvent, "issue.updated", issueID); len(evs) != 0 {
		t.Fatalf("conflicted update published events: %v", evs)
	}
	if hookCalls != 1 {
		t.Fatalf("issue before-write hook calls = %d, want 1", hookCalls)
	}
}

// TestIssueUpdatePreservesConcurrentCancelState checks that a content update
// applied after a cancel committed preserves status, closed_at and archived_at
// instead of overwriting them from a stale snapshot.
func TestIssueUpdatePreservesConcurrentCancelState(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	created := f.create(t, map[string]any{
		"projectId": f.p1, "title": "cancel race issue", "goal": "old goal", "ownerAgentId": f.leaderA,
	})
	issueID := created["id"].(string)
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{
		"issueId": issueID, "status": shared.IssueInProgress,
	}); toolErr != nil {
		t.Fatalf("open issue: %v", toolErr)
	}
	cancelledAt := "2026-02-02T03:04:05Z"
	oldHook := issueTxBeforeRecheckHook
	t.Cleanup(func() { issueTxBeforeRecheckHook = oldHook })
	issueTxBeforeRecheckHook = func(ctx context.Context, q ports.Queries) {
		// Simulate Boss cancel that committed before this transaction read.
		if err := q.SetIssueStatus(ctx, issueID, shared.IssueCancelled, cancelledAt, cancelledAt); err != nil {
			t.Fatalf("hook cancel: %v", err)
		}
	}
	goal := "new goal after cancel"
	updated, err := env.app.UpdateIssueBy(f.ctx, f.cosID, issueID, IssuePatchInput{Goal: &goal})
	if err != nil {
		t.Fatalf("issue_update after concurrent cancel: %v", err)
	}
	if updated.Goal != goal {
		t.Fatalf("updated goal = %q, want %q", updated.Goal, goal)
	}
	got := f.stored(t, issueID)
	if got.Status != shared.IssueCancelled || got.ClosedAt != cancelledAt {
		t.Fatalf("status/closed_at lost: %+v", got)
	}
	if got.Goal != goal {
		t.Fatalf("goal = %q, want %q", got.Goal, goal)
	}
}

// TestIssueUpdateConcurrentBossCancelAndReopen runs Boss cancel/reopen races
// against a CoS content update and verifies neither side's state is lost.
func TestIssueUpdateConcurrentBossCancelAndReopen(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		// cancel vs goal update.
		created := f.create(t, map[string]any{
			"projectId": f.p1, "title": fmt.Sprintf("cancel race %d", i), "goal": "old", "ownerAgentId": f.leaderA,
		})
		issueID := created["id"].(string)
		if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{
			"issueId": issueID, "status": shared.IssueInProgress,
		}); toolErr != nil {
			t.Fatalf("open issue %d: %v", i, toolErr)
		}
		goal := fmt.Sprintf("goal after cancel %d", i)
		var (
			wg        sync.WaitGroup
			cancelErr error
			updateErr error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, cancelErr = env.app.BossCancelIssue(ctx, issueID, "race cancel")
		}()
		go func() {
			defer wg.Done()
			_, updateErr = env.app.UpdateIssueBy(ctx, f.cosID, issueID, IssuePatchInput{Goal: &goal})
		}()
		wg.Wait()
		if cancelErr != nil {
			t.Fatalf("cancel race %d: %v", i, cancelErr)
		}
		if updateErr != nil {
			t.Fatalf("goal update race %d: %v", i, updateErr)
		}
		got := f.stored(t, issueID)
		if got.Status != shared.IssueCancelled || got.ClosedAt == "" || got.Goal != goal {
			t.Fatalf("cancel race %d lost state: %+v", i, got)
		}

		// reopen vs goal update.
		reopened := f.create(t, map[string]any{
			"projectId": f.p1, "title": fmt.Sprintf("reopen race %d", i), "goal": "old", "ownerAgentId": f.leaderA,
		})
		reopenID := reopened["id"].(string)
		closedAt := "2026-01-01T00:00:00Z"
		if err := env.store.SetIssueStatus(ctx, reopenID, shared.IssueAccepted, closedAt, closedAt); err != nil {
			t.Fatalf("set accepted %d: %v", i, err)
		}
		reopenGoal := fmt.Sprintf("goal after reopen %d", i)
		var reopenErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, reopenErr = env.app.BossReopenIssue(ctx, reopenID)
		}()
		go func() {
			defer wg.Done()
			_, updateErr = env.app.UpdateIssueBy(ctx, f.cosID, reopenID, IssuePatchInput{Goal: &reopenGoal})
		}()
		wg.Wait()
		if reopenErr != nil {
			t.Fatalf("reopen race %d: %v", i, reopenErr)
		}
		if updateErr != nil {
			t.Fatalf("reopen goal update race %d: %v", i, updateErr)
		}
		got = f.stored(t, reopenID)
		if got.Status != shared.IssueReady || got.AcceptanceRound != 1 || got.ClosedAt != "" || got.Goal != reopenGoal {
			t.Fatalf("reopen race %d lost state: %+v", i, got)
		}
	}
}

// TestIssueUpdateOnlyChangesExpectedColumns checks that a success-path update
// writes only the columns the request changed, preserving status/closed_at/
// archived_at/acceptance_round/owner/track etc.
func TestIssueUpdateOnlyChangesExpectedColumns(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env
	created := f.create(t, map[string]any{
		"projectId": f.p1, "title": "column scope issue", "goal": "old goal",
		"frame": "frame body", "ownerAgentId": f.leaderA,
	})
	issueID := created["id"].(string)
	issue, found, err := env.store.GetIssue(f.ctx, issueID)
	if err != nil || !found {
		t.Fatalf("get issue: found=%v err=%v", found, err)
	}
	issue.Title = "untouched title"
	issue.Track = "研发"
	issue.Priority = shared.IssuePriorityHigh
	issue.AcceptanceRound = 2
	issue.Status = shared.IssueAccepted
	issue.ClosedAt = "2026-01-02T03:04:05Z"
	issue.ArchivedAt = "2026-01-03T03:04:05Z"
	issue.UpdatedAt = "2026-01-01T00:00:00Z"
	if err := env.store.UpdateIssue(f.ctx, issue); err != nil {
		t.Fatalf("seed issue columns: %v", err)
	}
	before := f.stored(t, issueID)
	goal := "new goal"
	if _, err := env.app.UpdateIssueBy(f.ctx, f.cosID, issueID, IssuePatchInput{Goal: &goal}); err != nil {
		t.Fatalf("goal update: %v", err)
	}
	after := f.stored(t, issueID)
	want := before
	want.Goal = goal
	want.UpdatedAt = after.UpdatedAt
	if after.UpdatedAt == before.UpdatedAt {
		t.Fatalf("updated_at did not advance: %q", after.UpdatedAt)
	}
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("update changed unexpected columns:\nbefore=%+v\n after=%+v\n  want=%+v", before, after, want)
	}
	// The audit row records only the goal field.
	audits := issueT2Audits(t, env, issueID)
	if len(audits) == 0 || audits[len(audits)-1].Action != "issue.update" {
		t.Fatalf("audits = %+v", audits)
	}
	var detail struct {
		Changed []string `json:"changed"`
	}
	if err := json.Unmarshal([]byte(audits[len(audits)-1].Detail), &detail); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if !reflect.DeepEqual(detail.Changed, []string{"goal"}) {
		t.Fatalf("audit changed = %v, want [goal]", detail.Changed)
	}
}
